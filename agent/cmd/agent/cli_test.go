package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigReadOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/config" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		w.Write([]byte(`{"probe_port":19400,"credential":"private"}`))
	}))
	defer srv.Close()
	var out, errs bytes.Buffer
	if runCLISubcommand("config", []string{"-listen", srv.URL}, &out, &errs) != 0 || !strings.Contains(out.String(), "19400") || strings.Contains(out.String(), "private") {
		t.Fatalf("out=%s err=%s", out.String(), errs.String())
	}
	if runCLISubcommand("config", []string{"set"}, &out, &errs) == 0 {
		t.Fatal("config should be read-only")
	}
}
