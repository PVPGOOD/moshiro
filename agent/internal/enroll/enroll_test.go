package enroll

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestRunAndSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/agent/enroll" {
			http.NotFound(w, r)
			return
		}
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token != "mst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Config{
			NodeID:         7,
			Name:           "node-7",
			Credential:     "msa_secret_value",
			ProbePort:      19400,
			Protocols:      []string{"tcp", "quic"},
			HeartbeatSec:   15,
			MaxBandwidthMB: 100,
			MaxConcurrency: 2,
		})
	}))
	defer srv.Close()

	cfg, err := Run(context.Background(), srv.Client(), srv.URL, "mst_test", "v0.3.0", "abc1234")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if cfg.NodeID != 7 || cfg.Credential != "msa_secret_value" || cfg.BackendURL != srv.URL {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	target := filepath.Join(t.TempDir(), "agent.json")
	if err := Save(target, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
}
