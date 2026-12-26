package console

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/traffic"
)

func TestMCPOpsToolsReadWrite(t *testing.T) {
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
	created, err := c.agents.CreateNode(ctx, "http://127.0.0.1:8080", agent.CreateNodeInput{Name: "node-a"})
	if err != nil {
		t.Fatal(err)
	}

	byName := make(map[string]int)
	toolFn := func(name string) func(context.Context, apikey.Key, map[string]any) (any, error) {
		for _, td := range c.mcp.ToolDescriptors() {
			byName[td.Name]++
			if td.Name == name {
				return td.Call
			}
		}
		return nil
	}
	key := apikey.Key{Name: "test-key", Scopes: []string{"*"}}

	// 1. Write & read telemetry with CPU frequency in compact format.
	now := time.Now().UTC().Unix()
	writeTel := toolFn("agents_telemetry_write")
	if writeTel == nil {
		t.Fatal("missing agents_telemetry_write tool")
	}
	if _, err := writeTel(ctx, key, map[string]any{
		"node_id": float64(created.Node.ID),
		"samples": []any{
			map[string]any{"ts": float64(now), "cpu": 25.5, "cpu_freq_mhz": 2900.0, "mem": 50.0, "disk": 40.0, "proc": 95.0, "rx_bps": 1024.0, "tx_bps": 512.0},
		},
	}); err != nil {
		t.Fatalf("agents_telemetry_write failed: %v", err)
	}
	readTel := toolFn("agents_telemetry_history")
	out, err := readTel(ctx, key, map[string]any{
		"node_id": float64(created.Node.ID),
		"range":   "1h",
		"format":  "compact",
		"fields":  []any{"cpu", "freq", "net"},
	})
	if err != nil {
		t.Fatalf("agents_telemetry_history failed: %v", err)
	}
	m, ok := out.(map[string]any)
	if !ok || m["cols"] == nil || m["rows"] == nil {
		t.Fatalf("expected compact cols/rows response, got %+v", out)
	}

	// 2. Collect policy read/write.
	setPol := toolFn("agents_collect_policy_set")
	if _, err := setPol(ctx, key, map[string]any{
		"node_id":          float64(created.Node.ID),
		"cpu_freq_enabled": false,
		"proc_sample_sec":  30.0,
		"proc_top_k":       15.0,
	}); err != nil {
		t.Fatalf("agents_collect_policy_set failed: %v", err)
	}
	n, _ := c.agents.GetNode(ctx, created.Node.ID)
	if n.CPUFreqEnabled || n.ProcSampleSec != 30 || n.ProcTopK != 15 {
		t.Fatalf("unexpected updated node collect policy: freq=%v sec=%d topk=%d", n.CPUFreqEnabled, n.ProcSampleSec, n.ProcTopK)
	}

	// 3. Storage overview / breakdown / migrate inspect.
	for _, toolName := range []string{"storage_overview", "storage_breakdown", "migrate_inspect", "traffic_footprint_summary", "traffic_quota_get"} {
		fn := toolFn(toolName)
		if fn == nil {
			t.Fatalf("missing tool %s", toolName)
		}
		if _, err := fn(ctx, key, map[string]any{}); err != nil {
			t.Fatalf("%s failed: %v", toolName, err)
		}
	}

	// 4. Storage compact & dry-run prune.
	if _, err := toolFn("storage_prune")(ctx, key, map[string]any{"dry_run": true}); err != nil {
		t.Fatalf("storage_prune dry_run failed: %v", err)
	}
	if _, err := toolFn("storage_compact")(ctx, key, map[string]any{"full_vacuum": false}); err != nil {
		t.Fatalf("storage_compact failed: %v", err)
	}

	// 5. Managed / legacy / unmanaged file classification, active-DB protection & legacy cleanup.
	_ = os.WriteFile(filepath.Join(dir, "ip2region.xdb"), []byte("legacy-data"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "random.note"), []byte("custom"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "ip2asn-combined.tsv.gz"), []byte("asn"), 0o600)
	if _, err := toolFn("storage_file_delete")(ctx, key, map[string]any{"path": "moshiro.db"}); err == nil {
		t.Fatal("expected deleting active moshiro.db to be rejected")
	}
	if _, err := toolFn("asn_cache_list")(ctx, key, map[string]any{}); err != nil {
		t.Fatalf("asn_cache_list failed: %v", err)
	}
	listOut, err := toolFn("storage_files_list")(ctx, key, map[string]any{"managed_state": "legacy"})
	if err != nil {
		t.Fatalf("storage_files_list failed: %v", err)
	}
	if lm, ok := listOut.(map[string]any); !ok || lm["count"].(int) != 1 {
		t.Fatalf("expected 1 legacy file, got %+v", listOut)
	}
	cleanOut, err := toolFn("storage_legacy_clean")(ctx, key, map[string]any{"dry_run": false})
	if err != nil {
		t.Fatalf("storage_legacy_clean failed: %v", err)
	}
	if cm, ok := cleanOut.(map[string]any); !ok || cm["count"].(int) != 1 {
		t.Fatalf("expected 1 legacy file cleaned, got %+v", cleanOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "random.note")); err != nil {
		t.Fatalf("unmanaged file should not be removed by legacy clean: %v", err)
	}
}
