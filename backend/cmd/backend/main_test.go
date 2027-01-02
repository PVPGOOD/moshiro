package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/console"
)

func TestManagementLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moshiro.db")
	management, err := console.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })
	handler := routes("", management, nil)

	request := func(method, path, body string, cookies []*http.Cookie, headers map[string]string, want int, fragment string) []*http.Cookie {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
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

	for _, endpoint := range []string{"agents", "agents/example/history", "tasks", "diag-tasks", "stream", "%73tream"} {
		request("GET", "/api/v1/display/"+endpoint, "", nil, nil, 403, `"setup_required"`)
	}
	request("POST", "/api/v1/auth/register", "{}", nil, nil, 403, `"setup_required"`)
	claimCode := management.ClaimCode()
	if claimCode == "" {
		t.Fatal("expected non-empty claim code while initializing")
	}
	request("GET", "/api/v1/auth/status", "", nil, nil, 200, `"state":"initializing"`)
	request("POST", "/api/v1/auth/initialize", `{"claim_code":"WRONG-CODE","username":"owner","email":"owner@example.com","password":"owner12345","admin_origin":"","display_origin":""}`, nil, nil, 403, `"invalid_claim_code"`)
	request("POST", "/api/v1/auth/initialize", `{"claim_code":"`+claimCode+`","username":"owner","email":"owner@example.com","password":"onlyletters","admin_origin":"","display_origin":""}`, nil, nil, 400, `"invalid_credentials_format"`)
	request("POST", "/api/v1/auth/initialize", `{"claim_code":"`+claimCode+`","username":"owner","email":"not-an-email","password":"owner12345","admin_origin":"","display_origin":""}`, nil, nil, 400, `"invalid_email"`)
	request("POST", "/api/v1/auth/initialize", `{"claim_code":"`+claimCode+`","username":"owner","email":"owner@example.com","password":"owner12345","admin_origin":"https://*.example.com","display_origin":""}`, nil, nil, 400, `"invalid_origin"`)

	adminCookies := request("POST", "/api/v1/auth/initialize",
		`{"claim_code":"`+claimCode+`","username":"owner","email":"Owner@Example.com","password":"owner12345","admin_origin":"https://admin.example.com","display_origin":"https://status.example.com"}`,
		nil, nil, 201, `"role":"admin"`)
	request("GET", "/api/v1/display/agents", "", nil, nil, 200, `"summary":`)
	if management.ClaimCode() != "" {
		t.Fatal("claim code was not cleared after initialization")
	}
	request("GET", "/api/v1/auth/status", "", nil, nil, 200, `"state":"healthy"`)
	request("POST", "/api/v1/auth/initialize", `{"claim_code":"`+claimCode+`","username":"other","email":"other@example.com","password":"other12345","admin_origin":"","display_origin":""}`, nil, nil, 409, `"already_initialized"`)

	// OriginGuard: local dev origins allowed when secureCookies=false; configured origins allowed; untrusted blocked.
	request("POST", "/api/v1/auth/register", `{"username":"reader","password":"reader12345"}`, nil,
		map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, 403, `"cross_origin_request"`)
	request("POST", "/api/v1/auth/register", `{"username":"reader","password":"reader12345"}`, nil,
		map[string]string{"Origin": "http://localhost:5174", "Sec-Fetch-Site": "cross-site"}, 201, `"id":2`)
	request("POST", "/api/v1/auth/login", `{"username":"unknown","password":"invalid12345"}`, nil,
		map[string]string{"Origin": "https://admin.example.com", "Sec-Fetch-Site": "cross-site"}, 401, `"invalid_credentials"`)

	const viewer = `{"username":"reader","password":"reader12345"}`
	viewerCookies := request("POST", "/api/v1/auth/login", viewer, nil, nil, 200, `"role":"viewer"`)
	if len(viewerCookies) == 0 || !viewerCookies[0].Expires.IsZero() {
		t.Fatalf("non-remembered login should set a session cookie, got %+v", viewerCookies)
	}
	rememberedCookies := request("POST", "/api/v1/auth/login", `{"username":"owner","password":"owner12345","remember":true}`, nil, nil, 200, `"role":"admin"`)
	if len(rememberedCookies) == 0 || rememberedCookies[0].Expires.IsZero() {
		t.Fatalf("remembered login should set a persistent cookie, got %+v", rememberedCookies)
	}

	request("GET", "/api/v1/auth/status", "", nil, nil, 200, `"role":""`)
	request("GET", "/api/v1/auth/status", "", viewerCookies, nil, 200, `"role":"viewer"`)
	request("GET", "/api/v1/auth/status", "", adminCookies, nil, 200, `"role":"admin"`)

	// Verify public and unauthorized/viewer responses never leak sensitive internal data.
	for _, pub := range []string{"/api/healthz", "/api/v1/display/healthz", "/api/v1/auth/status"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, pub, nil))
		body := res.Body.String()
		for _, secret := range []string{"owner", "example.com", "members", "admins", "admin_origin", "display_origin"} {
			if strings.Contains(body, secret) {
				t.Fatalf("public endpoint %s leaked %q: %s", pub, secret, body)
			}
		}
	}
	for _, priv := range []string{"/api/v1/admin/overview", "/api/v1/admin/members", "/api/v1/admin/audit"} {
		request("GET", priv, "", nil, nil, 401, `"authentication_required"`)
		request("GET", priv, "", viewerCookies, nil, 403, `"administrator_required"`)
	}

	request("GET", "/api/v1/admin/overview", "", adminCookies, nil, 200, `"state":"healthy"`)
	request("GET", "/api/v1/admin/audit", "", viewerCookies, nil, 403, `"administrator_required"`)
	request("PATCH", "/api/v1/admin/members/1", `{"role":"viewer"}`, adminCookies, nil, 409, `"last_administrator"`)
	request("PATCH", "/api/v1/admin/members/2", `{"role":"admin"}`, adminCookies, nil, 200, `"role":"admin"`)
	request("PATCH", "/api/v1/admin/members/2", `{"role":"admin"}`, adminCookies, nil, 200, `"role":"admin"`)
	request("GET", "/api/v1/admin/overview", "", viewerCookies, nil, 200, `"events":13`)
	request("GET", "/api/v1/admin/audit", "", adminCookies, nil, 200, `"action":"sensitive_request_blocked"`)
	request("GET", "/api/v1/admin/audit", "", adminCookies, nil, 200, `"actor":"owner","target":"reader","detail":"admin"`)
	request("GET", "/api/v1/admin/audit", "", adminCookies, nil, 200, `"request_id":`)
	request("POST", "/api/v1/admin/members", `{"username":"extra","email":"extra@example.com","password":"extra12345","role":"viewer"}`, adminCookies, nil, 201, `"username":"extra"`)
	extraCookies := request("POST", "/api/v1/auth/login", `{"username":"extra","password":"extra12345"}`, nil, nil, 200, `"role":"viewer"`)
	request("POST", "/api/v1/admin/members", `{"username":"baduser","email":"","password":"baduser12345","role":"admin"}`, extraCookies, nil, 403, `"administrator_required"`)
	request("DELETE", "/api/v1/admin/members/1", "", extraCookies, nil, 403, `"administrator_required"`)
	request("DELETE", "/api/v1/admin/members/1", "", adminCookies, nil, 409, `"cannot_delete_self"`)
	request("DELETE", "/api/v1/admin/members/3", "", adminCookies, nil, 200, `"deleted"`)
	request("GET", "/api/v1/auth/me", "", extraCookies, nil, 401, `"authentication_required"`)
	request("POST", "/api/v1/auth/logout", "", adminCookies, nil, 200, `"ok"`)
	request("GET", "/api/v1/admin/members", "", adminCookies, nil, 401, `"authentication_required"`)
}

