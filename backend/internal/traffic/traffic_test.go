package traffic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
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

func TestClientIPTrustedContainerAndHeaders(t *testing.T) {
	trusted := ParseTrustedProxies("127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7")

	cases := []struct {
		name        string
		remoteAddr  string
		headers     map[string]string
		wantIP      string
		wantCountry string
	}{
		{
			name:        "docker bridge with CF-Connecting-IP",
			remoteAddr:  "172.17.0.1:43210",
			headers:     map[string]string{"CF-Connecting-IP": "203.0.113.9", "CF-IPCountry": "JP"},
			wantIP:      "203.0.113.9",
			wantCountry: "JP",
		},
		{
			name:        "ipv6 ula proxy with X-Real-IP",
			remoteAddr:  "[fd00::1]:8080",
			headers:     map[string]string{"X-Real-IP": "2001:db8::5"},
			wantIP:      "2001:db8::5",
			wantCountry: "",
		},
		{
			name:        "ipv4 mapped loopback with True-Client-IP",
			remoteAddr:  "[::ffff:127.0.0.1]:9999",
			headers:     map[string]string{"True-Client-IP": "198.51.100.7"},
			wantIP:      "198.51.100.7",
			wantCountry: "",
		},
		{
			name:        "invalid CF header falls back to valid XFF",
			remoteAddr:  "10.89.0.1:1234",
			headers:     map[string]string{"CF-Connecting-IP": "not-an-ip", "X-Forwarded-For": "bad, 203.0.113.20, 10.0.0.1"},
			wantIP:      "203.0.113.20",
			wantCountry: "",
		},
		{
			name:        "public remote cannot spoof headers",
			remoteAddr:  "198.51.100.8:5555",
			headers:     map[string]string{"CF-Connecting-IP": "1.2.3.4", "X-Real-IP": "5.6.7.8"},
			wantIP:      "198.51.100.8",
			wantCountry: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			gotIP, gotCountry := ClientIP(req, trusted)
			if gotIP != tc.wantIP || gotCountry != tc.wantCountry {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotIP, gotCountry, tc.wantIP, tc.wantCountry)
			}
		})
	}
}

func TestLogsPaginationDaysAndDelete(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("open traffic db: %v", err)
	}
	defer store.Close()

	day1 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		store.Record(Event{Ts: day1.Add(time.Duration(i) * time.Minute).Unix(), Method: "GET", Path: "/a", Kind: KindPage, Status: 200, IP: "203.0.113.1"})
	}
	for i := 0; i < 2; i++ {
		store.Record(Event{Ts: day2.Add(time.Duration(i) * time.Minute).Unix(), Method: "GET", Path: "/b", Kind: KindAPI, Status: 500, IP: "203.0.113.2"})
	}
	store.Flush()

	ctx := context.Background()
	days, err := store.Days(ctx, "")
	if err != nil || len(days.Items) != 2 {
		t.Fatalf("unexpected days: %+v err=%v", days, err)
	}
	if days.Items[0].Day != "2026-12-21" || days.Items[0].Total != 2 || days.Items[0].Errors != 2 {
		t.Fatalf("unexpected day2: %+v", days.Items[0])
	}
	if days.Items[1].Day != "2026-12-20" || days.Items[1].Total != 3 {
		t.Fatalf("unexpected day1: %+v", days.Items[1])
	}

	page1, err := store.Logs(ctx, LogFilter{Day: "2026-12-20", Page: 1, PerPage: 2})
	if err != nil || len(page1.Items) != 2 || page1.Total != 3 || !page1.HasNext || page1.HasPrev {
		t.Fatalf("unexpected page1: %+v err=%v", page1, err)
	}
	page2, err := store.Logs(ctx, LogFilter{Day: "2026-12-20", Page: 2, PerPage: 2})
	if err != nil || len(page2.Items) != 1 || page2.Total != 3 || page2.HasNext || !page2.HasPrev {
		t.Fatalf("unexpected page2: %+v err=%v", page2, err)
	}

	deleted, err := store.DeleteDay(ctx, "2026-12-20")
	if err != nil || deleted != 3 {
		t.Fatalf("expected 3 deleted, got %d err=%v", deleted, err)
	}
	daysAfter, err := store.Days(ctx, "")
	if err != nil || len(daysAfter.Items) != 1 || daysAfter.Items[0].Day != "2026-12-21" {
		t.Fatalf("unexpected days after delete: %+v err=%v", daysAfter, err)
	}
	if _, err := store.DeleteDay(ctx, "bad-date"); err == nil {
		t.Fatal("expected error for invalid date")
	}
}

