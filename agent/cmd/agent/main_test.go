package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckBackend(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"healthy", http.StatusOK, `{"status":"ok"}`, false},
		{"unavailable", http.StatusServiceUnavailable, "", true},
		{"unexpected response", http.StatusOK, `{"status":"starting"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/healthz" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			if err := checkBackend(server.Client(), server.URL); (err != nil) != tc.wantErr {
				t.Errorf("checkBackend() = %v, want error = %v", err, tc.wantErr)
			}
		})
	}
}
