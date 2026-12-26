package console

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/traffic"
)

func TestTrafficCompressionAndCorrelatedAuditMCP(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(filepath.Join(dir, "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ts, err := traffic.Open(filepath.Join(dir, "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	c.SetTraffic(ts)
	c.Mount(http.NewServeMux())

	ctx := context.Background()
	now := time.Now().UTC()
	nowUnix := now.Unix()

	// 1. Flood 100 healthz + 50 asset 2xx noise requests, plus 6 suspicious login failures.
	for i := 0; i < 100; i++ {
		ts.Record(traffic.Event{Ts: nowUnix, Method: "GET", Path: "/api/healthz", Kind: traffic.KindAPI, Status: 200, LatencyMs: 1, Bytes: 64, IP: "10.0.0.1"})
	}
	for i := 0; i < 50; i++ {
		ts.Record(traffic.Event{Ts: nowUnix, Method: "GET", Path: "/assets/app.js", Kind: traffic.KindAsset, Status: 200, LatencyMs: 2, Bytes: 4096, IP: "10.0.0.2"})
	}
	for i := 0; i < 6; i++ {
		ts.Record(traffic.Event{Ts: nowUnix, Method: "POST", Path: "/api/v1/auth/login", Kind: traffic.KindAPI, Status: 401, LatencyMs: 12, Bytes: 128, IP: "203.0.113.9", RequestID: "req-attack"})
	}
	ts.Flush()

	var rawCount, rollupCount int
	_ = ts.DB().QueryRow(`SELECT COUNT(*) FROM traffic_events`).Scan(&rawCount)
	_ = ts.DB().QueryRow(`SELECT COUNT(*) FROM traffic_rollup_minutely`).Scan(&rollupCount)
	if rawCount != 6 {
		t.Fatalf("expected only 6 non-noise raw traffic_events rows, got %d (rollup=%d)", rawCount, rollupCount)
	}
	if rollupCount < 3 {
		t.Fatalf("expected folded rollup buckets for healthz/asset/login, got %d", rollupCount)
	}

	// 2. Flood 60 read-only mcp_tool_called events AFTER a real login_failed event (previously blinded pageSize=50!).
	_ = c.audit.Record(ctx, nil, auditEvent{
		Action:    "login_failed",
		Actor:     "admin",
		Target:    "admin",
		IP:        "203.0.113.9",
		RequestID: "req-attack",
	})
	for i := 0; i < 60; i++ {
		_ = c.audit.Record(ctx, nil, auditEvent{
			Action: "mcp_tool_called",
			Actor:  "key:poller",
			Target: "agents:read",
			Detail: "agents_list",
		})
	}
	// Backdate 1 noisy read row for audit_prune verification.
	_, _ = c.db.Exec(`UPDATE audit_events SET created_at = ? WHERE id = (SELECT id FROM audit_events WHERE action='mcp_tool_called' ORDER BY id ASC LIMIT 1)`,
		now.AddDate(0, 0, -10).Format(time.RFC3339))

	rwKey, err := c.apikeys.Create(ctx, "admin", apikey.CreateInput{
		Name:   "sec-agent",
		Scopes: []string{apikey.ScopeAuditRead, apikey.ScopeTrafficRead, apikey.ScopeStorageWrite},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := c.mcp

	// 3. security_investigate must see login_failed despite 60 newer read-only MCP events.
	resp, code := callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "security_investigate",
		"arguments": map[string]any{"range": "1h", "step_sec": 300, "ip": "203.0.113.9"},
	})
	txt := mcpToolText(t, resp)
	if code != 200 || !strings.Contains(txt, "login_failed") || !strings.Contains(txt, "req-attack") {
		t.Fatalf("expected correlated login_failed + req-attack, got %s", txt)
	}

	// 4. security_suspicious_history must flag 203.0.113.9 from compressed rollup + audit.
	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "security_suspicious_history",
		"arguments": map[string]any{"range": "24h", "min_errors": 3},
	})
	susTxt := mcpToolText(t, resp)
	if !strings.Contains(susTxt, "203.0.113.9") || !strings.Contains(susTxt, "sensitive_burst") {
		t.Fatalf("expected suspicious IP 203.0.113.9 with sensitive_burst, got %s", susTxt)
	}

	// 5. traffic_rollup_series with include_noise=false should hide healthz/assets and return only 6 login requests.
	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "traffic_rollup_series",
		"arguments": map[string]any{"range": "1h", "step_sec": 60, "include_noise": false},
	})
	if rtxt := mcpToolText(t, resp); !strings.Contains(rtxt, `"requests":6`) {
		t.Fatalf("expected 6 non-noise requests in rollup series, got %s", rtxt)
	}

	// 6. audit_prune must remove only the 10-day-old read-only MCP noise row and keep login_failed.
	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "audit_prune",
		"arguments": map[string]any{"noise_days": 7, "security_days": 90, "dry_run": false},
	})
	if ptxt := mcpToolText(t, resp); !strings.Contains(ptxt, `"noise_rows":1`) || !strings.Contains(ptxt, `"security_rows":0`) {
		t.Fatalf("unexpected audit_prune result: %s", ptxt)
	}
}
