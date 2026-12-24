package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moshiro/backend/internal/console"
)

func TestManagementLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moshiro.db")
	management, err := console.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })
	handler := routes("", management)

	const admin = `{"username":"owner","password":"owner test password"}`
	const viewer = `{"username":"reader","password":"reader test password"}`
	request := func(method, path, body string, cookies []*http.Cookie, want int, fragment string) []*http.Cookie {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Header().Get("X-Request-ID") == "" {
			t.Fatalf("%s %s omitted the request ID", method, path)
		}
		if res.Code != want || !strings.Contains(res.Body.String(), fragment) {
			t.Fatalf("%s %s returned %d %q, want %d with %q", method, path, res.Code, res.Body.String(), want, fragment)
		}
		return res.Result().Cookies()
	}
	request("POST", "/api/v1/auth/register", admin, nil, 201, `"role":"viewer"`)
	request("POST", "/api/v1/auth/register", viewer, nil, 201, `"id":2`)
	if err := console.BootstrapAdmin(context.Background(), path, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := console.BootstrapAdmin(context.Background(), path, "reader"); err == nil {
		t.Fatal("bootstrap accepted a second administrator")
	}
	request("POST", "/api/v1/auth/login", `{"username":"unknown","password":"invalid test password"}`, nil, 401, `"invalid_credentials"`)
	adminCookies := request("POST", "/api/v1/auth/login", admin, nil, 200, `"role":"admin"`)
	viewerCookies := request("POST", "/api/v1/auth/login", viewer, nil, 200, `"role":"viewer"`)
	request("GET", "/api/v1/admin/overview", "", adminCookies, 200, `"admins":1`)
	request("GET", "/api/v1/admin/audit", "", viewerCookies, 403, `"administrator_required"`)
	request("PATCH", "/api/v1/admin/members/1", `{"role":"viewer"}`, adminCookies, 409, `"last_administrator"`)
	request("PATCH", "/api/v1/admin/members/2", `{"role":"admin"}`, adminCookies, 200, `"role":"admin"`)
	request("PATCH", "/api/v1/admin/members/2", `{"role":"admin"}`, adminCookies, 200, `"role":"admin"`)
	request("GET", "/api/v1/admin/overview", "", viewerCookies, 200, `"events":6`)
	request("GET", "/api/v1/admin/audit", "", adminCookies, 200, `"actor":"owner","target":"reader","detail":"admin"`)
	request("GET", "/api/v1/admin/audit", "", adminCookies, 200, `"request_id":`)
	request("POST", "/api/v1/auth/logout", "", adminCookies, 200, `"ok"`)
	request("GET", "/api/v1/admin/members", "", adminCookies, 401, `"authentication_required"`)
}

func TestRoutesWithWeb(t *testing.T) {
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<title>Moshiro</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	management, err := console.Open(filepath.Join(t.TempDir(), "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })
	handler := routes(webDir, management)
	cases := []struct {
		method, path string
		status       int
		body         string
	}{
		{http.MethodGet, "/", http.StatusOK, "<title>Moshiro</title>"},
		{http.MethodGet, "/admin/", http.StatusNotFound, ""},
		{http.MethodGet, "/api/healthz", http.StatusOK, `{"status":"ok"}`},
		{http.MethodPost, "/api/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/api/v1/display/healthz", http.StatusOK, `{"status":"ok"}`},
		{http.MethodPost, "/api/v1/display/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/api/v1/display/agents", http.StatusNotFound, ""},
		{http.MethodGet, "/api/v1/admin/healthz", http.StatusUnauthorized, `{"status":"authentication_required"}`},
		{http.MethodPatch, "/api/v1/admin/members/member-1", http.StatusUnauthorized, `{"status":"authentication_required"}`},
		{http.MethodGet, "/api/missing", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.body) {
				t.Errorf("got HTTP %d %q, want HTTP %d with %q", response.Code, response.Body.String(), tc.status, tc.body)
			}
		})
	}
}
