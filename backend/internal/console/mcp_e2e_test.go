package console

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/traffic"
)

func callMCPRPC(t *testing.T, srv http.Handler, secret, method string, params any) (map[string]any, int) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid jsonrpc response (%d): %s", rec.Code, rec.Body.String())
	}
	return resp, rec.Code
}

func mcpToolText(t *testing.T, resp map[string]any) string {
	t.Helper()
	if errObj, hasErr := resp["error"]; hasErr && errObj != nil {
		t.Fatalf("unexpected rpc error: %+v", errObj)
	}
	res := resp["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("unexpected tool error: %+v", res["content"])
	}
	items := res["content"].([]any)
	return items[0].(map[string]any)["text"].(string)
}

func TestMCPEndToEndReadWriteAndScopes(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(filepath.Join(dir, "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ms, err := metrics.Open(filepath.Join(dir, "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()
	ts, err := traffic.Open(filepath.Join(dir, "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	c.SetMetrics(ms)
	c.SetTraffic(ts)

	ctx := context.Background()
	node, err := c.agents.CreateNode(ctx, "http://127.0.0.1:8080", agent.CreateNodeInput{Name: "hk-1"})
	if err != nil {
		t.Fatal(err)
	}

	enabled := true
	if _, err := c.agents.UpdateNode(ctx, node.Node.ID, agent.UpdateNodeInput{ProcHistory: &enabled}); err != nil {
		t.Fatal(err)
	}
	// Seed legacy & unmanaged files + 2-month old sealed telemetry/proc/traffic data.
	_ = os.WriteFile(filepath.Join(dir, "ip2region.xdb"), []byte("old-ip2region"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "web-staging"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "web-staging", "partial.tar.gz"), []byte("partial"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "operator.txt"), []byte("keep-me"), 0o600)

	oldTS := time.Now().UTC().AddDate(0, 0, -45).Truncate(time.Hour).Unix()
	if err := ms.RecordTelemetryBatch(ctx, []metrics.TelemetrySample{
		{NodeID: node.Node.ID, TS: oldTS, CPUPercent: 42.5, CPUFreqMHz: 3100, MemPercent: 55.2, DiskPercent: 38.0, ProcessCount: 108, NetRxBytesPerSec: 4096, NetTxBytesPerSec: 2048},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ms.SealMinutelyTelemetry(ctx, time.Now().UTC().Add(-24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := ms.RecordProcSnapshot(ctx, node.Node.ID, metrics.ProcSnapshot{
		TS:      oldTS,
		Entries: []metrics.ProcEntry{{PID: 777, Comm: "nginx", CPUPercent: 12.3, RSSBytes: 64 * 1024 * 1024}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ms.SealProcSnapshots(ctx, time.Now().UTC().Add(-24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	_ = ms.RecordTrafficDelta(ctx, metrics.TrafficDelta{NodeID: 0, TS: oldTS, HTTPRx: 1000, HTTPTx: 5000})
	_ = ms.RecordTrafficDelta(ctx, metrics.TrafficDelta{NodeID: node.Node.ID, TS: oldTS, CtrlRawRx: 2000, CtrlRawTx: 3000, ProbeRx: 10240, ProbeTx: 20480, HostRxDelta: 200000, HostTxDelta: 200000})

	// Create read-only and full read/write API keys.
	roKey, err := c.apikeys.Create(ctx, "admin", apikey.CreateInput{
		Name:   "ro-agent",
		Scopes: []string{apikey.ScopeTelemetryRead, apikey.ScopeAccountingRead, apikey.ScopeStorageRead},
	})
	if err != nil {
		t.Fatal(err)
	}
	rwKey, err := c.apikeys.Create(ctx, "admin", apikey.CreateInput{
		Name: "rw-agent",
		Scopes: []string{
			apikey.ScopeTelemetryRead, apikey.ScopeTelemetryWrite,
			apikey.ScopeAccountingRead, apikey.ScopeAccountingWrite,
			apikey.ScopeStorageRead, apikey.ScopeStorageWrite,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	c.Mount(mux)

	// 1. Read-only key can read 60d minute telemetry, proc history, traffic, storage, ASN, files & migrate inspect.
	resp, code := callMCPRPC(t, mux, roKey.SecretKey, "tools/call", map[string]any{
		"name": "agents_telemetry_history",
		"arguments": map[string]any{
			"name": "hk-1", "range": "90d", "step_sec": 60, "fields": []string{"cpu", "freq", "net"}, "format": "compact",
		},
	})
	if code != 200 || !strings.Contains(mcpToolText(t, resp), "cpu_freq_avg_mhz") || !strings.Contains(mcpToolText(t, resp), "3100") {
		t.Fatalf("expected 45d-old sealed telemetry freq=3100 via MCP, got %s", mcpToolText(t, resp))
	}

	resp, _ = callMCPRPC(t, mux, roKey.SecretKey, "tools/call", map[string]any{
		"name":      "agents_process_history",
		"arguments": map[string]any{"node_id": node.Node.ID, "range": "90d", "proc_name": "nginx"},
	})
	if txt := mcpToolText(t, resp); !strings.Contains(txt, "nginx") || !strings.Contains(txt, "777") {
		t.Fatalf("expected sealed proc history via MCP, got %s", txt)
	}

	for _, name := range []string{"traffic_footprint_summary", "traffic_footprint_series", "traffic_quota_get", "storage_overview", "storage_breakdown", "storage_policy_get", "asn_cache_list", "storage_files_list", "migrate_inspect", "agents_collect_policy_get"} {
		args := map[string]any{}
		if name == "traffic_footprint_summary" || name == "traffic_footprint_series" {
			args["range"] = "90d"
		}
		resp, _ = callMCPRPC(t, mux, roKey.SecretKey, "tools/call", map[string]any{"name": name, "arguments": args})
		_ = mcpToolText(t, resp)
	}

	// 2. Read-only key must be denied write tools (-32003).
	for _, writeTool := range []string{"agents_telemetry_write", "agents_telemetry_delete", "agents_collect_policy_set", "traffic_quota_set", "storage_legacy_clean", "storage_file_delete", "asn_cache_refresh"} {
		resp, _ = callMCPRPC(t, mux, roKey.SecretKey, "tools/call", map[string]any{"name": writeTool, "arguments": map[string]any{}})
		errMap, ok := resp["error"].(map[string]any)
		if !ok || int(errMap["code"].(float64)) != -32003 {
			t.Fatalf("expected -32003 scope denied for ro key on %s, got %+v", writeTool, resp)
		}
	}

	// 3. Read/write key can write telemetry, set collect policy, set quota, set storage policy, delete legacy & protect active DB.
	now := time.Now().UTC().Unix()
	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name": "agents_telemetry_write",
		"arguments": map[string]any{
			"node_id": node.Node.ID,
			"samples": []any{map[string]any{"ts": now, "cpu": 18.5, "cpu_freq_mhz": 2600, "mem": 40, "disk": 30, "proc": 88, "rx_bps": 512, "tx_bps": 256}},
		},
	})
	if !strings.Contains(mcpToolText(t, resp), `"written":1`) {
		t.Fatalf("unexpected write response: %s", mcpToolText(t, resp))
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "agents_collect_policy_set",
		"arguments": map[string]any{"node_id": node.Node.ID, "cpu_freq_enabled": false, "proc_sample_sec": 30, "proc_top_k": 12},
	})
	if !strings.Contains(mcpToolText(t, resp), `"proc_top_k":12`) {
		t.Fatalf("unexpected policy set response: %s", mcpToolText(t, resp))
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "traffic_quota_set",
		"arguments": map[string]any{"node_id": node.Node.ID, "max_daily_mb": 200, "warn_percent": 75, "action": "pause_bulk"},
	})
	if !strings.Contains(mcpToolText(t, resp), `"pause_bulk"`) {
		t.Fatalf("unexpected quota response: %s", mcpToolText(t, resp))
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "storage_legacy_clean",
		"arguments": map[string]any{"dry_run": false},
	})
	if !strings.Contains(mcpToolText(t, resp), `"count":2`) {
		t.Fatalf("expected 2 legacy files cleaned (ip2region.xdb + web-staging/partial.tar.gz), got %s", mcpToolText(t, resp))
	}
	if _, err := os.Stat(filepath.Join(dir, "operator.txt")); err != nil {
		t.Fatalf("unmanaged operator.txt should be preserved: %v", err)
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "storage_file_delete",
		"arguments": map[string]any{"path": "moshiro.db"},
	})
	if res := resp["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("expected active moshiro.db deletion to return isError=true, got %+v", resp)
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "storage_compact",
		"arguments": map[string]any{"full_vacuum": false},
	})
	_ = mcpToolText(t, resp)

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "agents_telemetry_delete",
		"arguments": map[string]any{"node_id": node.Node.ID, "from": oldTS - 60, "to": oldTS + 120, "dry_run": true},
	})
	if !strings.Contains(mcpToolText(t, resp), `"dry_run":true`) {
		t.Fatalf("unexpected telemetry delete dry_run response: %s", mcpToolText(t, resp))
	}

	resp, _ = callMCPRPC(t, mux, rwKey.SecretKey, "tools/call", map[string]any{
		"name":      "migrate_run",
		"arguments": map[string]any{"dry_run": true},
	})
	if !strings.Contains(mcpToolText(t, resp), `"dry_run":true`) {
		t.Fatalf("unexpected migrate_run dry_run response: %s", mcpToolText(t, resp))
	}
}

func TestMCPTaskGranularProtocolAndDiagTaskUpdate(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(filepath.Join(dir, "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx := context.Background()
	nodeA, err := c.agents.CreateNode(ctx, "http://127.0.0.1:8080", agent.CreateNodeInput{Name: "sz-meg"})
	if err != nil {
		t.Fatal(err)
	}
	nodeB, err := c.agents.CreateNode(ctx, "http://127.0.0.1:8080", agent.CreateNodeInput{Name: "hk-yunyoo"})
	if err != nil {
		t.Fatal(err)
	}

	key, err := c.apikeys.Create(ctx, "admin", apikey.CreateInput{
		Name:   "agents-rw",
		Scopes: []string{apikey.ScopeAgentsRead, apikey.ScopeAgentsWrite},
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	c.Mount(mux)

	// 1. Create task via MCP with protocol=all.
	resp, code := callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_task_create",
		"arguments": map[string]any{
			"name":               "sz-meg -> hk-yunyoo",
			"source_agent_id":    nodeA.Node.ID,
			"target_agent_id":    nodeB.Node.ID,
			"protocol":           "all",
			"light_interval_sec": 2,
		},
	})
	if code != 200 {
		t.Fatalf("unexpected status %d", code)
	}
	var created agent.Task
	if err := json.Unmarshal([]byte(mcpToolText(t, resp)), &created); err != nil {
		t.Fatalf("unmarshal created task: %v", err)
	}
	if created.Protocol != agent.ProtocolAll || created.LightIntervalSec != 2 {
		t.Fatalf("unexpected created task: %+v", created)
	}

	// 2. Disable QUIC individually via quic_enabled=false -> tcp_tls.
	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_task_update",
		"arguments": map[string]any{
			"id":           created.ID,
			"quic_enabled": false,
		},
	})
	var updated agent.Task
	if err := json.Unmarshal([]byte(mcpToolText(t, resp)), &updated); err != nil {
		t.Fatalf("unmarshal updated task: %v", err)
	}
	if updated.Protocol != agent.ProtocolTCPTLS || strings.Join(updated.Protocols, ",") != "tcp,tls" {
		t.Fatalf("expected tcp_tls after quic_enabled=false, got %+v", updated)
	}

	// 3. Disable TCP individually via tcp_enabled=false & re-enable QUIC via enable_protocols -> tls_quic.
	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_task_update",
		"arguments": map[string]any{
			"id":               created.ID,
			"tcp_enabled":      false,
			"enable_protocols": []string{"quic"},
		},
	})
	if err := json.Unmarshal([]byte(mcpToolText(t, resp)), &updated); err != nil {
		t.Fatalf("unmarshal updated task 2: %v", err)
	}
	if updated.Protocol != agent.ProtocolTLSQUIC || strings.Join(updated.Protocols, ",") != "tls,quic" {
		t.Fatalf("expected tls_quic, got %+v", updated)
	}

	// 4. Filter agents_tasks_list by node_name.
	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name":      "agents_tasks_list",
		"arguments": map[string]any{"node_name": "hk-yunyoo"},
	})
	if txt := mcpToolText(t, resp); !strings.Contains(txt, "tls_quic") || !strings.Contains(txt, "sz-meg") {
		t.Fatalf("expected filtered task list to contain tls_quic task, got %s", txt)
	}

	// 5. Reject disabling all remaining protocols with isError=true.
	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_task_update",
		"arguments": map[string]any{
			"id":                created.ID,
			"disable_protocols": []string{"tls", "quic"},
		},
	})
	if res := resp["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("expected isError=true when all protocols disabled, got %+v", resp)
	}

	// 6. Create, update, and delete a diag task via MCP.
	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_diag_task_create",
		"arguments": map[string]any{
			"name":         "ping-hk",
			"agent_id":     nodeA.Node.ID,
			"kind":         "ping",
			"target":       "1.1.1.1",
			"interval_sec": 300,
			"protocol":     "icmp",
		},
	})
	var dt agent.DiagTask
	if err := json.Unmarshal([]byte(mcpToolText(t, resp)), &dt); err != nil {
		t.Fatalf("unmarshal diag task: %v", err)
	}

	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name": "agents_diag_task_update",
		"arguments": map[string]any{
			"id":           dt.ID,
			"protocol":     "tcp",
			"port":         443,
			"interval_sec": 120,
		},
	})
	if err := json.Unmarshal([]byte(mcpToolText(t, resp)), &dt); err != nil {
		t.Fatalf("unmarshal updated diag task: %v", err)
	}
	if dt.Params.Protocol != "tcp" || dt.Params.Port != 443 || dt.IntervalSec != 120 {
		t.Fatalf("unexpected updated diag task: %+v", dt)
	}

	resp, _ = callMCPRPC(t, mux, key.SecretKey, "tools/call", map[string]any{
		"name":      "agents_diag_task_delete",
		"arguments": map[string]any{"id": dt.ID},
	})
	if !strings.Contains(mcpToolText(t, resp), `"deleted":true`) {
		t.Fatalf("unexpected diag task delete response: %s", mcpToolText(t, resp))
	}
}
