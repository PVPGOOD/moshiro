package traffic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestMiddlewareAndQueries(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("open traffic db: %v", err)
	}
	defer store.Close()

	trusted := ParseTrustedProxies("127.0.0.1/32,::1/128")
	handler := Middleware(store, trusted, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/admin/members/42" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/admin/members/42?secret=1", nil)
	req1.RemoteAddr = "127.0.0.1:12345"
	req1.Header.Set("CF-Connecting-IP", "203.0.113.10")
	req1.Header.Set("CF-IPCountry", "US")
	req1.Header.Set("User-Agent", "moshiro-test/1.0")
	handler.ServeHTTP(httptest.NewRecorder(), req1)

	req2 := httptest.NewRequest(http.MethodGet, "/overview", nil)
	req2.RemoteAddr = "198.51.100.5:5555"
	req2.Header.Set("CF-Connecting-IP", "1.2.3.4") // untrusted remote must NOT spoof!
	handler.ServeHTTP(httptest.NewRecorder(), req2)

	store.Flush()

	ctx := context.Background()
	sum, err := store.Summary(ctx, "24h", "")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.TotalRequests != 2 || sum.ErrorCount != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	logs, err := store.Logs(ctx, LogFilter{Range: "24h", Limit: 10})
	if err != nil || len(logs.Items) != 2 {
		t.Fatalf("unexpected logs: %+v err=%v", logs, err)
	}
	// Latest is req2 (untrusted remote -> keeps RemoteAddr IP).
	if logs.Items[0].IP != "198.51.100.5" || logs.Items[0].Kind != KindPage {
		t.Fatalf("expected untrusted IP preserved as page, got %+v", logs.Items[0])
	}
	// req1 normalized path without query string, trusted CF IP accepted.
	if logs.Items[1].Path != "/api/v1/admin/members/{id}" || logs.Items[1].IP != "203.0.113.10" || logs.Items[1].Country != "US" {
		t.Fatalf("expected normalized path and CF IP, got %+v", logs.Items[1])
	}
}
