package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const ProtocolVersion = 1

// Envelope is the versioned JSON frame shared by the Backend WSS control plane and Agents.
type Envelope struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	TS      string          `json:"ts"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type HeartbeatPayload struct {
	WorkState  string     `json:"work_state"`
	ProbeReady bool       `json:"probe_ready"`
	LastError  string     `json:"last_error,omitempty"`
	Telemetry  *Telemetry `json:"telemetry,omitempty"`
}

type ConfigSyncPayload struct {
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
	AutoUpdate     bool     `json:"auto_update"`
	UpdatePaused   bool     `json:"update_paused"`
	Paused         bool     `json:"paused"`
}

type UpdateTriggerPayload struct {
	Force         bool   `json:"force,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
}

type ProbePreparePayload struct {
	AttemptID   string   `json:"attempt_id"`
	TaskToken   string   `json:"task_token"`
	Protocols   []string `json:"protocols"`
	DurationSec int      `json:"duration_sec"`
	MaxBytesMB  int      `json:"max_bytes_mb"`
	TTLSec      int      `json:"ttl_sec"`
}

type ProbeReadyPayload struct {
	AttemptID string `json:"attempt_id"`
	ProbePort int    `json:"probe_port"`
	Ready     bool   `json:"ready"`
	Error     string `json:"error,omitempty"`
}

type ProbeStartPayload struct {
	AttemptID     string   `json:"attempt_id"`
	TaskID        int64    `json:"task_id"`
	SourceAgentID int64    `json:"source_agent_id"`
	TargetAgentID int64    `json:"target_agent_id"`
	Direction     string   `json:"direction"`
	TargetHost    string   `json:"target_host"`
	TargetPort    int      `json:"target_port"`
	Protocols     []string `json:"protocols"`
	IPFamily      string   `json:"ip_family,omitempty"`
	TaskToken     string   `json:"task_token"`
	DurationSec   int      `json:"duration_sec"`
	MaxBytesMB    int      `json:"max_bytes_mb"`
}

type agentConn struct {
	conn     *websocket.Conn
	remoteIP string
	writeMu  sync.Mutex
}

func (ac *agentConn) writeEnvelope(ctx context.Context, msgType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	frame, err := json.Marshal(Envelope{
		V:       ProtocolVersion,
		Type:    msgType,
		TS:      time.Now().UTC().Format(time.RFC3339),
		Payload: raw,
	})
	if err != nil {
		return err
	}
	ac.writeMu.Lock()
	defer ac.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return ac.conn.Write(wctx, websocket.MessageText, frame)
}

// Hub tracks active Agent WSS connections (one active connection per node),
// pushes live config/update commands, and orchestrates mutual H1/H2/H3 probe tasks.
type Hub struct {
	svc            *Service
	isUpdatePaused func() bool

	mu               sync.RWMutex
	conns            map[int64]*agentConn
	readyWaiters     map[string]chan ProbeReadyPayload
	diagWaiters      map[string]chan DiagResult
	runningTasks     map[int64]bool
	runningDiagTasks map[int64]bool
}

func NewHub(svc *Service, isUpdatePaused func() bool) *Hub {
	if isUpdatePaused == nil {
		isUpdatePaused = func() bool { return false }
	}
	return &Hub{
		svc:              svc,
		isUpdatePaused:   isUpdatePaused,
		conns:            make(map[int64]*agentConn),
		readyWaiters:     make(map[string]chan ProbeReadyPayload),
		diagWaiters:      make(map[string]chan DiagResult),
		runningTasks:     make(map[int64]bool),
		runningDiagTasks: make(map[int64]bool),
	}
}

func extractBearer(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

func remoteHostIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (h *Hub) configPayload(n Node) ConfigSyncPayload {
	return ConfigSyncPayload{
		ProbePort:      n.ProbePort,
		Protocols:      n.Protocols,
		HeartbeatSec:   n.HeartbeatSec,
		MaxBandwidthMB: n.MaxBandwidthMB,
		MaxConcurrency: n.MaxConcurrency,
		AutoUpdate:     n.AutoUpdate,
		UpdatePaused:   h.isUpdatePaused(),
		Paused:         n.Paused,
	}
}

func (h *Hub) IsConnected(id int64) bool {
	h.mu.RLock()
	_, ok := h.conns[id]
	h.mu.RUnlock()
	return ok
}

func (h *Hub) Disconnect(id int64) {
	h.mu.Lock()
	ac := h.conns[id]
	delete(h.conns, id)
	h.mu.Unlock()
	if ac != nil {
		_ = ac.conn.Close(websocket.StatusPolicyViolation, "disconnected")
	}
}

func (h *Hub) PushConfig(ctx context.Context, node Node) {
	h.mu.RLock()
	ac := h.conns[node.ID]
	h.mu.RUnlock()
	if ac == nil {
		return
	}
	_ = ac.writeEnvelope(ctx, "config.sync", h.configPayload(node))
}

func (h *Hub) BroadcastConfig(ctx context.Context) {
	view, err := h.svc.ListNodes(ctx)
	if err != nil {
		return
	}
	for _, n := range view.Items {
		if !n.Disabled {
			h.PushConfig(ctx, n)
		}
	}
}

func (h *Hub) TriggerUpdate(ctx context.Context, nodeID int64, force bool, targetVersion string) error {
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return ErrOffline
	}
	return ac.writeEnvelope(ctx, "update.trigger", UpdateTriggerPayload{
		Force:         force,
		TargetVersion: strings.TrimSpace(targetVersion),
	})
}

