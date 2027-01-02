package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"moshiro/backend/internal/asn"
	"moshiro/backend/internal/metrics"
	"moshiro/internal/update"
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
	SameHost    bool `json:"same_host,omitempty"`
	SharedBench bool `json:"shared_bench,omitempty"`

	WorkState            string          `json:"work_state"`
	ProbeReady           bool            `json:"probe_ready"`
	TCPReady             bool            `json:"tcp_ready"`
	QUICReady            bool            `json:"quic_ready"`
	QUICALPN             string          `json:"quic_alpn,omitempty"`
	QUICError            string          `json:"quic_error,omitempty"`
	PublicIPv4           string          `json:"public_ipv4,omitempty"`
	PublicIPv6           string          `json:"public_ipv6,omitempty"`
	ConfigAppliedVersion int             `json:"config_applied_version,omitempty"`
	LastError            string          `json:"last_error,omitempty"`
	Telemetry            *Telemetry      `json:"telemetry,omitempty"`
	TelemetryBatch       []TelemetryTick `json:"telemetry_batch,omitempty"`
}

type ConfigSyncPayload struct {
	NodeID                 int64           `json:"node_id"`
	Name                   string          `json:"name"`
	ConfigVersion          int             `json:"config_version"`
	ProbePort              int             `json:"probe_port"`
	Protocols              []string        `json:"protocols"`
	HeartbeatSec           int             `json:"heartbeat_sec"`
	TelemetrySampleSec     int             `json:"telemetry_sample_sec"`
	TelemetryReportSec     int             `json:"telemetry_report_sec"`
	LightReportSec         int             `json:"light_report_sec"`
	CPUFreqEnabled         *bool           `json:"cpu_freq_enabled,omitempty"`
	ProcLive               bool            `json:"proc_live"`
	ProcCmd                bool            `json:"proc_cmd"`
	ProcHistory            bool            `json:"proc_history"`
	ProcSampleSec          int             `json:"proc_sample_sec,omitempty"`
	ProcTopK               int             `json:"proc_top_k,omitempty"`
	HealthProbeSec         *int            `json:"health_probe_sec,omitempty"`
	MaxBandwidthMB         int             `json:"max_bandwidth_mb"`
	MaxConcurrency         int             `json:"max_concurrency"`
	AutoUpdate             bool            `json:"auto_update"`
	UpdateCheckIntervalMin int             `json:"update_check_interval_min"`
	UpdateChannel          string          `json:"update_channel"`
	UpdatePinnedVersion    string          `json:"update_pinned_version,omitempty"`
	GitHubMirror           string          `json:"github_mirror,omitempty"`
	UpdateDownloadBase     string          `json:"update_download_base,omitempty"`
	UpdatePaused           bool            `json:"update_paused"`
	Paused                 bool            `json:"paused"`
	PeerGrants             []PeerGrant     `json:"peer_grants,omitempty"`
	ProbeSchedules         []ProbeSchedule `json:"probe_schedules,omitempty"`
}

