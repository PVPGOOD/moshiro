package enroll

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"testing"
)

func TestRun(t *testing.T) {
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
}

func TestManagementProxy(t *testing.T) {
	for _, raw := range []string{"http://user:pw@example.com:80", "http://localhost:65536", "http://localhost:0", "http://host:80/path", "https://host:88"} {
		if _, err := BackendTransport(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	original := http.DefaultTransport
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.Host != "example.invalid" {
			t.Errorf("unexpected target %s", r.Host)
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	tr, err := BackendTransport(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Transport: tr}
	resp, err := client.Get("http://example.invalid/check")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 || http.DefaultTransport != original {
		t.Fatal("unexpected proxy routing")
	}
}
