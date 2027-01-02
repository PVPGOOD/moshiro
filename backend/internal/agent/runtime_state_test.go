package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestUpdateReconciliation(t *testing.T) {
	for _, tc := range []struct{ version, target, channel, state, want string }{
		{"v0.7.20", "v0.7.19", "stable", "failed", "up_to_date"},
		{"0.7.19", "v0.7.19", "stable", "failed", "up_to_date"},
		{"v0.7.9", "v0.7.19", "stable", "failed", "failed"},
		{"v0.7.20", "v0.7.19", "pinned", "failed", "failed"},
		{"v0.7.20-rc1", "v0.7.19", "stable", "failed", "failed"},
		{"dev", "v0.7.19", "stable", "failed", "failed"},
		{"v0.7.20", "", "stable", "failed", "failed"},
		{"v0.7.19", "v0.7.20", "stable", "succeeded", "failed"},
		{"v0.7.19", "v0.7.20", "stable", "downloading", "idle"},
		{"v0.7.20", "v0.7.20", "stable", "applying", "up_to_date"},
	} {
		next, changed := reconcileUpdate(tc.version, "native", tc.channel, tc.state, tc.target)
		got := tc.state
		if changed {
			got = next.State
		}
		if got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}

func TestReinstallClearsOldInstance(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))
	const origin = "https://example.com"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	created, err := svc.CreateNode(ctx, origin, CreateNodeInput{Name: "reinstall"})
	must(err)
	id := created.Node.ID
	node := func() Node { t.Helper(); n, err := svc.GetNode(ctx, id); must(err); return n }
	enroll := func(token, version string) {
		t.Helper()
		_, err := svc.Enroll(ctx, origin, EnrollInput{Token: token, Version: version})
		must(err)
	}
	enroll(created.Install.Token, "v0.7.18")
	hello := HelloPayload{Version: "v0.7.18", ProbeReady: true, ConfigAppliedVersion: 1, Telemetry: &Telemetry{CPUCores: 4}}
	must(svc.RecordHello(ctx, id, hello))
	must(svc.RecordUpdateStatus(ctx, id, UpdateStatusPayload{State: "checking", TargetVersion: "v0.7.19"}))
	must(svc.RecordUpdateStatus(ctx, id, UpdateStatusPayload{State: "failed", Message: `Get "https://example.com/file/SHA256SUMS?private=1": timeout`}))
	must(svc.RecordHello(ctx, id, hello))
	if n := node(); n.UpdateState != "failed" || n.UpdateTargetVersion != "v0.7.19" || strings.Contains(n.UpdateMessage, "private") || !strings.Contains(n.UpdateMessage, "timeout") {
		t.Fatal("lost current error or leaked query")
	}
	hello.Version = "v0.7.20"
	must(svc.RecordHello(ctx, id, hello))
	if n := node(); n.UpdateState != "up_to_date" || n.UpdateProgress != 100 || n.UpdateTargetVersion != hello.Version {
		t.Fatal("stale failure after upgrade")
	}
	ov, err := svc.GetAdminOverview(ctx, "v0.7.19")
	must(err)
	if ov.Nodes[0].UpdateAvailable {
		t.Fatal("older release offered as upgrade")
	}
	rotated, err := svc.RotateToken(ctx, origin, id)
	must(err)
	must(svc.RecordHello(ctx, id, hello))
	if node().InstallStep != InstallStepPending {
		t.Fatal("old hello completed new install")
	}
	must(svc.RecordInstallStatus(ctx, rotated.Install.Token, InstallStatusInput{Step: InstallStepDownloading}))
	if !errors.Is(svc.RecordInstallStatus(ctx, rotated.Install.Token, InstallStatusInput{Step: InstallStepHealthy}), ErrInvalidToken) {
		t.Fatal("premature success")
	}
	must(svc.RecordUpdateStatus(ctx, id, UpdateStatusPayload{State: "failed", Message: "timeout"}))
	must(svc.RecordConfigAck(ctx, id, ConfigAckPayload{ConfigVersion: 1, Error: "old error"}))
	enroll(rotated.Install.Token, "v0.7.20")
	if n := node(); n.State != StateOffline || n.InstallStep != InstallStepEnrolling || n.ConfigAppliedVersion != 0 || n.ConfigSyncError != "" || n.UpdateState != "idle" || n.UpdateMessage != "" || n.Telemetry != nil || n.ProbeReady {
		t.Fatal("old instance retained")
	}
	hello.Telemetry = nil
	must(svc.RecordHello(ctx, id, hello))
	if n := node(); n.State != StateOnline || n.InstallStep != InstallStepHealthy || n.UpdateState == "failed" {
		t.Fatal("reinstall not healthy")
	}
}