func (h *Hub) StartScheduler(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			tasks, err := h.svc.ListDueTasks(ctx, now.UTC())
			if err != nil {
				continue
			}
			for _, t := range tasks {
				taskID := t.ID
				go func() {
					runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
					defer cancel()
					_, _ = h.RunTask(runCtx, taskID)
				}()
			}
			diagTasks, err := h.svc.ListDueDiagTasks(ctx, now.UTC())
			if err != nil {
				continue
			}
			for _, dt := range diagTasks {
				dtID := dt.ID
				go func() {
					runCtx, cancel := context.WithTimeout(ctx, 70*time.Second)
					defer cancel()
					_, _ = h.RunDiagTask(runCtx, dtID)
				}()
			}
		}
	}
}

type RunTaskResult struct {
	TaskID     int64    `json:"task_id"`
	AttemptIDs []string `json:"attempt_ids"`
	Directions []string `json:"directions"`
	Protocols  []string `json:"protocols"`
	Dispatched int      `json:"dispatched"`
	Skipped    []string `json:"skipped,omitempty"`
}

func resolveTaskProtocols(taskProto string, aProtos, bProtos []string) []string {
	var want []string
	if taskProto == ProtocolAll {
		want = []string{ProtocolH1, ProtocolH2, ProtocolH3, ProtocolTCP, ProtocolQUIC}
	} else {
		want = []string{taskProto}
	}
	has := func(list []string, p string) bool {
		for _, item := range list {
			if item == p {
				return true
			}
		}
		return false
	}
	var out []string
	for _, p := range want {
		if has(aProtos, p) && has(bProtos, p) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return want
	}
	return out
}

// RunTask orchestrates a mutual H1/H2/H3 measurement attempt between task's source and target nodes.
func (h *Hub) RunTask(ctx context.Context, taskID int64) (RunTaskResult, error) {
	task, err := h.svc.GetTask(ctx, taskID)
	if err != nil {
		return RunTaskResult{}, err
	}
	h.mu.Lock()
	if h.runningTasks[taskID] {
		h.mu.Unlock()
		return RunTaskResult{}, errors.New("task is already running")
	}
	h.runningTasks[taskID] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.runningTasks, taskID)
		h.mu.Unlock()
	}()

	nodeA, err := h.svc.GetNode(ctx, task.SourceAgentID)
	if err != nil {
		return RunTaskResult{}, err
	}
	nodeB, err := h.svc.GetNode(ctx, task.TargetAgentID)
	if err != nil {
		return RunTaskResult{}, err
	}
	protocols := resolveTaskProtocols(task.Protocol, nodeA.Protocols, nodeB.Protocols)
	res := RunTaskResult{
		TaskID:    task.ID,
		Protocols: protocols,
	}

	type leg struct {
		dir      string
		sender   Node
		receiver Node
	}
	legs := []leg{{dir: "a_to_b", sender: nodeA, receiver: nodeB}}
	if task.Bidirectional {
		legs = append(legs, leg{dir: "b_to_a", sender: nodeB, receiver: nodeA})
	}

	for _, l := range legs {
		attID, err := h.dispatchLeg(ctx, task, l.sender, l.receiver, l.dir, protocols)
		if err != nil {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s: %v", l.dir, err))
			continue
		}
		res.Dispatched++
		res.AttemptIDs = append(res.AttemptIDs, attID)
		res.Directions = append(res.Directions, l.dir)
	}
	if res.Dispatched == 0 {
		return res, fmt.Errorf("no probe leg dispatched (%s)", strings.Join(res.Skipped, "; "))
	}
	_ = h.svc.MarkTaskRun(ctx, task.ID)
	return res, nil
}

