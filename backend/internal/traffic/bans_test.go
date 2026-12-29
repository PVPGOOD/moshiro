package traffic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutoBan404MiddlewareAndManagement(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("open traffic db: %v", err)
	}
	defer store.Close()

	// Default policy must be enabled and whitelist loopback.
	def := store.GetBanPolicy()
	if !def.Enabled || def.Max404 != 20 {
		t.Fatalf("unexpected default policy: %+v", def)
	}

	ctx := context.Background()
	if _, err := store.SetBanPolicy(ctx, BanPolicy{
		Enabled:       true,
		Max404:        3,
		WindowSec:     60,
		BanMinutes:    10,
		IncludeStatic: false,
		Whitelist:     []string{"127.0.0.1/32", "::1/128", "10.0.0.0/8"},
	}); err != nil {
		t.Fatalf("set policy: %v", err)
	}

	var autoBanCalls atomic.Int32
	store.SetBanObserver(func(ev IPBan) {
		autoBanCalls.Add(1)
	})

	trusted := ParseTrustedProxies("127.0.0.1/32")
	handler := Middleware(store, trusted, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))

	// 1. Static asset 404s must not trigger ban when IncludeStatic is false.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/missing.js", nil)
		req.RemoteAddr = "203.0.113.50:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for asset, got %d", rec.Code)
		}
	}

	// 2. Whitelisted IP (10.0.0.5) must never be auto-banned.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/wp-login.php", nil)
		req.RemoteAddr = "10.0.0.5:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected whitelisted IP not banned, got %d", rec.Code)
		}
	}

	// 3. Scanner IP triggers auto-ban on 3rd 404, 4th request returns 403.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/.env", nil)
		req.RemoteAddr = "203.0.113.50:5555"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("attempt %d expected 404, got %d", i+1, rec.Code)
		}
	}
	blockedReq := httptest.NewRequest(http.MethodGet, "/ok", nil)
	blockedReq.RemoteAddr = "203.0.113.50:5556"
	blockedRec := httptest.NewRecorder()
	handler.ServeHTTP(blockedRec, blockedReq)
	if blockedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for banned IP, got %d", blockedRec.Code)
	}

	time.Sleep(25 * time.Millisecond)
	if autoBanCalls.Load() != 1 {
		t.Fatalf("expected 1 auto-ban observer call, got %d", autoBanCalls.Load())
	}

	list, err := store.ListIPBans(ctx, "", true)
	if err != nil || len(list.Items) != 1 || list.Items[0].IP != "203.0.113.50" || list.Items[0].BlockedCount != 1 {
		t.Fatalf("unexpected ban list: %+v err=%v", list, err)
	}

	// 4. Manual ban on whitelisted IP must be rejected.
	if _, err := store.AddIPBan(ctx, AddBanInput{IP: "10.0.0.5", Reason: "test"}); err == nil {
		t.Fatal("expected error when manually banning whitelisted IP")
	}

	// 5. Unban restores immediate access.
	removed, err := store.RemoveIPBan(ctx, "203.0.113.50")
	if err != nil || !removed {
		t.Fatalf("expected unban success, got removed=%v err=%v", removed, err)
	}
	okReq := httptest.NewRequest(http.MethodGet, "/ok", nil)
	okReq.RemoteAddr = "203.0.113.50:5557"
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 after unban, got %d", okRec.Code)
	}
}

func TestAutoBanAuthBruteForceAndScriptScan(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("open traffic db: %v", err)
	}
	defer store.Close()

	store.SetSensitiveRules([]SensitiveRule{
		{Method: "POST", Path: "/api/v1/auth/login", Label: "登录", Tone: "warning"},
	})
	ctx := context.Background()
	if _, err := store.SetBanPolicy(ctx, BanPolicy{
		Enabled:        true,
		Max404:         20,
		WindowSec:      60,
		BanMinutes:     30,
		IncludeStatic:  false,
		AuthBanEnabled: true,
		MaxAuthFail:    3,
		AuthWindowSec:  300,
		ScanBanEnabled: true,
		ScanMaxHits:    2,
		ScanPatterns:   DefaultScanPatterns(),
		Whitelist:      []string{"127.0.0.1/32", "::1/128"},
	}); err != nil {
		t.Fatalf("set policy: %v", err)
	}

	trusted := ParseTrustedProxies("127.0.0.1/32")
	handler := Middleware(store, trusted, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			if r.Header.Get("X-Good") == "1" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	// 1. Successful login resets prior auth failures.
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "198.51.100.10:1111"
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	goodReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	goodReq.RemoteAddr = "198.51.100.10:1112"
	goodReq.Header.Set("X-Good", "1")
	goodRec := httptest.NewRecorder()
	handler.ServeHTTP(goodRec, goodReq)
	if goodRec.Code != http.StatusOK {
		t.Fatalf("expected 200 after valid login, got %d", goodRec.Code)
	}

	// 2. Repeated login failures trigger auto_auth ban.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "198.51.100.10:1113"
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	authBlocked := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	authBlocked.RemoteAddr = "198.51.100.10:1114"
	authBlocked.Header.Set("X-Good", "1")
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authBlocked)
	if authRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after login brute-force ban, got %d", authRec.Code)
	}

	// 3. Script scan signatures trigger auto_scan ban after scan_max_hits (2).
	for _, p := range []string{"/.env", "/wp-login.php"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.RemoteAddr = "203.0.113.77:2222"
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	scanBlocked := httptest.NewRequest(http.MethodGet, "/api/v1/auth/login", nil)
	scanBlocked.RemoteAddr = "203.0.113.77:2223"
	scanRec := httptest.NewRecorder()
	handler.ServeHTTP(scanRec, scanBlocked)
	if scanRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after script scan ban, got %d", scanRec.Code)
	}

	list, err := store.ListIPBans(ctx, "", true)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("expected 2 bans, got %+v err=%v", list, err)
	}
	sources := map[string]bool{}
	for _, it := range list.Items {
		sources[it.Source] = true
	}
	if !sources[BanSourceAutoAuth] || !sources[BanSourceAutoScan] {
		t.Fatalf("expected auto_auth and auto_scan sources, got %+v", list.Items)
	}
}