func TestOfflineAndStaleConfig(t *testing.T) {
	now := time.Now().UTC()
	stale := Node{WorkState: WorkUpdating, UpdateState: "downloading", UpdateProgress: 45, LastHeartbeatAt: now.Add(-time.Hour).Format(time.RFC3339)}
	computeNodeState(&stale, true, now)
	if stale.State != StateOffline || stale.WorkState == WorkUpdating || stale.UpdateState != "idle" || stale.UpdateProgress != 0 {
		t.Fatal("stale update still active")
	}
	ctx := context.Background()
	svc := New(openTestDB(t))
	const origin = "https://example.com"
	created, err := svc.CreateNode(ctx, origin, CreateNodeInput{Name: "config"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Node.ID
	if _, err = svc.Enroll(ctx, origin, EnrollInput{Token: created.Install.Token}); err != nil {
		t.Fatal(err)
	}
	paused := true
	if _, err = svc.UpdateNode(ctx, id, UpdateNodeInput{Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	ack := func(v int, reason string) {
		t.Helper()
		if err := svc.RecordConfigAck(ctx, id, ConfigAckPayload{ConfigVersion: v, ProbeReady: reason == "", Error: reason}); err != nil {
			t.Fatal(err)
		}
	}
	ack(2, "busy")
	if err := svc.RecordHeartbeatPayload(ctx, id, HeartbeatPayload{ConfigAppliedVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.GetNode(ctx, id); err != nil || n.ConfigAppliedVersion == 2 || n.ConfigSyncState != ConfigSyncError {
		t.Fatal("failed config counted as applied")
	}
	ack(2, "")
	ack(1, "late")
	ack(3, "future")
	if n, err := svc.GetNode(ctx, id); err != nil || n.ConfigAppliedVersion != 2 || n.ConfigSyncState != ConfigSyncSynced || !n.ProbeReady {
		t.Fatal("stale ack overrode current state")
	}
}

func TestConfigVersionTracksNodeSettings(t *testing.T) {
	ctx := t.Context()
	svc := New(openTestDB(t))
	hub := NewHub(svc, nil)
	const origin = "https://example.com"
	created, err := svc.CreateNode(ctx, origin, CreateNodeInput{Name: "config", Protocols: []string{ProtocolTCP}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Node.ID
	if _, err := svc.Enroll(ctx, origin, EnrollInput{Token: created.Install.Token}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordConfigAck(ctx, id, ConfigAckPayload{ConfigVersion: 1, Error: "busy"}); err != nil {
		t.Fatal(err)
	}
	save := func(in UpdateNodeInput, version int, reason string) Node {
		t.Helper()
		n, err := svc.UpdateNodeAndSync(ctx, id, in, hub)
		if err != nil {
			t.Fatal(err)
		}
		if n.ConfigVersion != version || n.ConfigSyncError != reason {
			t.Fatalf("version=%d error=%q, want %d %q", n.ConfigVersion, n.ConfigSyncError, version, reason)
		}
		return n
	}
	name, region, addr := " config ", "new", "203.0.113.1"
	save(UpdateNodeInput{Name: &name, Protocols: []string{"raw-tcp", "tcp"}}, 1, "busy")
	n := save(UpdateNodeInput{Region: &region, DisplayFields: &DisplayTelemetryFields{CPU: true}}, 1, "busy")
	if n.Region != region || n.DisplayFields == nil || !n.DisplayFields.CPU {
		t.Fatal("display settings lost")
	}
	save(UpdateNodeInput{ResetDisplayFields: true, ProbeHostV4: &addr}, 1, "busy")
	paused, base := true, "https://example.com/"
	save(UpdateNodeInput{Paused: &paused, UpdateDownloadBase: &base}, 2, "")
	if err := svc.RecordConfigAck(ctx, id, ConfigAckPayload{ConfigVersion: 2}); err != nil {
		t.Fatal(err)
	}
	n = save(UpdateNodeInput{Paused: &paused, UpdateDownloadBase: &base}, 2, "")
	if n.ConfigSyncState != ConfigSyncSynced {
		t.Fatal("repeated save invalidated ack")
	}
	paused = false
	save(UpdateNodeInput{Paused: &paused}, 3, "")
}

func TestAddressOnlySyncTargetsSenders(t *testing.T) {
	tasks := []Task{{Enabled: true, SourceAgentID: 1, TargetAgentID: 2}, {Enabled: true, SourceAgentID: 2, TargetAgentID: 3, Bidirectional: true}}
	got := configTargets(tasks, map[int64]bool{2: false}, true)
	if len(got) != 2 || !got[1] || !got[3] {
		t.Fatalf("targets=%v", got)
	}
}
