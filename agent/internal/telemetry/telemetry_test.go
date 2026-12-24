package telemetry

import (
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