func (h *Hub) dispatchLeg(ctx context.Context, task Task, sender, receiver Node, direction string, protocols []string) (string, error) {
	if sender.Disabled || sender.Paused {
		return "", errors.New("sender disabled or paused")
	}
	if receiver.Disabled || receiver.Paused {
		return "", errors.New("receiver disabled or paused")
	}
	h.mu.RLock()
	senderConn := h.conns[sender.ID]
	recvConn := h.conns[receiver.ID]
	h.mu.RUnlock()
	if senderConn == nil {
		return "", fmt.Errorf("sender %s offline", sender.Name)
	}
	if recvConn == nil {
		return "", fmt.Errorf("receiver %s offline", receiver.Name)
	}

	attHex, err := randomHex(8)
	if err != nil {
		return "", err
	}
	tokHex, err := randomHex(12)
	if err != nil {
		return "", err
	}
	attemptID := "att_" + attHex
	taskToken := "ptk_" + tokHex

	readyCh := make(chan ProbeReadyPayload, 1)
	h.mu.Lock()
	h.readyWaiters[attemptID] = readyCh
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.readyWaiters, attemptID)
		h.mu.Unlock()
	}()

	ttlSec := task.DurationSec*len(protocols) + 45
	if err := recvConn.writeEnvelope(ctx, "probe.prepare", ProbePreparePayload{
		AttemptID:   attemptID,
		TaskToken:   taskToken,
		Protocols:   protocols,
		DurationSec: task.DurationSec,
		MaxBytesMB:  task.MaxBytesMB,
		TTLSec:      ttlSec,
	}); err != nil {
		return "", fmt.Errorf("prepare send: %w", err)
	}

	var ready ProbeReadyPayload
	select {
	case ready = <-readyCh:
	case <-time.After(6 * time.Second):
		return "", errors.New("receiver probe.ready timeout")
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if !ready.Ready {
		msg := ready.Error
		if msg == "" {
			msg = "receiver probe listener not ready"
		}
		return "", errors.New(msg)
	}

	targetPort := ready.ProbePort
	if targetPort <= 0 {
		targetPort = receiver.ProbePort
	}
	targetHost := strings.TrimSpace(receiver.ProbeHost)
	if targetHost == "" {
		targetHost = recvConn.remoteIP
	}
	if targetHost == "" {
		return "", errors.New("receiver probe_host unavailable")
	}

	if err := senderConn.writeEnvelope(ctx, "probe.start", ProbeStartPayload{
		AttemptID:     attemptID,
		TaskID:        task.ID,
		SourceAgentID: sender.ID,
		TargetAgentID: receiver.ID,
		Direction:     direction,
		TargetHost:    targetHost,
		TargetPort:    targetPort,
		Protocols:     protocols,
		IPFamily:      task.IPFamily,
		TaskToken:     taskToken,
		DurationSec:   task.DurationSec,
		MaxBytesMB:    task.MaxBytesMB,
	}); err != nil {
		return "", fmt.Errorf("start send: %w", err)
	}
	return attemptID, nil
}

// RunDiag dispatches an on-demand or scheduled diagnostic (http/dns/dot/doh/pmtu/ping/trace)
// to an online Agent over WSS and synchronously awaits the structured result.
func (h *Hub) RunDiag(ctx context.Context, nodeID int64, req DiagRunRequest) (DiagResult, error) {
	kind, ok := normalizeDiagKind(req.Kind)
	if !ok {
		return DiagResult{}, ErrBadInput
	}
	req.Kind = kind
	node, err := h.svc.GetNode(ctx, nodeID)
	if err != nil {
		return DiagResult{}, err
	}
	if node.Disabled {
		return DiagResult{}, ErrDisabled
	}
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return DiagResult{}, ErrOffline
	}

	// Resolve peer Agent target host/port if target_agent_id is specified.
	if req.TargetAgentID > 0 {
		peer, err := h.svc.GetNode(ctx, req.TargetAgentID)
		if err != nil {
			return DiagResult{}, err
		}
		h.mu.RLock()
		peerConn := h.conns[peer.ID]
		h.mu.RUnlock()
		host := strings.TrimSpace(peer.ProbeHost)
		if host == "" && peerConn != nil {
			host = peerConn.remoteIP
		}
		if host == "" {
			return DiagResult{}, errors.New("target agent probe_host unavailable")
		}
		req.Target = host
		if req.Port <= 0 {
			req.Port = peer.ProbePort
		}
		req.IsPeerAgent = true
	}

	reqHex, err := randomHex(8)
	if err != nil {
		return DiagResult{}, err
	}
	req.RequestID = "diag_" + reqHex
	if req.TimeoutSec <= 0 {
		if req.Kind == DiagTrace {
			req.TimeoutSec = 35
		} else {
			req.TimeoutSec = 20
		}
	}

	ch := make(chan DiagResult, 1)
	h.mu.Lock()
	h.diagWaiters[req.RequestID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.diagWaiters, req.RequestID)
		h.mu.Unlock()
	}()

	if err := ac.writeEnvelope(ctx, "diag.run", req); err != nil {
		return DiagResult{}, err
	}

	waitDur := time.Duration(req.TimeoutSec+10) * time.Second
	select {
	case res := <-ch:
		return res, nil
	case <-time.After(waitDur):
		return DiagResult{}, errors.New("agent diagnostic timeout")
	case <-ctx.Done():
		return DiagResult{}, ctx.Err()
	}
}