type UpdateTriggerPayload struct {
	Automatic     bool   `json:"automatic,omitempty"`
	Force         bool   `json:"force,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
}

type ProbeTriggerPayload struct {
	AttemptID string        `json:"attempt_id"`
	Schedule  ProbeSchedule `json:"schedule"`
}

type LightBatchPayload struct {
	Samples []ProbeLightSample `json:"samples"`
}

type agentConn struct {
	procMu        sync.Mutex
	procCache     *metrics.ProcSnapshot
	procVersion   int
	procAt        time.Time
	nodeID        int64
	conn          *websocket.Conn
	remoteIP      string
	writeMu       sync.Mutex
	lastConfig    [sha256.Size]byte
	lastAutomatic string // guarded by Hub.configMu
	onBytes       func(nodeID int64, rxRaw, txRaw int64)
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
	var digest [sha256.Size]byte
	if msgType == "config.sync" {
		digest = sha256.Sum256(raw)
		if digest == ac.lastConfig {
			return nil
		}
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = ac.conn.Write(wctx, websocket.MessageText, frame)
	if err == nil && msgType == "config.sync" {
		ac.lastConfig = digest
	}
	if err == nil && ac.onBytes != nil {
		ac.onBytes(ac.nodeID, 0, int64(len(frame)))
	}
	return err
}

// Hub tracks active Agent WSS connections (one active connection per node),
// pushes declarative config + probe schedules, ingests batched light samples,
// and handles on-demand bulk triggers and diagnostic RPCs.
type Hub struct {
	svc            *Service
	asnDB          *asn.DB
	isUpdatePaused func() bool
	githubMirror   func() string

	mu               sync.RWMutex
	conns            map[int64]*agentConn
	diagWaiters      map[string]chan DiagResult
	diagEventSubs    map[string]chan DiagEvent
	procWaiters      map[string]chan metrics.ProcSnapshot
	hostWaiters      map[string]chan HostSnapshot
	healthWaiters    map[string]chan HostHealth
	opsWaiters       map[string]chan json.RawMessage
	runningTasks     map[int64]bool
	runningDiagTasks map[int64]bool

	configMu      sync.Mutex
	stableRelease string
	pendingMu     sync.Mutex
	pending       map[int64]bool
	subMu         sync.Mutex
	displaySubs   map[chan struct{}]struct{}
	probeSubs     map[chan []PublicProbeLightTick]struct{}
}

func NewHub(svc *Service, isUpdatePaused func() bool) *Hub {
	if isUpdatePaused == nil {
		isUpdatePaused = func() bool { return false }
	}
	return &Hub{
		svc:              svc,
		isUpdatePaused:   isUpdatePaused,
		conns:            make(map[int64]*agentConn),
		diagWaiters:      make(map[string]chan DiagResult),
		diagEventSubs:    make(map[string]chan DiagEvent),
		procWaiters:      make(map[string]chan metrics.ProcSnapshot),
		hostWaiters:      make(map[string]chan HostSnapshot),
		healthWaiters:    make(map[string]chan HostHealth),
		opsWaiters:       make(map[string]chan json.RawMessage),
		runningTasks:     make(map[int64]bool),
		runningDiagTasks: make(map[int64]bool),
		displaySubs:      make(map[chan struct{}]struct{}),
		probeSubs:        make(map[chan []PublicProbeLightTick]struct{}),
	}
}

// SubscribeDisplay registers a non-blocking signal channel fired whenever public node state changes.
func (h *Hub) SubscribeDisplay() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.subMu.Lock()
	h.displaySubs[ch] = struct{}{}
	h.subMu.Unlock()
	return ch, func() {
		h.subMu.Lock()
		delete(h.displaySubs, ch)
		h.subMu.Unlock()
	}
}

func (h *Hub) notifyDisplay() {
	h.subMu.Lock()
	for ch := range h.displaySubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	h.subMu.Unlock()
}

// SubscribeProbeTicks registers a subscriber for real-time sanitized light-probe ticks over SSE.
func (h *Hub) SubscribeProbeTicks() (<-chan []PublicProbeLightTick, func()) {
	ch := make(chan []PublicProbeLightTick, 8)
	h.subMu.Lock()
	h.probeSubs[ch] = struct{}{}
	h.subMu.Unlock()
	return ch, func() {
		h.subMu.Lock()
		delete(h.probeSubs, ch)
		h.subMu.Unlock()
	}
}

func (h *Hub) notifyProbeTicks(ticks []PublicProbeLightTick) {
	if len(ticks) == 0 {
		return
	}
	h.subMu.Lock()
	for ch := range h.probeSubs {
		select {
		case ch <- ticks:
		default:
		}
	}
	h.subMu.Unlock()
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

func resolveTaskProtocols(taskProto string, aProtos, bProtos []string) []string {
	want := TaskProtocols(taskProto)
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

func (h *Hub) buildSchedule(task Task, sender, receiver Node, direction string, protocols []string) (ProbeSchedule, bool) {
	if sender.Disabled || receiver.Disabled || receiver.ProbePort <= 0 {
		return ProbeSchedule{}, false
	}
	h.mu.RLock()
	recvConn := h.conns[receiver.ID]
	h.mu.RUnlock()

	targetHostV4 := strings.TrimSpace(receiver.ProbeHostV4)
	if targetHostV4 == "" {
		targetHostV4 = strings.TrimSpace(receiver.PublicIPv4)
	}
	targetHostV6 := strings.TrimSpace(receiver.ProbeHostV6)
	if targetHostV6 == "" {
		targetHostV6 = strings.TrimSpace(receiver.PublicIPv6)
	}
	targetHost := resolvePeerTargetHost(receiver, recvConn, task.IPFamily)
	if targetHost == "" {
		return ProbeSchedule{}, false
	}
	maxBW := sender.MaxBandwidthMB
	if receiver.MaxBandwidthMB > 0 && (maxBW == 0 || receiver.MaxBandwidthMB < maxBW) {
		maxBW = receiver.MaxBandwidthMB
	}
	return ProbeSchedule{
		TaskID:            task.ID,
		Direction:         direction,
		SourceAgentID:     sender.ID,
		TargetAgentID:     receiver.ID,
		TargetHost:        targetHost,
		TargetHostV4:      targetHostV4,
		TargetHostV6:      targetHostV6,
		TargetPort:        receiver.ProbePort,
		Protocols:         protocols,
		IPFamily:          task.IPFamily,
		Token:             task.TaskToken,
		LightEnabled:      task.LightEnabled,
		LightIntervalSec:  task.LightIntervalSec,
		LightPayloadBytes: task.LightPayloadBytes,
		BulkEnabled:       task.BulkEnabled,
		BulkIntervalSec:   task.IntervalSec,
		DurationSec:       task.DurationSec,
		MaxBytesMB:        task.MaxBytesMB,
		MaxBandwidthMB:    maxBW,
	}, true
}

func (h *Hub) configPayload(node Node, nodeMap map[int64]Node, tasks []Task) ConfigSyncPayload {
	var grants []PeerGrant
	var schedules []ProbeSchedule
	seenGrant := make(map[int64]bool)

	for _, t := range tasks {
		if !t.Enabled || t.TaskToken == "" {
			continue
		}
		nodeA, okA := nodeMap[t.SourceAgentID]
		nodeB, okB := nodeMap[t.TargetAgentID]
		if !okA || !okB || nodeA.Disabled || nodeB.Disabled {
			continue
		}
		protocols := resolveTaskProtocols(t.Protocol, nodeA.Protocols, nodeB.Protocols)

		// Receiver grants
		if t.TargetAgentID == node.ID || (t.Bidirectional && t.SourceAgentID == node.ID) {
			if !seenGrant[t.ID] {
				seenGrant[t.ID] = true
				grants = append(grants, PeerGrant{
					TaskID:     t.ID,
					Token:      t.TaskToken,
					MaxBytesMB: t.MaxBytesMB,
				})
			}
		}
		// Sender schedules
		if t.SourceAgentID == node.ID {
			if sc, ok := h.buildSchedule(t, nodeA, nodeB, "a_to_b", protocols); ok {
				schedules = append(schedules, sc)
			}
		}
		if t.Bidirectional && t.TargetAgentID == node.ID {
			if sc, ok := h.buildSchedule(t, nodeB, nodeA, "b_to_a", protocols); ok {
				schedules = append(schedules, sc)
			}
		}
	}
	cfg := nodeConfig(node)
	cfg.UpdatePaused = h.isUpdatePaused()
	cfg.GitHubMirror = h.ResolveMirror(node.GitHubMirror)
	cfg.PeerGrants = grants
	cfg.ProbeSchedules = schedules
	return cfg
}

// 节点配置版本只跟踪本机设置，全局暂停和探测任务独立同步。
func nodeConfig(node Node) ConfigSyncPayload {
	cpuFreqOn := node.CPUFreqEnabled
	hp := node.HealthProbeSec
	return ConfigSyncPayload{
		NodeID: node.ID, Name: node.Name,
		ConfigVersion:          node.ConfigVersion,
		ProbePort:              node.ProbePort,
		Protocols:              node.Protocols,
		HeartbeatSec:           node.HeartbeatSec,
		TelemetrySampleSec:     node.TelemetrySampleSec,
		TelemetryReportSec:     node.TelemetryReportSec,
		LightReportSec:         node.LightReportSec,
		CPUFreqEnabled:         &cpuFreqOn,
		ProcLive:               node.ProcLive,
		ProcCmd:                node.ProcCmd,
		ProcHistory:            node.ProcHistory,
		ProcSampleSec:          node.ProcSampleSec,
		ProcTopK:               node.ProcTopK,
		HealthProbeSec:         &hp,
		MaxBandwidthMB:         node.MaxBandwidthMB,
		MaxConcurrency:         node.MaxConcurrency,
		AutoUpdate:             node.AutoUpdate,
		UpdateCheckIntervalMin: node.UpdateCheckIntervalMin,
		UpdateChannel:          node.UpdateChannel,
		UpdatePinnedVersion:    node.UpdatePinnedVersion,
		GitHubMirror:           node.GitHubMirror,
		UpdateDownloadBase:     node.UpdateDownloadBase,
		Paused:                 node.Paused,
	}
}

// ResolveMirror is shared by installers and live configuration.
func (h *Hub) ResolveMirror(override string) string {
	if override != "" {
		return override
	}
	if h.githubMirror == nil {
		return DefaultGitHubMirror
	}
	if m := h.githubMirror(); m != "" {
		return m
	}
	return "off"
}

// SetMirrorSource binds the global update policy before the hub starts.
func (h *Hub) SetMirrorSource(source func() string) { h.githubMirror = source }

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

// 合并集中上线和地址变更，每轮仅加载一次任务及节点快照。
func (h *Hub) queueConfig(id int64) {
	h.pendingMu.Lock()
	defer h.pendingMu.Unlock()
	if h.pending == nil {
		h.pending = make(map[int64]bool)
		time.AfterFunc(75*time.Millisecond, func() {
			h.configMu.Lock()
			defer h.configMu.Unlock()
			h.pendingMu.Lock()
			changed := h.pending
			h.pending = nil
			h.pendingMu.Unlock()
			h.syncConfigLocked(context.Background(), changed, true)
		})
	}
	h.pending[id] = true
}

func (h *Hub) syncNodeEdit(ctx context.Context, before, after Node) {
	if before.Disabled != after.Disabled && after.Disabled {
		h.Disconnect(after.ID)
	}
	peers := before.Disabled != after.Disabled || before.ProbeHost != after.ProbeHost ||
		before.ProbeHostV4 != after.ProbeHostV4 || before.ProbeHostV6 != after.ProbeHostV6 ||
		before.ProbePort != after.ProbePort || before.MaxBandwidthMB != after.MaxBandwidthMB ||
		!slices.Equal(before.Protocols, after.Protocols)
	local := before.ConfigVersion != after.ConfigVersion || before.Disabled != after.Disabled
	if !peers && !local {
		return
	}
	h.syncConfig(ctx, map[int64]bool{after.ID: local}, peers)
}

func (h *Hub) SyncNodes(ctx context.Context, ids ...int64) {
	targets := make(map[int64]bool, len(ids))
	for _, id := range ids {
		targets[id] = true
	}
	h.syncConfig(ctx, targets, false)
}

// SetStableRelease reuses the bounded config fan-out. Reconnecting agents receive
// the same offer after their configuration, without another release lookup.
func (h *Hub) SetStableRelease(target string) {
	h.configMu.Lock()
	defer h.configMu.Unlock()
	if h.stableRelease == target {
		return
	}
	h.stableRelease = target
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h.syncConfigLocked(ctx, nil, false)
}

func automaticTarget(n Node, paused bool, target, last string) bool {
	return target != "" && target != last && !paused && !n.Disabled && n.AutoUpdate &&
		n.UpdateChannel == UpdateChannelStable && n.RuntimeMode != "container" && update.CompareVersions(target, n.Version) > 0
}

func (h *Hub) BroadcastConfig(ctx context.Context) {
	h.syncConfig(ctx, nil, false)
}

// 仅将直接向变更节点发起探测的发送端加入同步范围，避免沿任务链扩散。
func configTargets(tasks []Task, changed map[int64]bool, peers bool) map[int64]bool {
	if !peers {
		return changed
	}
	targets := make(map[int64]bool, len(changed))
	for id, local := range changed {
		if local {
			targets[id] = true
		}
	}
	for _, t := range tasks {
		if !t.Enabled {
			continue
		}
		if _, ok := changed[t.TargetAgentID]; ok {
			targets[t.SourceAgentID] = true
		}
		if _, ok := changed[t.SourceAgentID]; ok && t.Bidirectional {
			targets[t.TargetAgentID] = true
		}
	}
	return targets
}

func (h *Hub) syncConfig(ctx context.Context, changed map[int64]bool, peers bool) {
	h.configMu.Lock()
	defer h.configMu.Unlock()
	h.syncConfigLocked(ctx, changed, peers)
}

func (h *Hub) syncConfigLocked(ctx context.Context, changed map[int64]bool, peers bool) {
	tasks, err := h.svc.ListTasks(ctx)
	if err != nil {
		slog.Error("读取探测计划失败", "err", err)
		return
	}
	nodes, err := h.svc.listNodeRows(ctx)
	if err != nil {
		slog.Error("读取节点配置失败", "err", err)
		return
	}
	targets := configTargets(tasks.Items, changed, peers)
	byID := make(map[int64]Node, len(nodes))
	byNode := make(map[int64][]Task)
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, t := range tasks.Items {
		if !t.Enabled {
			continue
		}
		byNode[t.SourceAgentID] = append(byNode[t.SourceAgentID], t)
		byNode[t.TargetAgentID] = append(byNode[t.TargetAgentID], t)
	}
	// 限制并行发送数量，避免单条慢连接阻塞其余节点。
	var sends sync.WaitGroup
	slots := make(chan struct{}, 16)
	defer sends.Wait()
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if n.Disabled || (targets != nil && !targets[n.ID]) {
			continue
		}
		h.mu.RLock()
		ac := h.conns[n.ID]
		h.mu.RUnlock()
		if ac != nil {
			slots <- struct{}{}
			sends.Go(func() {
				defer func() { <-slots }()
				cfg := h.configPayload(n, byID, byNode[n.ID])
				if err := ac.writeEnvelope(ctx, "config.sync", cfg); err != nil {
					slog.Warn("配置下发失败", "node_id", n.ID, "err", err)
					return
				}
				if automaticTarget(n, cfg.UpdatePaused, h.stableRelease, ac.lastAutomatic) {
					if err := ac.writeEnvelope(ctx, "update.trigger", UpdateTriggerPayload{TargetVersion: h.stableRelease, Automatic: true}); err == nil {
						ac.lastAutomatic = h.stableRelease
					} else {
						slog.Warn("更新通知下发失败", "node_id", n.ID, "err", err)
					}
				}
			})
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

type BulkUpdateResult struct {
	Dispatched []string `json:"dispatched"`
	Skipped    []string `json:"skipped,omitempty"`
}

func (h *Hub) TriggerUpdateAll(ctx context.Context, force bool, targetVersion string) (BulkUpdateResult, error) {
	view, err := h.svc.ListNodes(ctx)
	if err != nil {
		return BulkUpdateResult{}, err
	}
	res := BulkUpdateResult{Dispatched: []string{}}
	for _, n := range view.Items {
		if n.Disabled || n.RuntimeMode == "container" {
			if n.RuntimeMode == "container" {
				res.Skipped = append(res.Skipped, n.Name)
			}
			continue
		}
		target := strings.TrimSpace(targetVersion)
		if target == "" && n.UpdateChannel == UpdateChannelPinned && n.UpdatePinnedVersion != "" {
			target = n.UpdatePinnedVersion
		}
		if err := h.TriggerUpdate(ctx, n.ID, force, target); err != nil {
			res.Skipped = append(res.Skipped, n.Name)
			continue
		}
		res.Dispatched = append(res.Dispatched, n.Name)
	}
	return res, nil
}

// StartScheduler drives periodic single-node / external diagnostic tasks;
// mutual TCP/TLS/QUIC tasks run autonomously on Agents via config.sync.
func (h *Hub) SetASNDB(db *asn.DB) {
	h.mu.Lock()
	h.asnDB = db
	h.mu.Unlock()
}

func (h *Hub) ASNDB() *asn.DB {
	h.mu.RLock()
	db := h.asnDB
	h.mu.RUnlock()
	return db
}

func (h *Hub) StartScheduler(ctx context.Context) {
	slots := make(chan struct{}, 4)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if h.svc.SweepExpiredUninstalls(ctx) > 0 {
				h.notifyDisplay()
			}
			available := cap(slots) - len(slots)
			if available == 0 {
				continue
			}
			ids, err := h.svc.dueDiagIDs(ctx, now, available)
			if err != nil {
				continue
			}
			for _, dtID := range ids {
				slots <- struct{}{}
				go func() {
					defer func() { <-slots }()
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

// RunTask triggers an immediate one-off bulk throughput run on online Agents.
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
	// Ensure both peers hold current peer grants before firing an on-demand bulk run.
	h.SyncNodes(ctx, nodeA.ID, nodeB.ID)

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
		h.mu.RLock()
		senderConn := h.conns[l.sender.ID]
		recvConn := h.conns[l.receiver.ID]
		h.mu.RUnlock()
		if senderConn == nil {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s: sender %s offline", l.dir, l.sender.Name))
			continue
		}
		if recvConn == nil {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s: receiver %s offline", l.dir, l.receiver.Name))
			continue
		}
		sc, ok := h.buildSchedule(task, l.sender, l.receiver, l.dir, protocols)
		if !ok {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s: receiver host unavailable", l.dir))
			continue
		}
		attHex, _ := randomHex(8)
		attID := "blk_" + attHex
		if err := senderConn.writeEnvelope(ctx, "probe.trigger", ProbeTriggerPayload{
			AttemptID: attID,
			Schedule:  sc,
		}); err != nil {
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

// RunDiag dispatches an on-demand or scheduled diagnostic (http/dns/dot/doh/pmtu/ping/trace)
// to an online Agent over WSS and synchronously awaits the structured result.
func (h *Hub) RunDiag(ctx context.Context, nodeID int64, req DiagRunRequest) (DiagResult, error) {
	return h.RunDiagStream(ctx, nodeID, req, nil)
}

func (h *Hub) RunDiagStream(ctx context.Context, nodeID int64, req DiagRunRequest, onEvent func(DiagEvent)) (DiagResult, error) {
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

	if kind == DiagTrace && node.Telemetry != nil && node.Telemetry.Health != nil {
		caps := node.Telemetry.Health.Capabilities
		proto := strings.ToLower(strings.TrimSpace(req.Protocol))
		if len(caps) > 0 && proto != "" && proto != "auto" && !slices.Contains(caps, "trace_"+proto) {
			return DiagResult{}, ErrBadInput
		}
	}
	if req.TargetAgentID > 0 {
		peer, err := h.svc.GetNode(ctx, req.TargetAgentID)
		if err != nil {
			return DiagResult{}, err
		}
		h.mu.RLock()
		peerConn := h.conns[peer.ID]
		h.mu.RUnlock()
		host := resolvePeerTargetHost(peer, peerConn, req.IPFamily)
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
	var evCh chan DiagEvent
	if onEvent != nil {
		evCh = make(chan DiagEvent, 64)
	}
	h.mu.Lock()
	h.diagWaiters[req.RequestID] = ch
	if evCh != nil {
		h.diagEventSubs[req.RequestID] = evCh
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.diagWaiters, req.RequestID)
		delete(h.diagEventSubs, req.RequestID)
		h.mu.Unlock()
	}()

	if err := ac.writeEnvelope(ctx, "diag.run", req); err != nil {
		return DiagResult{}, err
	}

	waitDur := time.Duration(req.TimeoutSec+10) * time.Second
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	for {
		select {
		case ev := <-evCh:
			onEvent(ev)
		case res := <-ch:
			if res.Kind == DiagTrace && res.Trace != nil {
				h.mu.RLock()
				db := h.asnDB
				h.mu.RUnlock()
				if db != nil {
					db.EnrichTrace(res.Trace)
				}
			}
			for evCh != nil {
				select {
				case ev := <-evCh:
					onEvent(ev)
				default:
					return res, nil
				}
			}
			return res, nil
		case <-timer.C:
			return DiagResult{}, errors.New("agent diagnostic timeout")
		case <-ctx.Done():
			return DiagResult{}, ctx.Err()
		}
	}
}

type BidirectionalDiagResult struct {
	Kind         string      `json:"kind"`
	IPFamily     string      `json:"ip_family,omitempty"`
	Forward      *DiagResult `json:"forward,omitempty"`
	Reverse      *DiagResult `json:"reverse,omitempty"`
	ForwardError string      `json:"forward_error,omitempty"`
	ReverseError string      `json:"reverse_error,omitempty"`
}

func resolvePeerTargetHost(peer Node, peerConn *agentConn, ipFamily string) string {
	fam := strings.ToLower(strings.TrimSpace(ipFamily))
	v4 := strings.TrimSpace(peer.ProbeHostV4)
	if v4 == "" {
		v4 = strings.TrimSpace(peer.PublicIPv4)
	}
	v6 := strings.TrimSpace(peer.ProbeHostV6)
	if v6 == "" {
		v6 = strings.TrimSpace(peer.PublicIPv6)
	}
	switch fam {
	case IPFamilyV6:
		if v6 != "" {
			return v6
		}
	case IPFamilyV4:
		if v4 != "" {
			return v4
		}
	}
	if h := strings.TrimSpace(peer.ProbeHost); h != "" {
		return h
	}
	if v4 != "" {
		return v4
	}
	if v6 != "" {
		return v6
	}
	if peerConn != nil {
		return peerConn.remoteIP
	}
	return ""
}

func (h *Hub) RunBidirectionalDiag(ctx context.Context, req DiagRunRequest) (BidirectionalDiagResult, error) {
	if req.AgentID <= 0 || req.TargetAgentID <= 0 || req.AgentID == req.TargetAgentID {
		return BidirectionalDiagResult{}, ErrBadInput
	}
	// Keep both directions of a bidirectional trace on the same protocol when auto is requested,
	// avoiding asymmetric icmp/udp hops between privileged and unprivileged nodes.
	if req.Kind == DiagTrace {
		p := strings.ToLower(strings.TrimSpace(req.Protocol))
		if p == "" || p == "auto" {
			req.Protocol = "udp"
			for _, id := range []int64{req.AgentID, req.TargetAgentID} {
				n, err := h.svc.GetNode(ctx, id)
				if err != nil {
					return BidirectionalDiagResult{}, err
				}
				if n.OS == "windows" || (n.Telemetry != nil && n.Telemetry.Health != nil && len(n.Telemetry.Health.Capabilities) > 0 && !slices.Contains(n.Telemetry.Health.Capabilities, "trace_udp")) {
					req.Protocol = "icmp"
					break
				}
			}
		}
	}
	out := BidirectionalDiagResult{
		Kind:     req.Kind,
		IPFamily: req.IPFamily,
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r, err := h.RunDiag(ctx, req.AgentID, req)
		if err != nil {
			out.ForwardError = err.Error()
			return
		}
		out.Forward = &r
	}()
	go func() {
		defer wg.Done()
		rev := req
		rev.AgentID = req.TargetAgentID
		rev.TargetAgentID = req.AgentID
		r, err := h.RunDiag(ctx, rev.AgentID, rev)
		if err != nil {
			out.ReverseError = err.Error()
			return
		}
		out.Reverse = &r
	}()
	wg.Wait()
	if out.Forward == nil && out.Reverse == nil {
		return out, fmt.Errorf("forward: %s; reverse: %s", out.ForwardError, out.ReverseError)
	}
	return out, nil
}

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

var ErrProcessDenied = errors.New("process access denied")

// RequestProcSnapshot shares a short-lived sample between concurrent viewers.
func (h *Hub) RequestProcSnapshot(ctx context.Context, nodeID int64, topK int) (metrics.ProcSnapshot, error) {
	n, err := h.svc.GetNode(ctx, nodeID)
	if err != nil {
		return metrics.ProcSnapshot{}, err
	}
	if !n.ProcLive || n.Disabled {
		return metrics.ProcSnapshot{}, ErrProcessDenied
	}
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return metrics.ProcSnapshot{}, ErrOffline
	}
	ac.procMu.Lock()
	defer ac.procMu.Unlock()
	if err := ctx.Err(); err != nil {
		return metrics.ProcSnapshot{}, err
	}
	if ac.procCache == nil || ac.procVersion != n.ConfigVersion || time.Since(ac.procAt) >= 2*time.Second {
		snap, err := h.fetchProcesses(ctx, ac, n)
		if err != nil {
			return metrics.ProcSnapshot{}, err
		}
		ac.procCache = &snap
		ac.procVersion = n.ConfigVersion
		ac.procAt = time.Now()
		time.AfterFunc(2*time.Second, func() {
			ac.procMu.Lock()
			defer ac.procMu.Unlock()
			if ac.procCache == &snap {
				ac.procCache = nil
			}
		})
	}
	cur, err := h.svc.GetNode(ctx, nodeID)
	if err != nil || !cur.ProcLive || cur.Disabled || cur.ConfigVersion != n.ConfigVersion {
		return metrics.ProcSnapshot{}, ErrProcessDenied
	}
	snap := *ac.procCache
	if topK > 0 && topK < len(snap.Entries) {
		snap.Entries = snap.Entries[:topK]
	}
	return snap, nil
}

func (h *Hub) fetchProcesses(ctx context.Context, ac *agentConn, n Node) (metrics.ProcSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	reqHex, err := randomHex(8)
	if err != nil {
		return metrics.ProcSnapshot{}, err
	}
	reqID := fmt.Sprintf("proc_%d_%s", n.ID, reqHex)
	ch := make(chan metrics.ProcSnapshot, 1)
	h.mu.Lock()
	h.procWaiters[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.procWaiters, reqID)
		h.mu.Unlock()
	}()
	if err := ac.writeEnvelope(ctx, "proc.snapshot", map[string]any{
		"request_id": reqID,
		"command":    n.ProcCmd,
		"version":    n.ConfigVersion,
	}); err != nil {
		return metrics.ProcSnapshot{}, err
	}
	select {
	case snap := <-ch:
		if snap.TS == 0 {
			return metrics.ProcSnapshot{}, ErrProcessDenied
		}
		if !n.ProcCmd {
			for i := range snap.Entries {
				snap.Entries[i].Cmdline = ""
			}
		}
		return snap, nil
	case <-ctx.Done():
		return metrics.ProcSnapshot{}, ctx.Err()
	}
}

// RequestHostSnapshot asks an online Agent to capture a complete point-in-time snapshot
// (telemetry, oversell signals, latency metrics, and Top-K processes) for troubleshooting.
func (h *Hub) RequestHostSnapshot(ctx context.Context, nodeID int64, topK int, runBench bool) (HostSnapshot, error) {
	if topK <= 0 {
		topK = 20
	}
	if topK > 50 {
		topK = 50
	}
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return HostSnapshot{}, ErrOffline
	}
	reqHex, err := randomHex(8)
	if err != nil {
		return HostSnapshot{}, err
	}
	reqID := "host_" + reqHex
	ch := make(chan HostSnapshot, 1)
	h.mu.Lock()
	h.hostWaiters[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.hostWaiters, reqID)
		h.mu.Unlock()
	}()
	if err := ac.writeEnvelope(ctx, "host.snapshot", map[string]any{
		"request_id": reqID,
		"top_k":      topK,
		"run_bench":  runBench,
	}); err != nil {
		return HostSnapshot{}, err
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case snap := <-ch:
		if procs, err := h.RequestProcSnapshot(ctx, nodeID, topK); err == nil {
			snap.Processes = procs
		}
		return snap, nil
	case <-timer.C:
		return HostSnapshot{}, errors.New("agent host snapshot timeout")
	case <-ctx.Done():
		return HostSnapshot{}, ctx.Err()
	}
}

// RequestHealthProbe triggers an immediate bounded oversell & latency micro-benchmark on an online Agent.
func (h *Hub) RequestHealthProbe(ctx context.Context, nodeID int64) (HostHealth, error) {
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return HostHealth{}, ErrOffline
	}
	reqHex, err := randomHex(8)
	if err != nil {
		return HostHealth{}, err
	}
	reqID := "hprb_" + reqHex
	ch := make(chan HostHealth, 1)
	h.mu.Lock()
	h.healthWaiters[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.healthWaiters, reqID)
		h.mu.Unlock()
	}()
	if err := ac.writeEnvelope(ctx, "health.probe", map[string]any{
		"request_id": reqID,
	}); err != nil {
		return HostHealth{}, err
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res, nil
	case <-timer.C:
		return HostHealth{}, errors.New("agent health probe timeout")
	case <-ctx.Done():
		return HostHealth{}, ctx.Err()
	}
}

func (h *Hub) TriggerUninstall(ctx context.Context, nodeID int64) (Node, bool, error) {
	node, err := h.svc.BeginUninstall(ctx, nodeID)
	if err != nil {
		return Node{}, false, err
	}
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	dispatched := false
	if ac != nil {
		if err := ac.writeEnvelope(ctx, "agent.uninstall", map[string]any{"node_id": nodeID}); err == nil {
			dispatched = true
		}
	}
	h.notifyDisplay()
	if !dispatched {
		// Node is offline; credential is already revoked and timeout sweeper will finalize removal.
		return node, false, nil
	}
	return node, true, nil
}

func (h *Hub) HandleConnect(w http.ResponseWriter, r *http.Request) {
	cred := extractBearer(r)
	node, err := h.svc.VerifyCredential(r.Context(), cred)
	if err != nil {
		if errors.Is(err, ErrRevoked) {
			http.Error(w, "agent revoked", http.StatusGone)
			return
		}
		if errors.Is(err, ErrDisabled) {
			http.Error(w, "agent disabled", http.StatusForbidden)
			return
		}
		if errors.Is(err, ErrUnauthorized) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(512 * 1024)
	recordCtrl := func(nodeID int64, rxRaw, txRaw int64) {
		ms := h.svc.Metrics()
		if ms == nil {
			return
		}
		nowTS := time.Now().UTC().Unix()
		// From Backend perspective, rxRaw is ingress to Backend (egress from Agent).
		ms.BufferTraffic(metrics.TrafficDelta{
			NodeID:    0,
			TS:        nowTS,
			CtrlRawRx: rxRaw,
			CtrlRawTx: txRaw,
		})
		ms.BufferTraffic(metrics.TrafficDelta{
			NodeID:    nodeID,
			TS:        nowTS,
			CtrlRawRx: txRaw,
			CtrlRawTx: rxRaw,
		})
	}
	ac := &agentConn{nodeID: node.ID, conn: conn, remoteIP: remoteHostIP(r), onBytes: recordCtrl}

	h.mu.Lock()
	prev := h.conns[node.ID]
	h.conns[node.ID] = ac
	h.mu.Unlock()
	if prev != nil {
		_ = prev.conn.CloseNow()
	}

	defer func() {
		h.mu.Lock()
		if h.conns[node.ID] == ac {
			delete(h.conns, node.ID)
		}
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "")
		h.notifyDisplay()
	}()

	h.queueConfig(node.ID)
	refreshAddress := func(v4, v6 string, tel *Telemetry) {
		if tel != nil {
			if v4 == "" {
				v4 = tel.PublicIPv4
			}
			if v6 == "" {
				v6 = tel.PublicIPv6
			}
		}
		v4 = sanitizePublicIP(v4, false)
		v6 = sanitizePublicIP(v6, true)
		if (v4 != "" && v4 != node.PublicIPv4) || (v6 != "" && v6 != node.PublicIPv6) {
			if v4 != "" {
				node.PublicIPv4 = v4
			}
			if v6 != "" {
				node.PublicIPv6 = v6
			}
			h.queueConfig(node.ID)
		}
	}

	var previous *Telemetry
	for {
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		h.mu.RLock()
		current := h.conns[node.ID] == ac
		h.mu.RUnlock()
		if !current {
			return
		}
		recordCtrl(node.ID, int64(len(data)), 0)
		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil || env.V != ProtocolVersion {
			continue
		}
		switch env.Type {
		case "agent.hello":
			var p HelloPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				previous = p.Telemetry
				if h.svc.RecordHello(r.Context(), node.ID, p) == nil {
					refreshAddress(p.PublicIPv4, p.PublicIPv6, p.Telemetry)
					if node.Version != p.Version {
						h.queueConfig(node.ID)
					}
				}
				h.notifyDisplay()
			}
		case "agent.heartbeat":
			var p HeartbeatPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				if !p.expand(previous) {
					return
				}
				if p.Telemetry != nil {
					previous = p.Telemetry
				}
				if h.svc.RecordHeartbeatPayload(r.Context(), node.ID, p) == nil {
					refreshAddress(p.PublicIPv4, p.PublicIPv6, p.Telemetry)
				}
				h.notifyDisplay()
			}
		case "config.ack":
			var p ConfigAckPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				if p.Error != "" {
					ac.writeMu.Lock()
					ac.lastConfig = [sha256.Size]byte{}
					ac.writeMu.Unlock()
				}
				_ = h.svc.RecordConfigAck(r.Context(), node.ID, p)
			}
		case "update.status":
			var p UpdateStatusPayload
			if json.Unmarshal(env.Payload, &p) == nil {
				_ = h.svc.RecordUpdateStatus(r.Context(), node.ID, p)
				h.notifyDisplay()
			}
		case "agent.uninstalled":
			_ = h.svc.FinalizeUninstall(context.Background(), node.ID)
			h.notifyDisplay()
			return
		case "probe.light_batch":
			var batch LightBatchPayload
			if json.Unmarshal(env.Payload, &batch) == nil && len(batch.Samples) > 0 {
				if ms := h.svc.Metrics(); ms != nil {
					// Account approximate light-probe wire bytes (default 64B payload + ~48B header per observation).
					estBytes := int64(len(batch.Samples)) * 112
					ms.BufferTraffic(metrics.TrafficDelta{
						NodeID:  node.ID,
						TS:      time.Now().UTC().Unix(),
						ProbeRx: estBytes,
						ProbeTx: estBytes,
					})
				}
				if err := h.svc.RecordProbeLightBatch(r.Context(), batch.Samples); err == nil {
					ticks := make([]PublicProbeLightTick, 0, len(batch.Samples))
					for _, sm := range batch.Samples {
						if sm.TaskID <= 0 {
							continue
						}
						ticks = append(ticks, PublicProbeLightTick{
							TaskID:    sm.TaskID,
							Direction: sm.Direction,
							Protocol:  sm.Protocol,
							IPFamily:  sm.IPFamily,
							TS:        sm.TS,
							OK:        sm.OK,
							RTTMS:     sm.RTTMS,
							ConnectMS: sm.ConnectMS,
							Retrans:   sm.RetransDelta,
						})
					}
					h.notifyProbeTicks(ticks)
				} else {
					slog.Error("轻量探测批次写入失败", "node_id", node.ID, "err", err)
				}
			}
		case "probe.report":
			var rep ProbeReport
			if json.Unmarshal(env.Payload, &rep) == nil {
				if ms := h.svc.Metrics(); ms != nil && (rep.BytesSent > 0 || rep.BytesReceived > 0) {
					ms.BufferTraffic(metrics.TrafficDelta{
						NodeID:  node.ID,
						TS:      time.Now().UTC().Unix(),
						ProbeTx: rep.BytesSent,
						ProbeRx: rep.BytesReceived,
					})
				}
				if err := h.svc.RecordProbeReport(r.Context(), node.ID, rep); err == nil {
					_ = ac.writeEnvelope(r.Context(), "probe.ack", map[string]any{
						"attempt_id": rep.AttemptID,
						"protocol":   rep.Protocol,
						"direction":  rep.Direction,
					})
				} else {
					slog.Error("探测结果写入失败", "node_id", node.ID, "err", err)
				}
			}
		case "proc.report":
			var snap metrics.ProcSnapshot
			if json.Unmarshal(env.Payload, &snap) == nil && len(snap.Entries) > 0 {
				if ms := h.svc.Metrics(); ms != nil {
					_ = ms.RecordProcSnapshot(r.Context(), node.ID, snap)
				}
			}
		case "anomaly.event":
			var ev metrics.AnomalyEvent
			if json.Unmarshal(env.Payload, &ev) == nil && ev.Kind != "" {
				ev.NodeID = node.ID
				if ms := h.svc.Metrics(); ms != nil {
					_, _ = ms.RecordAnomalyEvent(r.Context(), ev)
				}
			}
		case "proc.snapshot.result":
			var res struct {
				RequestID string               `json:"request_id"`
				Allowed   bool                 `json:"allowed"`
				Snapshot  metrics.ProcSnapshot `json:"snapshot"`
			}
			if json.Unmarshal(env.Payload, &res) == nil && strings.HasPrefix(res.RequestID, fmt.Sprintf("proc_%d_", node.ID)) {
				if !res.Allowed {
					res.Snapshot = metrics.ProcSnapshot{}
				}
				h.mu.RLock()
				ch := h.procWaiters[res.RequestID]
				h.mu.RUnlock()
				if ch != nil {
					select {
					case ch <- res.Snapshot:
					default:
					}
				}
			}
		case "host.snapshot.result":
			var res struct {
				RequestID string       `json:"request_id"`
				Snapshot  HostSnapshot `json:"snapshot"`
			}
			if json.Unmarshal(env.Payload, &res) == nil && res.RequestID != "" {
				nowUnix := res.Snapshot.TS
				if nowUnix <= 0 {
					nowUnix = time.Now().UTC().Unix()
					res.Snapshot.TS = nowUnix
				}
				if res.Snapshot.Telemetry.Health != nil {
					hs := res.Snapshot.Telemetry.Health.ToSample(node.ID, nowUnix)
					ev := res.Snapshot.Telemetry.Health.evaluate(hs)
					res.Snapshot.Telemetry.Health.ApplyOversell(ev)
					hs.OversellScore = ev.Score
					hs.OversellLevel = ev.Level
					if ms := h.svc.Metrics(); ms != nil {
						_ = ms.RecordHealthSample(r.Context(), hs)
					}
				}
				res.Snapshot.Processes = metrics.ProcSnapshot{}
				h.mu.RLock()
				ch := h.hostWaiters[res.RequestID]
				h.mu.RUnlock()
				if ch != nil {
					select {
					case ch <- res.Snapshot:
					default:
					}
				}
			}
		case "health.probe.result":
			var res struct {
				RequestID string     `json:"request_id"`
				TS        int64      `json:"ts"`
				Health    HostHealth `json:"health"`
			}
			if json.Unmarshal(env.Payload, &res) == nil && res.RequestID != "" {
				ts := res.TS
				if ts <= 0 {
					ts = time.Now().UTC().Unix()
				}
				hs := res.Health.ToSample(node.ID, ts)
				ev := res.Health.evaluate(hs)
				res.Health.ApplyOversell(ev)
				hs.OversellScore = ev.Score
				hs.OversellLevel = ev.Level
				if ms := h.svc.Metrics(); ms != nil {
					_ = ms.RecordHealthSample(r.Context(), hs)
				}
				h.mu.RLock()
				ch := h.healthWaiters[res.RequestID]
				h.mu.RUnlock()
				if ch != nil {
					select {
					case ch <- res.Health:
					default:
					}
				}
			}
		case "diag.event":
			var ev DiagEvent
			if json.Unmarshal(env.Payload, &ev) == nil && ev.RequestID != "" {
				h.mu.RLock()
				evCh := h.diagEventSubs[ev.RequestID]
				h.mu.RUnlock()
				if evCh != nil {
					select {
					case evCh <- ev:
					default:
					}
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
		case "ops.audit_batch":
			var batch OpsAuditBatch
			if json.Unmarshal(env.Payload, &batch) == nil {
				if ms := h.svc.Metrics(); ms != nil {
					if len(batch.AuthMinutes) > 0 {
						_ = ms.RecordAuthMinutes(r.Context(), node.ID, batch.AuthMinutes)
					}
					if len(batch.DriftEvents) > 0 {
						_ = ms.RecordDriftEvents(r.Context(), node.ID, batch.DriftEvents)
					}
					if len(batch.KernelEvents) > 0 {
						_ = ms.RecordKernelEvents(r.Context(), node.ID, batch.KernelEvents)
					}
					if batch.PkgInventory != nil {
						inv := *batch.PkgInventory
						inv.NodeID = node.ID
						_ = ms.RecordPkgInventory(r.Context(), inv)
					}
				}
			}
		case "ops.capabilities.result", "ops.pkg_check.result", "ops.pkg_upgrade.result", "shell.exec.result", "shell.reboot.result":
			var meta struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(env.Payload, &meta) == nil && meta.RequestID != "" {
				h.deliverOpsResult(meta.RequestID, env.Payload)
			}
		}
	}
}
