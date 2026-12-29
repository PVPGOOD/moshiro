package localapi

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"moshiro-agent/internal/telemetry"
)

// Snapshot contains the safe, credential-free runtime state exposed by the local REST API.
type Snapshot struct {
	NodeID          int64               `json:"node_id"`
	Name            string              `json:"name"`
	Version         string              `json:"version"`
	Commit          string              `json:"commit"`
	OS              string              `json:"os"`
	Arch            string              `json:"arch"`
	Connected       bool                `json:"connected"`
	WorkState       string              `json:"work_state"`
	ProbePort       int                 `json:"probe_port"`
	ProbeReady      bool                `json:"probe_ready"`
	TCPReady        bool                `json:"tcp_ready"`
	QUICReady       bool                `json:"quic_ready"`
	QUICALPN        string              `json:"quic_alpn,omitempty"`
	QUICError       string              `json:"quic_error,omitempty"`
	PublicIPv4      string              `json:"public_ipv4,omitempty"`
	PublicIPv6      string              `json:"public_ipv6,omitempty"`
	ConfigVersion   int                 `json:"config_version,omitempty"`
	Protocols       []string            `json:"protocols"`
	UpdateState     string              `json:"update_state,omitempty"`
	Telemetry       *telemetry.Snapshot `json:"telemetry,omitempty"`
	LastHeartbeatAt string              `json:"last_heartbeat_at,omitempty"`
	LastError       string              `json:"last_error,omitempty"`
}

// ConfigView is the read-only effective config view (must never carry credentials).
type ConfigView struct {
	BackendURL             string   `json:"backend_url"`
	ConfigVersion          int      `json:"config_version,omitempty"`
	ProbePort              int      `json:"probe_port"`
	Protocols              []string `json:"protocols"`
	HeartbeatSec           int      `json:"heartbeat_sec"`
	TelemetrySampleSec     int      `json:"telemetry_sample_sec,omitempty"`
	TelemetryReportSec     int      `json:"telemetry_report_sec,omitempty"`
	LightReportSec         int      `json:"light_report_sec,omitempty"`
	MaxBandwidthMB         int      `json:"max_bandwidth_mb"`
	MaxConcurrency         int      `json:"max_concurrency"`
	AutoUpdate             bool     `json:"auto_update"`
	UpdateCheckIntervalMin int      `json:"update_check_interval_min,omitempty"`
	UpdateChannel          string   `json:"update_channel,omitempty"`
	UpdatePinnedVersion    string   `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     string   `json:"update_download_base,omitempty"`
	Paused                 bool     `json:"paused"`
	AllowOpsPatch          bool     `json:"allow_ops_patch"`
	AllowShellExec         bool     `json:"allow_shell_exec"`
	AllowShellReboot       bool     `json:"allow_shell_reboot"`
	OpsHelperPath          string   `json:"ops_helper_path,omitempty"`
	OpsHelperSocket        string   `json:"ops_helper_socket,omitempty"`
	OpsAllowedPackages     []string `json:"ops_allowed_packages,omitempty"`
	AuditCollectEnabled    bool     `json:"audit_collect_enabled"`
}

type Server struct {
	mu        sync.RWMutex
	startedAt time.Time
	status    Snapshot
	config    ConfigView
	onReload  func() (ConfigView, error)
	mux       *http.ServeMux
}

func New(status Snapshot, cfg ConfigView) *Server {
	if status.WorkState == "" {
		status.WorkState = "idle"
	}
	s := &Server{
		startedAt: time.Now(),
		status:    status,
		config:    cfg,
		mux:       http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /status", s.handleStatus)
	s.mux.HandleFunc("GET /config", s.handleConfig)
	s.mux.HandleFunc("POST /reload", s.handleReload)
	return s
}

func (s *Server) SetReloadHandler(fn func() (ConfigView, error)) {
	s.mu.Lock()
	s.onReload = fn
	s.mu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) UpdateStatus(fn func(*Snapshot)) {
	s.mu.Lock()
	fn(&s.status)
	s.mu.Unlock()
}

func (s *Server) UpdateConfig(cfg ConfigView) {
	s.mu.Lock()
	s.config = cfg
	s.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	st := s.status
	s.mu.RUnlock()
	code := http.StatusOK
	health := "ok"
	if !st.Connected || !st.ProbeReady {
		code = http.StatusServiceUnavailable
		health = "degraded"
	}
	writeJSON(w, code, map[string]any{
		"status":      health,
		"version":     st.Version,
		"connected":   st.Connected,
		"probe_ready": st.ProbeReady,
		"work_state":  st.WorkState,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	st := s.status
	started := s.startedAt
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":           st.NodeID,
		"name":              st.Name,
		"version":           st.Version,
		"commit":            st.Commit,
		"os":                st.OS,
		"arch":              st.Arch,
		"connected":         st.Connected,
		"work_state":        st.WorkState,
		"probe_port":        st.ProbePort,
		"probe_ready":       st.ProbeReady,
		"tcp_ready":         st.TCPReady,
		"quic_ready":        st.QUICReady,
		"quic_alpn":         st.QUICALPN,
		"quic_error":        st.QUICError,
		"public_ipv4":       st.PublicIPv4,
		"public_ipv6":       st.PublicIPv6,
		"config_version":    st.ConfigVersion,
		"protocols":         st.Protocols,
		"update_state":      st.UpdateState,
		"telemetry":         st.Telemetry,
		"uptime_sec":        int64(time.Since(started).Seconds()),
		"last_heartbeat_at": st.LastHeartbeatAt,
		"last_error":        st.LastError,
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	cfg := s.config
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleReload(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	fn := s.onReload
	s.mu.RUnlock()
	if fn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "error",
			"error":  "reload handler not ready",
		})
		return
	}
	cfg, err := fn()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"status": "error",
			"error":  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "reloaded",
		"config": cfg,
	})
}
