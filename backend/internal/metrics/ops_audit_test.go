package metrics

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestOpsAuditStorageAndTimeline(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute).Unix()

	if _, err := st.RecordOpsEvent(ctx, OpsEvent{
		NodeID: 1, TS: now, ActorKey: "mcp-1", Action: "pkg_upgrade", Target: "openssh-server",
		OK: true, ExitCode: 0, DurationMS: 3200, Summary: "upgraded openssh-server",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAuthMinutes(ctx, 1, []AuthMinute{
		{TS: now, SSHFailed: 12, SSHAccepted: 1, SudoCount: 2, TopIPs: map[string]int{"203.0.113.9": 12}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordDriftEvents(ctx, 1, []DriftEvent{
		{TS: now + 5, Kind: "port", Subject: "tcp:8080", Action: "added", NewVal: "all"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordKernelEvents(ctx, 1, []KernelEvent{
		{TS: now + 10, Kind: "oom_kill", Severity: "critical", Message: "killed python3"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordPkgInventory(ctx, PkgInventory{
		NodeID: 1, TS: now, PkgManager: "apt", DistroID: "debian", DistroVersion: "12",
		Versions: map[string]string{"openssh": "1:9.2p1-2+deb12u5"},
	}); err != nil {
		t.Fatal(err)
	}

	tl, err := st.QueryAuditTimeline(ctx, 1, now-60, now+60, 20)
	if err != nil || len(tl) != 4 {
		t.Fatalf("expected 4 timeline items, got %d err=%v", len(tl), err)
	}
	invs, err := st.QueryPkgInventory(ctx, 1, now-60, now+60, 5)
	if err != nil || len(invs) != 1 || invs[0].Versions["openssh"] == "" {
		t.Fatalf("unexpected pkg inventory: %+v err=%v", invs, err)
	}
}
