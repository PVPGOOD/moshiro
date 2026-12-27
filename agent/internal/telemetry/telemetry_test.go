package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCollectorCollect(t *testing.T) {
	c := NewCollector()
	time.Sleep(25 * time.Millisecond)
	s := c.Collect()
	if s.CPUCores <= 0 {
		t.Fatalf("expected positive CPU cores, got %d", s.CPUCores)
	}
	if s.MemTotalBytes == 0 {
		t.Fatalf("expected non-zero memory total")
	}
	if s.DiskTotalBytes == 0 {
		t.Fatalf("expected non-zero disk total")
	}
	if s.ProcessCount <= 0 {
		t.Fatalf("expected positive process count, got %d", s.ProcessCount)
	}
	if s.AgentPID <= 0 || s.AgentGoroutines <= 0 || s.AgentRSSBytes == 0 {
		t.Fatalf("unexpected agent process metrics: %+v", s)
	}
	if s.HostBootTime == "" {
		t.Fatalf("expected non-empty host_boot_time")
	}
	if s.NetRxTotalBytes == 0 && s.NetTxTotalBytes == 0 {
		t.Fatalf("expected non-zero network total bytes: %+v", s)
	}
	t.Logf("boot=%s rx_total=%d tx_total=%d rx_bps=%d tx_bps=%d", s.HostBootTime, s.NetRxTotalBytes, s.NetTxTotalBytes, s.NetRxBytesPerSec, s.NetTxBytesPerSec)
}

func TestFetchPublicIPValidation(t *testing.T) {
	srvV4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("203.0.113.42\n"))
	}))
	defer srvV4.Close()

	srvV6 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("2001:db8:cafe::42"))
	}))
	defer srvV6.Close()

	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("127.0.0.1"))
	}))
	defer srvBad.Close()

	ctx := context.Background()
	if got := fetchPublicIP(ctx, srvV4.URL, "tcp", false); got != "203.0.113.42" {
		t.Fatalf("expected 203.0.113.42, got %q", got)
	}
	if got := fetchPublicIP(ctx, srvV4.URL, "tcp", true); got != "" {
		t.Fatalf("expected empty when IPv4 returned for IPv6 lookup, got %q", got)
	}
	if got := fetchPublicIP(ctx, srvV6.URL, "tcp", true); got != "2001:db8:cafe::42" {
		t.Fatalf("expected 2001:db8:cafe::42, got %q", got)
	}
	if got := fetchPublicIP(ctx, srvBad.URL, "tcp", false); got != "" {
		t.Fatalf("expected loopback rejected, got %q", got)
	}
}

func TestMicroProbeAndHostSnapshot(t *testing.T) {
	c := NewCollector()
	h := c.RunMicroProbe()
	if h.MemLatNS <= 0 {
		t.Fatalf("expected positive mem_lat_ns, got %+v", h)
	}
	if h.BenchAt == "" {
		t.Fatalf("expected non-empty bench_at")
	}
	if h.DiskReadLatMS < 0 || h.DiskWriteLatMS < 0 || h.DiskFsyncMS < 0 {
		t.Fatalf("unexpected negative disk latencies: %+v", h)
	}
	snap := c.CollectHostSnapshot(5, false)
	if snap.Telemetry.Health == nil {
		t.Fatalf("expected health attached to host snapshot telemetry")
	}
	if len(snap.Processes.Entries) == 0 {
		t.Fatalf("expected non-empty process list in host snapshot")
	}
	t.Logf("sched_med=%.1fus sched_p99=%.1fus mem_lat=%.1fns disk_r=%.2fms disk_w=%.2fms fsync=%.2fms procs=%d",
		h.CPUSchedJitter, h.CPUSchedP99, h.MemLatNS, h.DiskReadLatMS, h.DiskWriteLatMS, h.DiskFsyncMS, len(snap.Processes.Entries))
}

func TestSanitizeCmdlineAndAnomalyDetector(t *testing.T) {
	got := SanitizeCmdline("app --token=secret123 --password mypass https://admin:pw123@example.com")
	if got == "" || containsAny(got, "secret123", "mypass", "pw123") {
		t.Fatalf("expected secrets redacted, got %q", got)
	}
	d := NewAnomalyDetector()
	now := time.Now()
	if _, _, _, _, ok := d.Evaluate(now, Tick{CPUPercent: 96, CPUUserPct: 90}, 0); ok {
		t.Fatalf("single spike tick should not trigger")
	}
	kind, sev, _, peak, ok := d.Evaluate(now.Add(time.Second), Tick{CPUPercent: 96, CPUUserPct: 90}, 0)
	if !ok || kind != "cpu_high" || sev != "critical" || peak != 96 {
		t.Fatalf("expected cpu_high critical trigger, got ok=%v kind=%s sev=%s peak=%.1f", ok, kind, sev, peak)
	}
	if _, _, _, _, ok := d.Evaluate(now.Add(2*time.Second), Tick{CPUPercent: 99}, 0); ok {
		t.Fatalf("expected cooldown to suppress immediate repeat")
	}

	// Sawtooth oscillation: 0 -> 80 -> 0 -> 80 -> 0 -> 80 should trigger cpu_oscillation.
	osc := NewAnomalyDetector()
	pattern := []float64{0, 80, 0, 80, 0, 80}
	var gotKind string
	for i, c := range pattern {
		if k, _, _, _, ok := osc.Evaluate(now.Add(time.Duration(i)*time.Second), Tick{TS: int64(100 + i), CPUPercent: c}, 0); ok {
			gotKind = k
		}
	}
	if gotKind != "cpu_oscillation" {
		t.Fatalf("expected cpu_oscillation for 0/80 sawtooth, got %q", gotKind)
	}
	if len(osc.RecentTicks(10)) != len(pattern) {
		t.Fatalf("expected %d ring ticks, got %d", len(pattern), len(osc.RecentTicks(10)))
	}

	// Sustained high CPU (>= 80% for 30s) should trigger cpu_sustained_high.
	sus := NewAnomalyDetector()
	var sawSustained bool
	for i := 0; i < 31; i++ {
		if k, _, _, _, ok := sus.Evaluate(now.Add(time.Duration(i)*time.Second), Tick{TS: int64(200 + i), CPUPercent: 82}, 0); ok && k == "cpu_sustained_high" {
			sawSustained = true
		}
	}
	if !sawSustained {
		t.Fatalf("expected cpu_sustained_high after 30s at 82%%")
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
	}
	return false
}
