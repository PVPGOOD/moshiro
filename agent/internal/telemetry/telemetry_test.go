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