func TestUnifiedFilteringAndScopedDelete(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("open traffic db: %v", err)
	}
	defer store.Close()

	store.SetSensitiveRules([]SensitiveRule{
		{Method: "POST", Path: "/api/v1/auth/login", Label: "登录认证", Tone: "warning"},
	})

	day1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
	store.Record(Event{Ts: day1.Unix(), Method: "POST", Path: "/api/v1/auth/login", Kind: KindAPI, Status: 401, LatencyMs: 40, IP: "203.0.113.10", Country: "US", UA: "curl/8.0", RequestID: "req-1"})
	store.Record(Event{Ts: day1.Add(time.Minute).Unix(), Method: "GET", Path: "/api/v1/display/overview", Kind: KindAPI, Status: 200, LatencyMs: 12, IP: "203.0.113.10", Country: "US", UA: "Mozilla/5.0", RequestID: "req-2"})
	store.Record(Event{Ts: day1.Add(2 * time.Minute).Unix(), Method: "GET", Path: "/api/v1/display/overview", Kind: KindAPI, Status: 502, LatencyMs: 90, IP: "198.51.100.7", Country: "JP", UA: "Mozilla/5.0", RequestID: "req-3"})
	store.Record(Event{Ts: day2.Unix(), Method: "POST", Path: "/api/v1/auth/login", Kind: KindAPI, Status: 200, LatencyMs: 20, IP: "198.51.100.7", Country: "JP", UA: "Safari/17", RequestID: "req-4"})
	store.Flush()

	ctx := context.Background()

	// Summary filtered by day and IP.
	sum, err := store.SummaryFiltered(ctx, Filter{Day: "2026-12-22", IP: "203.0.113.10", IPExact: true})
	if err != nil {
		t.Fatalf("summary filtered: %v", err)
	}
	if sum.TotalRequests != 2 || sum.ErrorCount != 1 || sum.SensitiveCount != 1 || sum.Day != "2026-12-22" {
		t.Fatalf("unexpected filtered summary: %+v", sum)
	}

	// Paths filtered with sort & search.
	paths, err := store.PathsFiltered(ctx, Filter{Day: "2026-12-22", Sort: "max_ms", Order: "desc"})
	if err != nil || len(paths.Items) != 2 {
		t.Fatalf("unexpected paths: %+v err=%v", paths, err)
	}
	if paths.Items[0].Path != "/api/v1/display/overview" || paths.Items[0].P95Ms != 90 {
		t.Fatalf("expected overview first by max_ms, got %+v", paths.Items[0])
	}

	// Clients filtered with search.
	clients, err := store.ClientsFiltered(ctx, Filter{Day: "2026-12-22", Query: "JP"})
	if err != nil || clients.IPTotal != 1 || len(clients.IPs) != 1 || clients.IPs[0].IP != "198.51.100.7" {
		t.Fatalf("unexpected clients: %+v err=%v", clients, err)
	}

	// Logs filtered by method, exact status, UA, and request_id.
	logs, err := store.LogsFiltered(ctx, Filter{Day: "2026-12-22", Method: "post", Status: "401", UA: "curl", RequestID: "req-1"})
	if err != nil || logs.Total != 1 || len(logs.Items) != 1 || logs.Items[0].RequestID != "req-1" {
		t.Fatalf("unexpected logs filter result: %+v err=%v", logs, err)
	}

	// Days filtered by sensitive only.
	days, err := store.DaysFiltered(ctx, Filter{SensitiveOnly: true})
	if err != nil || len(days.Items) != 2 {
		t.Fatalf("expected 2 sensitive days, got %+v err=%v", days, err)
	}

	// Empty delete scope must be rejected.
	if _, err := store.DeleteByFilter(ctx, DeleteFilter{}); err == nil {
		t.Fatal("expected error for empty delete scope")
	}

	// Dry run delete by exact IP (no day/range => all history).
	dry, err := store.DeleteByFilter(ctx, DeleteFilter{
		Filter: Filter{IP: "203.0.113.10", IPExact: true},
		DryRun: true,
	})
	if err != nil || dry.EventsDeleted != 2 || dry.RollupDeleted != 2 || !dry.RollupApplicable {
		t.Fatalf("unexpected dry run: %+v err=%v", dry, err)
	}

	// Execute delete by exact IP including rollups.
	delRes, err := store.DeleteByFilter(ctx, DeleteFilter{
		Filter: Filter{IP: "203.0.113.10", IPExact: true},
	})
	if err != nil || delRes.EventsDeleted != 2 || delRes.RollupDeleted != 2 {
		t.Fatalf("unexpected delete result: %+v err=%v", delRes, err)
	}

	// Rollup series for deleted IP must now be empty.
	pts, err := store.QueryRollupSeries(ctx, RollupFilter{
		FromTS:  day1.Add(-time.Hour).Unix(),
		ToTS:    day2.Add(time.Hour).Unix(),
		StepSec: 60,
		IP:      "203.0.113.10",
	})
	if err != nil || len(pts) != 0 {
		t.Fatalf("expected 0 rollup points for deleted IP, got %+v err=%v", pts, err)
	}

	// DeleteDayDetailed removes both traffic_events and traffic_rollup_minutely.
	evDel, rDel, err := store.DeleteDayDetailed(ctx, "2026-12-23")
	if err != nil || evDel != 1 || rDel != 1 {
		t.Fatalf("expected (1,1) deleted for day2, got (%d,%d) err=%v", evDel, rDel, err)
	}

	// Delete remaining record by ID batch.
	remLogs, err := store.LogsFiltered(ctx, Filter{Day: "2026-12-22"})
	if err != nil || len(remLogs.Items) != 1 {
		t.Fatalf("expected 1 remaining log, got %+v err=%v", remLogs, err)
	}
	idDel, err := store.DeleteByFilter(ctx, DeleteFilter{IDs: []int64{remLogs.Items[0].ID}})
	if err != nil || idDel.EventsDeleted != 1 || idDel.RollupApplicable {
		t.Fatalf("unexpected id delete result: %+v err=%v", idDel, err)
	}
}
