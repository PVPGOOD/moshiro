package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
	"moshiro/backend/internal/apikey"
)

func TestMCPScopeEnforcement(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(apikey.Schema); err != nil {
		t.Fatal(err)
	}
	keys := apikey.New(db)
	created, err := keys.Create(context.Background(), "admin", apikey.CreateInput{
		Name:   "readonly-bot",
		Scopes: []string{apikey.ScopeOverviewRead},
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := NewServer(keys, nil)
	srv.Register(
		Tool{
			Name:        "system_status",
			Description: "read status",
			Scope:       apikey.ScopeOverviewRead,
			InputSchema: map[string]any{"type": "object"},
			Call: func(context.Context, apikey.Key, map[string]any) (any, error) {
				return map[string]string{"state": "healthy"}, nil
			},
		},
		Tool{
			Name:        "update_apply",
			Description: "apply update",
			Scope:       apikey.ScopeUpdateWrite,
			InputSchema: map[string]any{"type": "object"},
			Call: func(context.Context, apikey.Key, map[string]any) (any, error) {
				return map[string]string{"ok": "true"}, nil
			},
		},
	)

	// Missing key -> 401
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}

	// tools/list returns only scoped tool
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	req.Header.Set("Authorization", "Bearer "+created.SecretKey)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var listResp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Result.Tools) != 1 || listResp.Result.Tools[0]["name"] != "system_status" {
		t.Fatalf("unexpected tools/list: %s", w.Body.String())
	}

	// tools/call for forbidden scope -> error -32003
	req = httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"update_apply"}}`)))
	req.Header.Set("Authorization", "Bearer "+created.SecretKey)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if !bytes.Contains(w.Body.Bytes(), []byte("-32003")) {
		t.Fatalf("expected scope error -32003, got %s", w.Body.String())
	}
}

func TestEncodeToolOutputJSONLDefault(t *testing.T) {
	items := []map[string]any{
		{"id": 1, "name": "a"},
		{"id": 2, "name": "b"},
	}
	got := encodeToolOutput(items, "")
	want := "{\"id\":1,\"name\":\"a\"}\n{\"id\":2,\"name\":\"b\"}"
	if got != want {
		t.Fatalf("default slice JSONL mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	single := encodeToolOutput(map[string]any{"ok": true, "n": 2}, "")
	if single != "{\"n\":2,\"ok\":true}" {
		t.Fatalf("default object should be compact single-line JSON, got %q", single)
	}

	pretty := encodeToolOutput(map[string]any{"ok": true}, "json")
	if !bytes.Contains([]byte(pretty), []byte("\n  \"ok\": true\n")) {
		t.Fatalf("expected pretty JSON when format=json, got %q", pretty)
	}
}