// RunDiagTask executes a scheduled single-node or peer diagnostic task immediately.
func (h *Hub) RunDiagTask(ctx context.Context, taskID int64) (DiagResult, error) {
	t, err := h.svc.GetDiagTask(ctx, taskID)
	if err != nil {
		return DiagResult{}, err
	}
	h.mu.Lock()
	if h.runningDiagTasks[taskID] {
		h.mu.Unlock()
		return DiagResult{}, errors.New("diag task already running")
	}
	h.runningDiagTasks[taskID] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.runningDiagTasks, taskID)
		h.mu.Unlock()
	}()

	req := DiagRunRequest{
		TaskID:        t.ID,
		AgentID:       t.AgentID,
		TargetAgentID: t.TargetAgentID,
		Kind:          t.Kind,
		Target:        t.Target,
		IPFamily:      t.Params.IPFamily,
		Protocol:      t.Params.Protocol,
		Port:          t.Params.Port,
		RecordType:    t.Params.RecordType,
		Server:        t.Params.Server,
		SNI:           t.Params.SNI,
		Count:         t.Params.Count,
		MaxHops:       t.Params.MaxHops,
		Queries:       t.Params.Queries,
		TimeoutSec:    t.Params.TimeoutSec,
	}
	h.svc.TouchDiagTaskRun(ctx, t.ID, time.Now().UTC())
	return h.RunDiag(ctx, t.AgentID, req)
}

func (h *Hub) HandleConnect(w http.ResponseWriter, r *http.Request) {
	cred := extractBearer(r)
	node, err := h.svc.VerifyCredential(r.Context(), cred)
	if err != nil {
		if errors.Is(err, ErrDisabled) {
			http.Error(w, "agent disabled", http.StatusForbidden)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(256 * 1024)
	ac := &agentConn{conn: conn, remoteIP: remoteHostIP(r)}

	// One active connection per node.
	h.mu.Lock()
	if prev := h.conns[node.ID]; prev != nil {
		_ = prev.conn.Close(websocket.StatusGoingAway, "replaced by new connection")
	}
	h.conns[node.ID] = ac
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		if h.conns[node.ID] == ac {
			delete(h.conns, node.ID)
		}
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	// Push current effective config immediately after connecting.
	_ = ac.writeEnvelope(r.Context(), "config.sync", h.configPayload(node))

	for {
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil || env.V != ProtocolVersion {
			continue
		}
		switch env.Type {
		case "agent.hello":
			var p HelloPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				_ = h.svc.RecordHello(r.Context(), node.ID, p)
			}
		case "agent.heartbeat":
			var p HeartbeatPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				_ = h.svc.RecordHeartbeat(r.Context(), node.ID, p.WorkState, p.ProbeReady, p.LastError, p.Telemetry)
			}
		case "update.status":
			var p UpdateStatusPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				_ = h.svc.RecordUpdateStatus(r.Context(), node.ID, p)
			}
		case "probe.ready":
			var p ProbeReadyPayload
			if json.Unmarshal(env.Payload, &p) == nil && p.AttemptID != "" {
				h.mu.RLock()
				ch := h.readyWaiters[p.AttemptID]
				h.mu.RUnlock()
				if ch != nil {
					select {
					case ch <- p:
					default:
					}
				}
			}
		case "probe.report":
			var rep ProbeReport
			if json.Unmarshal(env.Payload, &rep) == nil {
				if err := h.svc.RecordProbeReport(r.Context(), node.ID, rep); err == nil {
					_ = ac.writeEnvelope(r.Context(), "probe.ack", map[string]any{
						"attempt_id": rep.AttemptID,
						"protocol":   rep.Protocol,
						"direction":  rep.Direction,
					})
				}
			}
		case "diag.result":
			var res DiagResult
			if json.Unmarshal(env.Payload, &res) == nil && res.Kind != "" {
				saved, _ := h.svc.RecordDiagResult(r.Context(), node.ID, res)
				if res.RequestID != "" {
					h.mu.RLock()
					ch := h.diagWaiters[res.RequestID]
					h.mu.RUnlock()
					if ch != nil {
						select {
						case ch <- saved:
						default:
						}
					}
				}
			}
		}
	}
}
