package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalAPIEndpoints(t *testing.T) {
	srv := New(Snapshot{
		NodeID:     1,
		Name:       "edge-1",
		Version:    "v0.3.0",
		OS:         "linux",
		Arch:       "amd64",
		Connected:  false,
		WorkState:  "idle",
		ProbePort:  19400,
		ProbeReady: true,
		Protocols:  []string{"tcp", "quic"},
	}, ConfigView{
		BackendURL:     "https://ops.example.com",
		ProbePort:      19400,
		Protocols:      []string{"tcp", "quic"},
		HeartbeatSec:   15,
		MaxBandwidthMB: 100,
		MaxConcurrency: 2,
	})

	// Disconnected healthz returns 503 degraded.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when disconnected, got %d", rec.Code)
	}

	// Once connected, healthz returns 200 ok.
	srv.UpdateStatus(func(s *Snapshot) { s.Connected = true })
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 when connected, got %d", rec.Code)
	}

	// /config never exposes credentials.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /config, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "credential") {
		t.Fatalf("credential leaked in /config: %s", rec.Body.String())
	}
	var cfg ConfigView
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode /config: %v", err)
	}
	if cfg.ProbePort != 19400 {
		t.Fatalf("unexpected probe_port: %d", cfg.ProbePort)
	}
}
