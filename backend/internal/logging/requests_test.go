package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogRequests(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/example?value=excluded", nil)
	handler := LogRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetActor(r.Context(), "owner")
		ReportError(r.Context(), errors.New("example failure"))
		w.WriteHeader(http.StatusInternalServerError)
	}))
	handler.ServeHTTP(response, request)

	var fields map[string]any
	if err := json.Unmarshal(output.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	id := response.Header().Get("X-Request-ID")
	if id == "" || fields["request_id"] != id || fields["path"] != "/api/example" || fields["method"] != "GET" ||
		fields["status"] != float64(http.StatusInternalServerError) || fields["level"] != "ERROR" ||
		fields["elapsed_ms"] == nil || fields["started_at"] == nil || strings.Contains(output.String(), "excluded") {
		t.Fatalf("unexpected request log: %s", output.String())
	}
}

func TestRedactInstallPath(t *testing.T) {
	for path, want := range map[string]string{
		"/Ab3dE":                               "/{redacted}",
		"/api/v1/agent/install/Ab3dE":          "/api/v1/agent/install/{redacted}",
		"/api/v1/agent/install/example/status": "/api/v1/agent/install/{redacted}",
		"/login":                               "/login", "/setup": "/setup", "/tasks": "/tasks",
	} {
		if got := RedactInstallPath(path); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}
