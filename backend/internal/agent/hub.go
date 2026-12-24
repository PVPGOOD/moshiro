package agent

import (
	"context"
	"encoding/json"
	"errors"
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
	WorkState  string `json:"work_state"`
	ProbeReady bool   `json:"probe_ready"`
	LastError  string `json:"last_error,omitempty"`
}

type ConfigSyncPayload struct {
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
	Paused         bool     `json:"paused"`
}

// Hub tracks active Agent WSS connections (one active connection per node).
type Hub struct {
	svc   *Service
	mu    sync.RWMutex
	conns map[int64]*websocket.Conn
}

func NewHub(svc *Service) *Hub {
	return &Hub{
		svc:   svc,
		conns: make(map[int64]*websocket.Conn),
	}
}

func extractBearer(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

func writeEnvelope(ctx context.Context, conn *websocket.Conn, msgType string, payload any) error {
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
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, frame)
}

func configPayload(n Node) ConfigSyncPayload {
	return ConfigSyncPayload{
		ProbePort:      n.ProbePort,
		Protocols:      n.Protocols,
		HeartbeatSec:   n.HeartbeatSec,
		MaxBandwidthMB: n.MaxBandwidthMB,
		MaxConcurrency: n.MaxConcurrency,
		Paused:         n.Paused,
	}
}

func (h *Hub) Disconnect(id int64) {
	h.mu.Lock()
	conn := h.conns[id]
	delete(h.conns, id)
	h.mu.Unlock()
	if conn != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "disconnected")
	}
}

func (h *Hub) PushConfig(ctx context.Context, node Node) {
	h.mu.RLock()
	conn := h.conns[node.ID]
	h.mu.RUnlock()
	if conn == nil {
		return
	}
	_ = writeEnvelope(ctx, conn, "config.sync", configPayload(node))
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
	conn.SetReadLimit(64 * 1024)

	// One active connection per node.
	h.mu.Lock()
	if prev := h.conns[node.ID]; prev != nil {
		_ = prev.Close(websocket.StatusGoingAway, "replaced by new connection")
	}
	h.conns[node.ID] = conn
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		if h.conns[node.ID] == conn {
			delete(h.conns, node.ID)
		}
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	// Push current effective config immediately after connecting.
	_ = writeEnvelope(r.Context(), conn, "config.sync", configPayload(node))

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
				_ = h.svc.RecordHeartbeat(r.Context(), node.ID, p.WorkState, p.LastError)
			}
		case "probe.report":
			var rep ProbeReport
			if json.Unmarshal(env.Payload, &rep) == nil {
				if err := h.svc.RecordProbeReport(r.Context(), node.ID, rep); err == nil {
					_ = writeEnvelope(r.Context(), conn, "probe.ack", map[string]any{"attempt_id": rep.AttemptID})
				}
			}
		}
	}
}