func TestChangePassword(t *testing.T) {
	management, err := console.Open(filepath.Join(t.TempDir(), "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })
	handler := routes("", management, nil)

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
		if res.Code != want || !strings.Contains(res.Body.String(), fragment) {
			t.Fatalf("%s %s returned %d %q, want %d with %q", method, path, res.Code, res.Body.String(), want, fragment)
		}
		return res.Result().Cookies()
	}

	claim := management.ClaimCode()
	cookies := request("POST", "/api/v1/auth/initialize",
		`{"claim_code":"`+claim+`","username":"owner","email":"owner@example.com","password":"owner12345","admin_origin":"","display_origin":""}`,
		nil, 201, `"role":"admin"`)
	request("PATCH", "/api/v1/auth/profile", `{"username":"owner_new","email":"new@example.com"}`, nil, 401, `"authentication_required"`)
	request("PATCH", "/api/v1/auth/profile", `{"username":"bad!","email":"new@example.com"}`, cookies, 400, `"invalid_credentials_format"`)
	request("PATCH", "/api/v1/auth/profile", `{"username":"owner_new","email":"not-email"}`, cookies, 400, `"invalid_email"`)
	request("PATCH", "/api/v1/auth/profile", `{"username":"owner_new","email":"new@example.com"}`, cookies, 200, `"username":"owner_new"`)
	request("PATCH", "/api/v1/auth/password", `{"current_password":"owner12345","new_password":"owner67890"}`, nil, 401, `"authentication_required"`)
	request("PATCH", "/api/v1/auth/password", `{"current_password":"wrongpassword1","new_password":"owner67890"}`, cookies, 401, `"invalid_current_password"`)
	request("PATCH", "/api/v1/auth/password", `{"current_password":"owner12345","new_password":"short"}`, cookies, 400, `"invalid_credentials_format"`)
	request("PATCH", "/api/v1/auth/password", `{"current_password":"owner12345","new_password":"owner67890"}`, cookies, 200, `"ok"`)
	request("POST", "/api/v1/auth/login", `{"username":"owner_new","password":"owner12345"}`, nil, 401, `"invalid_credentials"`)
	request("POST", "/api/v1/auth/login", `{"username":"owner_new","password":"owner67890"}`, nil, 200, `"role":"admin"`)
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
	handler := routes(webDir, management, nil)
	cases := []struct {
		method, path string
		status       int
		body         string
	}{
		{http.MethodGet, "/", http.StatusOK, "<title>Moshiro</title>"},
		{http.MethodGet, "/admin/", http.StatusNotFound, ""},
		{http.MethodGet, "/api/healthz", http.StatusOK, `"status":"ok"`},
		{http.MethodPost, "/api/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/api/v1/display/healthz", http.StatusOK, `"status":"ok"`},
		{http.MethodPost, "/api/v1/display/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/api/v1/display/agents", http.StatusForbidden, `"setup_required"`},
		{http.MethodGet, "/api/v1/admin/healthz", http.StatusUnauthorized, `"status":"authentication_required"`},
		{http.MethodPatch, "/api/v1/admin/members/member-1", http.StatusUnauthorized, `"status":"authentication_required"`},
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

func TestDualPortIsolation(t *testing.T) {
	displayDir := t.TempDir()
	adminDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(displayDir, "index.html"), []byte("<title>Display</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adminDir, "index.html"), []byte("<title>Admin</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(adminDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adminDir, "assets", "app.js"), []byte("console.log(1)"), 0o600); err != nil {
		t.Fatal(err)
	}

	management, err := console.Open(filepath.Join(t.TempDir(), "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })

	guest := guestRoutes(func() string { return displayDir }, management, nil)
	admin := adminRoutes(func() string { return adminDir }, management, nil)

	guestCases := []struct {
		method, path string
		status       int
		body         string
	}{
		{http.MethodGet, "/", http.StatusOK, "<title>Display</title>"},
		{http.MethodGet, "/admin/", http.StatusNotFound, ""},
		{http.MethodGet, "/api/healthz", http.StatusOK, `"status":"ok"`},
		{http.MethodGet, "/api/v1/display/agents", http.StatusForbidden, `"setup_required"`},
		{http.MethodGet, "/api/v1/auth/status", http.StatusOK, `"state":"initializing"`},
		{http.MethodGet, "/api/v1/admin/healthz", http.StatusNotFound, `"not_found"`},
		{http.MethodGet, "/api/v1/agent/install/mst_test", http.StatusNotFound, `"not_found"`},
		{http.MethodPost, "/api/v1/mcp", http.StatusNotFound, `"not_found"`},
	}
	for _, tc := range guestCases {
		res := httptest.NewRecorder()
		guest.ServeHTTP(res, httptest.NewRequest(tc.method, tc.path, nil))
		if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.body) {
			t.Errorf("guest %s %s: got HTTP %d %q, want %d with %q", tc.method, tc.path, res.Code, res.Body.String(), tc.status, tc.body)
		}
	}

	adminCases := []struct {
		method, path string
		status       int
		body         string
	}{
		{http.MethodGet, "/", http.StatusOK, "<title>Admin</title>"},
		{http.MethodGet, "/settings", http.StatusOK, "<title>Admin</title>"},
		{http.MethodGet, "/assets/app.js", http.StatusOK, "console.log(1)"},
		{http.MethodGet, "/assets/missing.js", http.StatusNotFound, ""},
		{http.MethodGet, "/api/healthz", http.StatusOK, `"status":"ok"`},
		{http.MethodGet, "/api/v1/auth/status", http.StatusOK, `"state":"initializing"`},
		{http.MethodGet, "/api/v1/admin/healthz", http.StatusUnauthorized, `"authentication_required"`},
		{http.MethodGet, "/api/v1/agent/install/mst_test", http.StatusNotFound, "invalid or expired token"},
		{http.MethodPost, "/api/v1/mcp", http.StatusUnauthorized, ""},
		{http.MethodGet, "/api/v1/display/agents", http.StatusNotFound, `"not_found"`},
	}
	for _, tc := range adminCases {
		res := httptest.NewRecorder()
		admin.ServeHTTP(res, httptest.NewRequest(tc.method, tc.path, nil))
		if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.body) {
			t.Errorf("admin %s %s: got HTTP %d %q, want %d with %q", tc.method, tc.path, res.Code, res.Body.String(), tc.status, tc.body)
		}
	}
}

func TestDualPortAgentOriginUsesAdminDomain(t *testing.T) {
	management, err := console.Open(filepath.Join(t.TempDir(), "moshiro.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { management.Close() })

	admin := adminRoutes(func() string { return "" }, management, nil)
	claimCode := management.ClaimCode()
	initReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/initialize", strings.NewReader(
		`{"claim_code":"`+claimCode+`","username":"owner","email":"owner@example.com","password":"owner12345","admin_origin":"https://admin.example.com","display_origin":"https://status.example.com"}`,
	))
	initReq.Header.Set("Content-Type", "application/json")
	initRes := httptest.NewRecorder()
	admin.ServeHTTP(initRes, initReq)
	if initRes.Code != http.StatusCreated {
		t.Fatalf("initialize failed: %d %s", initRes.Code, initRes.Body.String())
	}
	cookies := initRes.Result().Cookies()

	createAgent := func(name string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://admin.example.com/api/v1/admin/agents", strings.NewReader(`{"name":"`+name+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://admin.example.com")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res := httptest.NewRecorder()
		admin.ServeHTTP(res, req)
		if res.Code != http.StatusCreated {
			t.Fatalf("create agent %s failed: %d %s", name, res.Code, res.Body.String())
		}
		return res.Body.String()
	}

	body := createAgent("edge-admin-origin")
	var created agent.CreatedNode
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	guest := guestRoutes(func() string { return "" }, management, nil)
	for _, tc := range []struct{ command, marker string }{{created.Install.ShellCmd, "#!/bin/sh"}, {created.Install.PowerShell, "$GlobalInstall"}} {
		var target string
		for _, word := range strings.Fields(tc.command) {
			if strings.HasPrefix(word, "https://admin.example.com/") {
				target = word
			}
		}
		if len(target) != len("https://admin.example.com/")+5 || strings.Contains(tc.command, created.Install.Token) {
			t.Fatal("expected five-character path on admin origin")
		}
		for _, root := range []http.Handler{admin, guest} {
			redirect := httptest.NewRecorder()
			root.ServeHTTP(redirect, httptest.NewRequest(http.MethodGet, target, nil))
			if redirect.Code != 302 || redirect.Header().Get("Location") != "/api/v1/agent/install/"+target[len(target)-5:] {
				t.Fatal("invalid short link redirect")
			}
			response := httptest.NewRecorder()
			admin.ServeHTTP(response, httptest.NewRequest(http.MethodGet, redirect.Header().Get("Location"), nil))
			if response.Code != 200 || !strings.Contains(response.Body.String(), tc.marker) || !strings.Contains(response.Body.String(), created.Install.Token) || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("wrong script, status %d", response.Code)
			}
		}
	}
	for i, want := range []int{404, 429} {
		response := httptest.NewRecorder()
		admin.ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/agent/install/00000", nil))
		if response.Code != want {
			t.Fatalf("attempt %d: %d", i, response.Code)
		}
	}
	t.Setenv("MOSHIRO_AGENT_ORIGIN", "https://agent.example.com/")
	bodyEnv := createAgent("edge-env-origin")
	if !strings.Contains(bodyEnv, "https://agent.example.com/") {
		t.Fatalf("expected install URL to use MOSHIRO_AGENT_ORIGIN override, got %s", bodyEnv)
	}
}

func TestGuestSetup(t *testing.T) {
	c, err := console.Open(filepath.Join(t.TempDir(), "main.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	h := guestRoutes(func() string { return "" }, c, nil)
	post := func(ip, claim string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/initialize", strings.NewReader(`{"claim_code":"`+claim+`","username":"owner","email":"owner@example.com","password":"owner12345"}`))
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != want || len(res.Result().Cookies()) != 0 || strings.Contains(res.Body.String(), "owner") {
			t.Fatalf("unexpected guest response %d, want %d", res.Code, want)
		}
	}
	check := func(want int) {
		t.Helper()
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/setup", nil))
		if res.Code != want {
			t.Fatalf("setup %d, want %d", res.Code, want)
		}
	}
	check(302)
	code := c.ClaimCode()
	for range 5 {
		post("192.0.2.1", "wrong", 403)
	}
	post("192.0.2.1", code, 429)
	post("192.0.2.2", code, 201)
	check(404)
	post("192.0.2.2", code, 404)
	if c.ClaimCode() != "" {
		t.Fatal("claim still active")
	}
}
