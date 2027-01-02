package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(Schema + ResultsSchema + DiagSchema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestNodeLifecycleTelemetryAndDisplayFilter(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))

	created, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{
		Name:      "hk-edge-1",
		Region:    "hk",
		ProbeHost: "203.0.113.10",
		ProbePort: 19400,
		Protocols: []string{"h1", "h2", "h3"},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if created.Node.State != StatePending {
		t.Fatalf("expected pending state, got %s", created.Node.State)
	}
	if !created.Node.AutoUpdate {
		t.Fatal("expected auto_update enabled by default")
	}
	if ok, err := svc.HasToken(ctx, created.Install.Token); err != nil || !ok {
		t.Fatalf("expected valid install token, ok=%v err=%v", ok, err)
	}

	enrolled, err := svc.Enroll(ctx, "https://ops.example.com", EnrollInput{
		Token:   created.Install.Token,
		OS:      "linux",
		Arch:    "amd64",
		Version: "v0.4.0",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if enrolled.Credential == "" || enrolled.BackendURL != "https://ops.example.com" {
		t.Fatalf("unexpected enroll result: %+v", enrolled)
	}
	if _, err := svc.Enroll(ctx, "https://ops.example.com", EnrollInput{Token: created.Install.Token}); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken on reuse, got %v", err)
	}

	tel := &Telemetry{
		CPUCores:       4,
		CPUPercent:     23.5,
		MemTotalBytes:  8 << 30,
		MemUsedBytes:   2 << 30,
		MemPercent:     25.0,
		DiskTotalBytes: 40 << 30,
		DiskUsedBytes:  10 << 30,
		DiskPercent:    25.0,
		ProcessCount:   120,
		HostUptimeSec:  3600,
	}
	if err := svc.RecordHeartbeat(ctx, enrolled.NodeID, WorkIdle, true, "", tel); err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}
	node, err := svc.VerifyCredential(ctx, enrolled.Credential)
	if err != nil {
		t.Fatalf("VerifyCredential: %v", err)
	}
	if node.State != StateOnline || node.Telemetry == nil || node.Telemetry.CPUCores != 4 {
		t.Fatalf("unexpected node state/telemetry: state=%s tel=%+v", node.State, node.Telemetry)
	}

	// Verify server-side display telemetry filtering hides disabled fields.
	if _, err := svc.SaveDisplayConfig(ctx, DisplayTelemetryFields{CPU: true, Memory: false, Disk: false, Process: false, Uptime: false}); err != nil {
		t.Fatalf("SaveDisplayConfig: %v", err)
	}
	pub, err := svc.ListPublicNodes(ctx)
	if err != nil || len(pub.Items) != 1 || pub.Items[0].Telemetry == nil {
		t.Fatalf("unexpected public nodes: %+v err=%v", pub, err)
	}
	if pub.Items[0].Telemetry.CPUPercent == nil || pub.Items[0].Telemetry.MemPercent != nil || pub.Items[0].Telemetry.ProcessCount != nil {
		t.Fatalf("expected only CPU exposed on visitor page, got %+v", pub.Items[0].Telemetry)
	}

	paused := true
	disabled := true
	updated, err := svc.UpdateNode(ctx, node.ID, UpdateNodeInput{Paused: &paused, Disabled: &disabled})
	if err != nil {
		t.Fatalf("UpdateNode: %v", err)
	}
	if updated.State != StateDisabled {
		t.Fatalf("expected disabled state, got %s", updated.State)
	}
	if _, err := svc.VerifyCredential(ctx, enrolled.Credential); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestMutualTasksAndProtocolComparison(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))

	a, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "tokyo-1"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "singapore-1"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.CreateTask(ctx, CreateTaskInput{
		Name:          "invalid",
		SourceAgentID: a.Node.ID,
		TargetAgentID: a.Node.ID,
	}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("expected ErrBadInput for self task, got %v", err)
	}

	task, err := svc.CreateTask(ctx, CreateTaskInput{
		Name:          "Tokyo <-> Singapore",
		SourceAgentID: a.Node.ID,
		TargetAgentID: b.Node.ID,
		Protocol:      ProtocolAll,
		Bidirectional: true,
		IntervalSec:   120,
		DurationSec:   10,
		MaxBytesMB:    32,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Record TCP & QUIC probe reports for the same attempt_id and direction.
	if err := svc.RecordProbeReport(ctx, a.Node.ID, ProbeReport{
		AttemptID:      "att_demo1",
		TaskID:         task.ID,
		SourceAgentID:  a.Node.ID,
		TargetAgentID:  b.Node.ID,
		Protocol:       ProtocolTCP,
		ALPN:           "tcp",
		Direction:      "a_to_b",
		Success:        true,
		ConnectMS:      15,
		TTFBMS:         40,
		RTTMS:          20,
		MinRTTMS:       14,
		RTTP50MS:       18,
		RTTP95MS:       35,
		RTTP99MS:       54,
		RTTMaxMS:       54,
		RTTSamplesMS:   []float64{14, 16, 18, 20, 35, 54},
		ThroughputMbps: 120,
		Retransmits:    2,
	}); err != nil {
		t.Fatalf("RecordProbeReport tcp: %v", err)
	}
	if err := svc.RecordProbeReport(ctx, a.Node.ID, ProbeReport{
		AttemptID:      "att_demo1",
		TaskID:         task.ID,
		SourceAgentID:  a.Node.ID,
		TargetAgentID:  b.Node.ID,
		Protocol:       ProtocolQUIC,
		ALPN:           "moshiro-quic",
		Direction:      "a_to_b",
		Success:        true,
		ConnectMS:      18,
		TTFBMS:         25,
		RTTMS:          15,
		MinRTTMS:       13,
		RTTP50MS:       15,
		RTTP95MS:       19,
		RTTP99MS:       21,
		RTTMaxMS:       21,
		RTTSamplesMS:   []float64{13, 14, 15, 16, 19, 21},
		ThroughputMbps: 145,
		LossRate:       0.001,
	}); err != nil {
		t.Fatalf("RecordProbeReport quic: %v", err)
	}

	cmp, err := svc.CompareProbeResults(ctx, task.ID, 24, "")
	if err != nil {
		t.Fatalf("CompareProbeResults: %v", err)
	}
	if cmp.TotalRuns != 2 || len(cmp.Groups) != 2 {
		t.Fatalf("expected 2 protocol groups, got %+v", cmp)
	}
	byProto := map[string]ProtocolComparison{}
	for _, g := range cmp.Groups {
		byProto[g.Protocol] = g
	}
	if byProto[ProtocolTCP].TailRatio <= 1.0 {
		t.Fatalf("expected TCP tail ratio > 1, got %+v", byProto[ProtocolTCP])
	}
	if byProto[ProtocolQUIC].RTTP99MS >= byProto[ProtocolTCP].RTTP99MS {
		t.Fatalf("expected QUIC lower p99 than TCP, got %+v vs %+v", byProto[ProtocolQUIC], byProto[ProtocolTCP])
	}
}

func TestRenderInstallScriptsDownloadByPlatform(t *testing.T) {
	sh := RenderShellScript("http://127.0.0.1:8090/", "mst_testtoken")
	for _, want := range []string{
		`BACKEND="http://127.0.0.1:8090"`,
		`TOKEN="mst_testtoken"`,
		DefaultDownloadBase,
		DefaultGitHubMirror,
		`[1/4] Preflight`,
		`[2/4] Binary fetch`,
		`[3/4] Node enrollment`,
		`[4/4] Service setup`,
		`detect_local_version`,
		`detect_latest_version`,
		`BAK_PATH`,
		`MOSHIRO_FORCE_DOWNLOAD`,
		`moshiro-agent-${OS}-${ARCH}.tar.gz`,
		`SHA256SUMS`,
		`tar -tzf`,
		`SERVICE_MODE="user"`,
		`INSTALL_DIR=/opt`, `BIN_PATH=/opt/moshiro; fi`, `[ -d "$BIN_PATH" ]`, `INSTALL_DIR="$HOME/.local/bin"`, `/Library/Application Support/Moshiro"`,
		`.config/moshiro`,
		`moshiro-agent.service`,
		`MOSHIRO_SUPERVISED=1`,
		`is-active --quiet moshiro-agent.service`,
		`enable-linger`,
		`firewalld`,
		`enroll -backend "$BACKEND"`,
		`-credential-file`, `/Library/LaunchDaemons`, `/Library/LaunchAgents`, `openrc-run`, `supervise-daemon`, `launchctl bootstrap`,
	} {
		if !strings.Contains(sh, want) {
			t.Fatalf("shell script missing %q", want)
		}
	}

	shOff := RenderShellScriptWithMirror("https://status.example.com/", "mst_t", "off")
	if strings.Contains(shOff, DefaultGitHubMirror) {
		t.Fatalf("expected mirror disabled when set to off")
	}

	ps := RenderPowerShellScript("http://127.0.0.1:8090/", "mst_testtoken")
	for _, want := range []string{
		`$Backend = 'http://127.0.0.1:8090'`,
		`$Token = 'mst_testtoken'`,
		DefaultDownloadBase,
		DefaultGitHubMirror,
		`Download-MoshiroFile`,
		`moshiro-agent-windows-$Arch.zip`,
		`SHA256SUMS`,
		`Get-FileHash`,
		`enroll -backend $Backend`,
		`MOSHIRO_INSTALL_SCOPE`, `Read-Host`, `$env:LOCALAPPDATA`, `Register-ScheduledTask`, `-RunLevel Limited`, `-user-task -backend`, `DataProtectionScope]::CurrentUser`,
		`New-Service`, `$env:ProgramFiles`, `Set-Acl`, `-service -backend`,
	} {
		if !strings.Contains(ps, want) {
			t.Fatalf("powershell script missing %q", want)
		}
	}
}

func TestRecordHelloReconcilesUpdateState(t *testing.T) {
	svc := New(openTestDB(t))
	ctx := context.Background()

	created, err := svc.CreateNode(ctx, "https://admin.example.com", CreateNodeInput{Name: "container-node"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordUpdateStatus(ctx, created.Node.ID, UpdateStatusPayload{
		State:         "failed",
		Progress:      0,
		TargetVersion: "v0.7.4",
		Message:       "read-only fs",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordHello(ctx, created.Node.ID, HelloPayload{
		Version:     "v0.7.4",
		RuntimeMode: "container",
		OS:          "linux",
		Arch:        "amd64",
		ProbeReady:  true,
	}); err != nil {
		t.Fatal(err)
	}
	node, err := svc.GetNode(ctx, created.Node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if node.UpdateState != "up_to_date" || node.UpdateProgress != 100 {
		t.Fatalf("expected reconciled up_to_date/100, got state=%q progress=%d", node.UpdateState, node.UpdateProgress)
	}
}

func TestInstallStatusStateMachineAndTimeout(t *testing.T) {
	db := openTestDB(t)
	svc := New(db)
	ctx := context.Background()

	created, err := svc.CreateNode(ctx, "https://admin.example.com", CreateNodeInput{Name: "edge-install"})
	if err != nil {
		t.Fatal(err)
	}
	tok := created.Install.Token
	if created.Node.InstallStep != InstallStepPending || created.Node.InstallStepLabel != "待执行" {
		t.Fatalf("expected pending initial install step, got %+v", created.Node)
	}

	// Report env_error with reason.
	if err := svc.RecordInstallStatus(ctx, tok, InstallStatusInput{
		Step:     InstallStepEnvError,
		Progress: 0,
		Message:  "环境检查未通过",
		Error:    "缺少必要依赖: curl",
	}); err != nil {
		t.Fatal(err)
	}
	node, _ := svc.GetNode(ctx, created.Node.ID)
	if node.InstallStep != InstallStepEnvError || node.InstallStepLabel != "环境异常" || !strings.Contains(node.InstallError, "curl") {
		t.Fatalf("expected env_error with reason, got %+v", node)
	}

	// Enroll consumes enroll_token_hash, but install_report_hash keeps working for starting/rolled_back/healthy.
	if _, err := svc.Enroll(ctx, "https://admin.example.com", EnrollInput{Token: tok, OS: "linux", Arch: "amd64"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordInstallStatus(ctx, tok, InstallStatusInput{
		Step:     InstallStepRolledBack,
		Progress: 0,
		Message:  "启动自检失败，已回滚旧版本",
		Error:    "systemd service inactive",
	}); err != nil {
		t.Fatalf("expected post-enroll status report to work, got %v", err)
	}
	node, _ = svc.GetNode(ctx, created.Node.ID)
	if node.InstallStep != InstallStepRolledBack || node.InstallStepLabel != "已回滚" || node.InstallError == "" {
		t.Fatalf("expected rolled_back with error, got %+v", node)
	}

	// Active step past deadline surfaces timeout automatically.
	if err := svc.RecordInstallStatus(ctx, tok, InstallStatusInput{
		Step:     InstallStepDownloading,
		Progress: 30,
		Message:  "下载中",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE agent_nodes SET install_deadline_at = ? WHERE id = ?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), created.Node.ID); err != nil {
		t.Fatal(err)
	}
	node, _ = svc.GetNode(ctx, created.Node.ID)
	if node.InstallStep != InstallStepTimeout || node.InstallStepLabel != "安装超时" || node.InstallError == "" {
		t.Fatalf("expected timeout fallback, got %+v", node)
	}

	// Reporting healthy clears token report hash and marks 100%.
	if err := svc.RecordInstallStatus(ctx, tok, InstallStatusInput{
		Step:     InstallStepHealthy,
		Progress: 100,
		Message:  "已就绪",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordInstallStatus(ctx, tok, InstallStatusInput{Step: InstallStepFailed}); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken after healthy cleared report hash, got %v", err)
	}
}

func TestUninstallStateMachineAndRevocation(t *testing.T) {
	db := openTestDB(t)
	svc := New(db)
	ctx := context.Background()

	created, err := svc.CreateNode(ctx, "https://admin.example.com", CreateNodeInput{Name: "edge-bye"})
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := svc.Enroll(ctx, "https://admin.example.com", EnrollInput{Token: created.Install.Token, OS: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}

	// Begin uninstall revokes credential immediately (VerifyCredential -> ErrRevoked).
	uNode, err := svc.BeginUninstall(ctx, created.Node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if uNode.InstallStep != InstallStepUninstalling || uNode.InstallStepLabel != "卸载中" || uNode.InstallDeadlineAt == "" {
		t.Fatalf("unexpected uninstalling node: %+v", uNode)
	}
	if _, err := svc.VerifyCredential(ctx, enrolled.Credential); !errors.Is(err, ErrRevoked) {
		t.Fatalf("expected ErrRevoked for uninstalling credential, got %v", err)
	}

	// Timeout sweeper removes stuck uninstalling node.
	if _, err := db.Exec(`UPDATE agent_nodes SET install_deadline_at = ? WHERE id = ?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), created.Node.ID); err != nil {
		t.Fatal(err)
	}
	if removed := svc.SweepExpiredUninstalls(ctx); removed != 1 {
		t.Fatalf("expected 1 expired uninstall swept, got %d", removed)
	}
	if _, err := svc.GetNode(ctx, created.Node.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected node removed after sweep, got %v", err)
	}
}

func TestConfigSyncAckAndAdminOverview(t *testing.T) {
	svc := New(openTestDB(t))
	ctx := context.Background()

	created, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{
		Name:                   "edge-dual-1",
		Region:                 "jp",
		ProbePort:              19400,
		Protocols:              []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC},
		UpdateCheckIntervalMin: 120,
		UpdateChannel:          UpdateChannelPinned,
		UpdatePinnedVersion:    "v0.6.1",
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if created.Node.ConfigSyncState != ConfigSyncUnclaimed || created.Node.ConfigVersion != 1 {
		t.Fatalf("expected unclaimed config v1, got state=%s v=%d", created.Node.ConfigSyncState, created.Node.ConfigVersion)
	}

	enrolled, err := svc.Enroll(ctx, "https://ops.example.com", EnrollInput{
		Token:   created.Install.Token,
		OS:      "linux",
		Arch:    "amd64",
		Version: "v0.6.0",
		Commit:  "abc1234",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if enrolled.UpdateCheckIntervalMin != 120 || enrolled.UpdateChannel != UpdateChannelPinned || enrolled.UpdatePinnedVersion != "v0.6.1" {
		t.Fatalf("unexpected enrolled update config: %+v", enrolled)
	}

	// Update node bumps config_version -> pending sync until ack arrives.
	v4 := "203.0.113.10"
	v6 := "2001:db8::10"
	interval := 90
	upd, err := svc.UpdateNode(ctx, enrolled.NodeID, UpdateNodeInput{
		UpdateCheckIntervalMin: &interval,
		ProbeHostV4:            &v4,
		ProbeHostV6:            &v6,
	})
	if err != nil {
		t.Fatalf("UpdateNode: %v", err)
	}
	if upd.ConfigVersion != 2 || upd.ConfigSyncState != ConfigSyncPending {
		t.Fatalf("expected pending sync at v2, got state=%s v=%d", upd.ConfigSyncState, upd.ConfigVersion)
	}

	// Record hello + config.ack with public IPv4/IPv6 & QUIC ready.
	if err := svc.RecordHello(ctx, enrolled.NodeID, HelloPayload{
		Version:              "v0.6.0",
		Commit:               "abc1234",
		OS:                   "linux",
		Arch:                 "amd64",
		ProbePort:            19400,
		ProbeReady:           true,
		TCPReady:             true,
		QUICReady:            true,
		QUICALPN:             "h3",
		PublicIPv4:           "203.0.113.10",
		PublicIPv6:           "2001:db8::10",
		ConfigAppliedVersion: 2,
		Telemetry:            &Telemetry{CPUCores: 4, CPUPercent: 12.5, PublicIPv4: "203.0.113.10", PublicIPv6: "2001:db8::10"},
	}); err != nil {
		t.Fatalf("RecordHello: %v", err)
	}
	if err := svc.RecordConfigAck(ctx, enrolled.NodeID, ConfigAckPayload{
		ConfigVersion: 2,
		ProbePort:     19400,
		ProbeReady:    true,
		TCPReady:      true,
		QUICReady:     true,
		QUICALPN:      "h3",
	}); err != nil {
		t.Fatalf("RecordConfigAck: %v", err)
	}

	ov, err := svc.GetAdminOverview(ctx, "v0.6.1")
	if err != nil {
		t.Fatalf("GetAdminOverview: %v", err)
	}
	if ov.Online != 1 || ov.QUICReadyCount != 1 || ov.DualStackCount != 1 || len(ov.Nodes) != 1 {
		t.Fatalf("unexpected admin overview summary: %+v", ov)
	}
	item := ov.Nodes[0]
	if item.PublicIPv4 != "203.0.113.10" || item.PublicIPv6 != "2001:db8::10" || !item.UpdateAvailable {
		t.Fatalf("unexpected admin overview item: %+v", item)
	}
	if item.ConfigSyncState != ConfigSyncSynced || item.QUICStatus != QUICStatusReady {
		t.Fatalf("expected synced & quic ready, got %+v", item)
	}

	// Ensure visitor public node view never leaks public IPv4/IPv6 or version.
	pub, err := svc.ListPublicNodes(ctx)
	if err != nil {
		t.Fatalf("ListPublicNodes: %v", err)
	}
	rawPub, _ := json.Marshal(pub)
	if strings.Contains(string(rawPub), "203.0.113.10") || strings.Contains(string(rawPub), "2001:db8::10") {
		t.Fatalf("public display view leaked node IP addresses: %s", string(rawPub))
	}
}

func TestTaskGranularProtocolToggle(t *testing.T) {
	ctx := context.Background()
	svc := New(openTestDB(t))

	a, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "sz-meg"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.CreateNode(ctx, "https://ops.example.com", CreateNodeInput{Name: "hk-yunyoo"})
	if err != nil {
		t.Fatal(err)
	}

	task, err := svc.CreateTask(ctx, CreateTaskInput{
		Name:          "sz-meg -> hk-yunyoo",
		SourceAgentID: a.Node.ID,
		TargetAgentID: b.Node.ID,
		Protocol:      ProtocolAll,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if task.Protocol != ProtocolAll || len(task.Protocols) != 3 {
		t.Fatalf("expected all (3 protocols), got %s %v", task.Protocol, task.Protocols)
	}

	// Disable QUIC alone -> TCP + TLS (tcp_tls).
	f := false
	tr := true
	upd, err := svc.UpdateTask(ctx, task.ID, UpdateTaskInput{QUICEnabled: &f})
	if err != nil {
		t.Fatalf("disable QUIC: %v", err)
	}
	if upd.Protocol != ProtocolTCPTLS || upd.ProtocolLabel != "TCP + TLS" || strings.Join(upd.Protocols, ",") != "tcp,tls" {
		t.Fatalf("expected tcp_tls, got %s (%s) %v", upd.Protocol, upd.ProtocolLabel, upd.Protocols)
	}

	// Disable TCP while enabling QUIC -> TLS + QUIC (tls_quic).
	upd, err = svc.UpdateTask(ctx, task.ID, UpdateTaskInput{TCPEnabled: &f, QUICEnabled: &tr})
	if err != nil {
		t.Fatalf("toggle tcp off & quic on: %v", err)
	}
	if upd.Protocol != ProtocolTLSQUIC || upd.ProtocolLabel != "TLS + QUIC" || strings.Join(upd.Protocols, ",") != "tls,quic" {
		t.Fatalf("expected tls_quic, got %s (%s) %v", upd.Protocol, upd.ProtocolLabel, upd.Protocols)
	}

	// Disable TLS via disable_protocols -> QUIC only.
	upd, err = svc.UpdateTask(ctx, task.ID, UpdateTaskInput{DisableProtocols: []string{"tls"}})
	if err != nil {
		t.Fatalf("disable tls: %v", err)
	}
	if upd.Protocol != ProtocolQUIC || strings.Join(upd.Protocols, ",") != "quic" {
		t.Fatalf("expected quic, got %s %v", upd.Protocol, upd.Protocols)
	}

	// Disabling the last remaining protocol must fail with ErrBadInput.
	if _, err := svc.UpdateTask(ctx, task.ID, UpdateTaskInput{QUICEnabled: &f}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("expected ErrBadInput when disabling last protocol, got %v", err)
	}

	// Enable TCP via enable_protocols -> tcp_quic.
	upd, err = svc.UpdateTask(ctx, task.ID, UpdateTaskInput{EnableProtocols: []string{"tcp"}})
	if err != nil {
		t.Fatalf("enable tcp: %v", err)
	}
	if upd.Protocol != ProtocolTCPQUIC || strings.Join(upd.Protocols, ",") != "tcp,quic" {
		t.Fatalf("expected tcp_quic, got %s %v", upd.Protocol, upd.Protocols)
	}

	// Set explicit protocols array ["tcp", "tls"] -> tcp_tls.
	upd, err = svc.UpdateTask(ctx, task.ID, UpdateTaskInput{Protocols: []string{"tcp", "tls"}})
	if err != nil {
		t.Fatalf("set protocols array: %v", err)
	}
	if upd.Protocol != ProtocolTCPTLS || strings.Join(upd.Protocols, ",") != "tcp,tls" {
		t.Fatalf("expected tcp_tls, got %s %v", upd.Protocol, upd.Protocols)
	}

	// Verify resolveTaskProtocols respects tcp_tls and tls_quic.
	got := resolveTaskProtocols(ProtocolTCPTLS, []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC}, []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC})
	if strings.Join(got, ",") != "tcp,tls" {
		t.Fatalf("resolveTaskProtocols(tcp_tls) = %v", got)
	}
	got = resolveTaskProtocols(ProtocolTLSQUIC, []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC}, []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC})
	if strings.Join(got, ",") != "tls,quic" {
		t.Fatalf("resolveTaskProtocols(tls_quic) = %v", got)
	}
}

func TestInstallScriptSafety(t *testing.T) {
	for _, script := range []string{RenderShellScript("https://example.com", "mst_test"), RenderPowerShellScript("https://example.com", "mst_test")} {
		for _, old := range []string{"agent.json", "-enroll-token", "@@", " -config "} {
			if strings.Contains(script, old) {
				t.Fatalf("unexpected installer argument %q", old)
			}
		}
	}
	for _, bad := range []string{"https://example.com/$(exit 1)", "https://example.com/\nfoo", "https://example.com/'"} {
		if BuildInstallCommands(bad, "mst_test", "Abc12", "Def34").ShellCmd != "" || strings.Contains(RenderShellScript(bad, "mst_test"), bad) || strings.Contains(RenderPowerShellScript(bad, "mst_test"), bad) {
			t.Fatal("unsafe origin accepted")
		}
	}
}

func TestNodeInstallMirror(t *testing.T) {
	ctx := t.Context()
	svc := New(openTestDB(t))
	h := NewHub(svc, nil)
	h.SetMirrorSource(func() string { return "https://default.example.com/" })
	for name, want := range map[string]string{"": "https://default.example.com/", "off": "off", "https://custom.example.com": "https://custom.example.com/"} {
		n, err := svc.CreateNode(ctx, "https://example.com", CreateNodeInput{Name: "node" + name, GitHubMirror: name})
		if err != nil {
			t.Fatal(err)
		}
		m, ok, err := svc.InstallMirror(ctx, n.Install.Token)
		if err != nil || !ok || h.ResolveMirror(m) != want || m != n.Node.GitHubMirror {
			t.Fatalf("%q: %q %v", name, m, err)
		}
		for _, render := range []func(string, string, string) string{RenderShellScriptWithMirror, RenderPowerShellScriptWithMirror} {
			script := render("https://example.com", n.Install.Token, h.ResolveMirror(m))
			if script == "" || (want != "off" && !strings.Contains(script, want)) || (want == "off" && strings.Contains(script, "default.example.com")) {
				t.Errorf("installer mirror %q", want)
			}
		}
	}
	invalid := "https://example.com/;bad"
	if _, err := svc.CreateNode(ctx, "https://example.com", CreateNodeInput{Name: "invalid", GitHubMirror: invalid}); !errors.Is(err, ErrBadInput) {
		t.Fatal(err)
	}
}
