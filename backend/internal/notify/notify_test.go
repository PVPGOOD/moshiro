package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSendShiroBotAndGeneric(t *testing.T) {
	var gotAuth, gotToken, gotSig string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotToken = r.Header.Get("X-Webhook-Token")
		gotSig = r.Header.Get("X-Moshiro-Signature")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	msg := Message{
		Event:  "sensitive_request_blocked",
		Label:  "敏感请求拦截",
		Title:  "敏感请求拦截",
		Target: "POST /api/v1/auth/login",
		Detail: "登录 (401)",
		IP:     "203.0.113.10",
	}

	// ShiroBot format
	status, err := Send(context.Background(), srv.Client(), Config{
		Enabled:  true,
		Provider: ProviderShiroBot,
		URL:      srv.URL,
		Secret:   "tok-123",
	}, msg)
	if err != nil || status != 200 {
		t.Fatalf("shirobot send failed: status=%d err=%v", status, err)
	}
	if gotAuth != "Bearer tok-123" || gotToken != "tok-123" {
		t.Fatalf("unexpected shirobot headers: auth=%q token=%q", gotAuth, gotToken)
	}
	if _, ok := gotBody["text"].(string); !ok {
		t.Fatalf("expected text field in shirobot payload, got %+v", gotBody)
	}

	// Generic HMAC format
	gotBody = nil
	status, err = Send(context.Background(), srv.Client(), Config{
		Enabled:  true,
		Provider: ProviderGeneric,
		URL:      srv.URL,
		Secret:   "sec-456",
	}, msg)
	if err != nil || status != 200 {
		t.Fatalf("generic send failed: status=%d err=%v", status, err)
	}
	if gotSig == "" {
		t.Fatalf("expected X-Moshiro-Signature header for generic webhook")
	}
	if gotBody["event"] != "sensitive_request_blocked" {
		t.Fatalf("unexpected generic payload: %+v", gotBody)
	}
}

func TestAllowDispatchCooldown(t *testing.T) {
	s := &Service{
		throttle: make(map[string]*throttleEntry),
		cooldown: 15 * time.Second,
	}
	msg := Message{Event: "login_failed", IP: "203.0.113.10", Target: "admin"}
	base := time.Now()
	if ok, sup, total := s.allowDispatch(msg, base); !ok || sup != 0 || total != 1 {
		t.Fatalf("expected first event allowed (0 sup, 1 total), got ok=%v sup=%d total=%d", ok, sup, total)
	}
	if ok, _, _ := s.allowDispatch(msg, base.Add(5*time.Second)); ok {
		t.Fatalf("expected duplicate within 15s cooldown to be suppressed")
	}
	if ok, _, _ := s.allowDispatch(msg, base.Add(10*time.Second)); ok {
		t.Fatalf("expected second duplicate within 15s cooldown to be suppressed")
	}
	if ok, sup, total := s.allowDispatch(msg, base.Add(16*time.Second)); !ok || sup != 2 || total != 4 {
		t.Fatalf("expected event after 15s allowed (2 sup, 4 total in 5m), got ok=%v sup=%d total=%d", ok, sup, total)
	}
}
