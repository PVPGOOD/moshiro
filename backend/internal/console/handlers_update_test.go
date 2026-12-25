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

	"moshiro/backend/internal/apikey"
)

func TestMCPUpdateStatusLogsAndCancelStuckContainer(t *testing.T) {
	t.Setenv("MOSHIRO_RUNTIME", "container")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")

	// Seed a stuck legacy status file identical to the production incident.
	stuckStatus := `{"state":"applying","message":"已触发容器更新","updated_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".podman-update-status.json"), []byte(stuckStatus), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".podman-update-trigger"), []byte("2026-12-25T13:16:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := Open(dbPath, false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	key, err := c.apikeys.Create(context.Background(), "admin", apikey.CreateInput{
		Name:   "ops-agent",
		Scopes: []string{apikey.ScopeUpdateRead, apikey.ScopeUpdateWrite},
	})
	if err != nil {
		t.Fatal(err)
	}

	callMCP := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		payload := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      tool,
				"arguments": args,
			},
		}
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+key.SecretKey)
		w := httptest.NewRecorder()
		c.mcp.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("mcp %s HTTP %d: %s", tool, w.Code, w.Body.String())
		}
		var resp struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
			Error any `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode mcp response: %v", err)
		}
		if resp.Error != nil || resp.Result.IsError || len(resp.Result.Content) == 0 {
			t.Fatalf("unexpected mcp %s error: %s", tool, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &out); err != nil {
			t.Fatalf("decode tool text JSON: %v (%s)", err, resp.Result.Content[0].Text)
		}
		return out
	}

	// 1. External MCP agent reads stuck container update state.
	st := callMCP("update_status", map[string]any{})
	if st["state"] != "applying" || st["message"] != "已触发容器更新" {
		t.Fatalf("expected stuck applying status via MCP, got %+v", st)
	}

	// 2. External MCP agent cancels the stuck trigger via update_cancel.
	cancelled := callMCP("update_cancel", map[string]any{})
	if cancelled["state"] != "cancelled" {
		t.Fatalf("expected cancelled state via MCP, got %+v", cancelled)
	}
	if _, err := os.Stat(filepath.Join(dir, ".podman-update-trigger")); !os.IsNotExist(err) {
		t.Fatalf("expected trigger file removed by MCP update_cancel")
	}
	if _, err := os.Stat(filepath.Join(dir, ".podman-update-cancel")); err != nil {
		t.Fatalf("expected cancel marker written by MCP update_cancel: %v", err)
	}

	// 3. External MCP agent reads persisted update logs via update_logs.
	logs := callMCP("update_logs", map[string]any{"limit": 50})
	rawLines, ok := logs["lines"].([]any)
	if !ok || len(rawLines) == 0 {
		t.Fatalf("expected non-empty update_logs via MCP, got %+v", logs)
	}
	var joined []string
	for _, item := range rawLines {
		if s, ok := item.(string); ok {
			joined = append(joined, s)
		}
	}
	if !strings.Contains(strings.Join(joined, "\n"), "已取消容器更新") {
		t.Fatalf("expected cancel entry in update_logs, got %v", joined)
	}
}
