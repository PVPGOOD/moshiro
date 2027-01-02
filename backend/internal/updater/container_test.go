package updater

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moshiro/internal/update"
)

func newMockReleaseServer(t *testing.T, tag string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: tag,
			HTMLURL: "https://example.com/releases/" + tag,
			Body:    "Release " + tag,
		})
	})
	return httptest.NewServer(mux)
}

func TestContainerApplyProgressReconcileAndLogs(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	srv := newMockReleaseServer(t, "v0.8.0")
	defer srv.Close()

	now := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	svc := New(Config{
		CurrentVersion: "v0.7.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL + "/releases/latest",
		Client:         srv.Client(),
		UpdateTimeout:  10 * time.Minute,
		Now:            func() time.Time { return now },
	})
	defer svc.Close()

	// Check should NOT auto-trigger container restart.
	snap, err := svc.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateAvailable || snap.TargetVersion != "v0.8.0" || snap.TriggerMode != "container" {
		t.Fatalf("unexpected check snapshot: %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(dir, containerTriggerFile)); !os.IsNotExist(err) {
		t.Fatalf("expected no trigger file on check, err=%v", err)
	}

	// Explicit StartApply triggers immediately.
	snap, err = svc.StartApply()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateApplying || snap.DeadlineAt == "" {
		t.Fatalf("unexpected apply snapshot: %+v", snap)
	}
	rawTrig, err := os.ReadFile(filepath.Join(dir, containerTriggerFile))
	if err != nil {
		t.Fatalf("expected trigger file: %v", err)
	}
	var trig containerUpdateTrigger
	if err := json.Unmarshal(rawTrig, &trig); err != nil || trig.Action != "apply" || trig.TargetVersion != "v0.8.0" {
		t.Fatalf("unexpected trigger payload: %s (%v)", string(rawTrig), err)
	}

	// Simulate host script streaming PTY pull progress and writing host log.
	hostStatus := containerUpdateStatus{
		State:           "applying",
		Phase:           "pulling",
		Message:         "正在拉取镜像 ghcr.io/pvpgood/moshiro-backend:latest",
		Progress:        55,
		DownloadedBytes: 14_000_000,
		TotalBytes:      25_000_000,
		FromVersion:     "v0.7.0",
		TargetVersion:   "v0.8.0",
		TriggeredAt:     now.Format(time.RFC3339),
		DeadlineAt:      now.Add(10 * time.Minute).Format(time.RFC3339),
		UpdatedAt:       now.Add(15 * time.Second).Format(time.RFC3339),
		HasBackup:       true,
	}
	if err := writeJSONAtomic(filepath.Join(dir, containerStatusFile), hostStatus); err != nil {
		t.Fatal(err)
	}
	hostLog := "[" + now.Add(15*time.Second).Format(time.RFC3339) + "] [host] [INFO] pulling image 55%\n"
	if err := os.WriteFile(filepath.Join(dir, podmanUpdateLogFile), []byte(hostLog), 0o644); err != nil {
		t.Fatal(err)
	}

	now = now.Add(16 * time.Second)
	snap = svc.Status()
	if snap.State != update.StateApplying || snap.Progress != 55 || snap.DownloadedBytes != 14_000_000 || !snap.HasBackup || !snap.HasLogs {
		t.Fatalf("expected streamed progress snapshot, got %+v", snap)
	}

	// Simulate backend restarting on v0.8.0 even if host failed to write succeeded status.
	newSvc := New(Config{
		CurrentVersion: "v0.8.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		UpdateTimeout:  10 * time.Minute,
		Now:            func() time.Time { return now.Add(30 * time.Second) },
	})
	defer newSvc.Close()

	reconciled := newSvc.Status()
	if reconciled.State != update.StateSucceeded || reconciled.Progress != 100 {
		t.Fatalf("expected auto-reconciled succeeded state after restart, got %+v", reconciled)
	}
	if _, err := os.Stat(filepath.Join(dir, containerTriggerFile)); !os.IsNotExist(err) {
		t.Fatalf("expected trigger file to be removed after reconcile")
	}

	logs := newSvc.Logs(50)
	if len(logs.Lines) < 2 {
		t.Fatalf("expected merged backend + host logs, got %+v", logs)
	}
	joined := strings.Join(logs.Lines, "\n")
	if !strings.Contains(joined, "[host]") || !strings.Contains(joined, "[backend]") {
		t.Fatalf("expected both host and backend log sources, got:\n%s", joined)
	}
}

func TestContainerTimeoutCancelsTriggerAndFails(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	srv := newMockReleaseServer(t, "v0.8.0")
	defer srv.Close()

	now := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	svc := New(Config{
		CurrentVersion: "v0.7.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL + "/releases/latest",
		Client:         srv.Client(),
		UpdateTimeout:  10 * time.Minute,
		Now:            func() time.Time { return now },
	})
	defer svc.Close()

	if _, err := svc.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartApply(); err != nil {
		t.Fatal(err)
	}

	// After 25s with no host takeover, hint message should update but stay applying.
	now = now.Add(25 * time.Second)
	snap := svc.Status()
	if snap.State != update.StateApplying || !strings.Contains(snap.Message, "等待宿主机接管") {
		t.Fatalf("expected host takeover hint, got %+v", snap)
	}

	// After 10 minutes, trigger MUST be cancelled and state MUST become failed.
	now = now.Add(10 * time.Minute)
	snap = svc.Status()
	if snap.State != update.StateFailed || !strings.Contains(snap.Message, "10 分钟") {
		t.Fatalf("expected 10-minute timeout failure, got %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(dir, containerTriggerFile)); !os.IsNotExist(err) {
		t.Fatalf("expected trigger file to be deleted on 10m timeout")
	}
	if _, err := os.Stat(filepath.Join(dir, containerCancelFile)); err != nil {
		t.Fatalf("expected cancel file to be written on 10m timeout: %v", err)
	}
}

func TestContainerCancelAndRollback(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	srv := newMockReleaseServer(t, "v0.8.0")
	defer srv.Close()

	now := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	svc := New(Config{
		CurrentVersion: "v0.7.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL + "/releases/latest",
		Client:         srv.Client(),
		UpdateTimeout:  10 * time.Minute,
		Now:            func() time.Time { return now },
	})
	defer svc.Close()

	if _, err := svc.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartApply(); err != nil {
		t.Fatal(err)
	}

	snap, err := svc.Cancel()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateCancelled {
		t.Fatalf("expected cancelled state, got %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(dir, containerTriggerFile)); !os.IsNotExist(err) {
		t.Fatalf("expected trigger file removed on cancel")
	}

	// Without rollback manifest, Rollback returns ErrNoBackup.
	if _, err := svc.Rollback(); err != ErrNoBackup {
		t.Fatalf("expected ErrNoBackup, got %v", err)
	}

	// With rollback manifest, Rollback triggers host rollback.
	if err := writeJSONAtomic(filepath.Join(dir, containerRollbackFile), containerRollbackManifest{
		HasBackup:       true,
		PreviousVersion: "v0.6.4",
		UpdatedAt:       now.Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	snap, err = svc.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateRollingBack {
		t.Fatalf("expected rolling_back state, got %+v", snap)
	}
	rawTrig, err := os.ReadFile(filepath.Join(dir, containerTriggerFile))
	if err != nil {
		t.Fatal(err)
	}
	var trig containerUpdateTrigger
	if err := json.Unmarshal(rawTrig, &trig); err != nil || trig.Action != "rollback" || trig.TargetVersion != "v0.6.4" {
		t.Fatalf("unexpected rollback trigger: %s (%v)", string(rawTrig), err)
	}
}

func TestContainerPullPolicyPersistenceAndTrigger(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	srv := newMockReleaseServer(t, "v0.8.0")
	defer srv.Close()

	svc := New(Config{
		CurrentVersion: "v0.7.2",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL + "/releases/latest",
		Client:         srv.Client(),
	})
	defer svc.Close()

	// Default policy is mirror (docker.qwq.lu first, direct fallback).
	snap := svc.Status()
	if snap.ContainerPullPolicy != update.ContainerPullMirror || snap.ContainerMirror != update.DefaultContainerMirror {
		t.Fatalf("unexpected default container policy: %+v", snap)
	}

	// Switch to auto policy (direct first, mirror fallback) + custom GitHub mirror.
	snap, err := svc.SetContainerPolicy(update.ContainerPullAuto, "https://docker.qwq.lu/", "https://gh.qwq.lu/", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { setRuntimeGitHubMirror("", false) })
	if snap.ContainerPullPolicy != update.ContainerPullAuto || snap.ContainerMirror != "docker.qwq.lu" || snap.GithubMirror != "https://gh.qwq.lu/" {
		t.Fatalf("unexpected updated container policy: %+v", snap)
	}

	// Verify trigger carries pull_policy and image_mirror.
	if _, err := svc.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartApply(); err != nil {
		t.Fatal(err)
	}
	rawTrig, err := os.ReadFile(filepath.Join(dir, containerTriggerFile))
	if err != nil {
		t.Fatal(err)
	}
	var trig containerUpdateTrigger
	if err := json.Unmarshal(rawTrig, &trig); err != nil || trig.PullPolicy != update.ContainerPullAuto || trig.ImageMirror != "docker.qwq.lu" {
		t.Fatalf("expected auto policy in trigger, got %s (%v)", string(rawTrig), err)
	}
}

func TestReleaseNotesPersistAcrossRestartAndCancelDoesNotFail(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.7.5","html_url":"https://example.com/r/v0.7.5","body":"> 本版本测试说明。\n\n### 修复\n\n- **修复更新说明为空**。\n","assets":[]}`))
	}))
	defer srv.Close()

	svc1 := New(Config{
		CurrentVersion: "v0.7.4",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL,
		Client:         srv.Client(),
	})
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	snap, err := svc1.Check(canceledCtx)
	if err != nil {
		t.Fatalf("expected Check to detach from canceled request context, got %v", err)
	}
	if snap.State == update.StateFailed || !strings.Contains(snap.ReleaseNotes, "修复更新说明为空") {
		t.Fatalf("unexpected check snapshot: %+v", snap)
	}
	svc1.Close()

	// Simulate restart into v0.7.5: release notes should hydrate immediately without calling Check.
	svc2 := New(Config{
		CurrentVersion: "v0.7.5",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		ReleaseAPI:     srv.URL,
		Client:         srv.Client(),
	})
	defer svc2.Close()
	hydrated := svc2.Status()
	if !strings.Contains(hydrated.ReleaseNotes, "修复更新说明为空") {
		t.Fatalf("expected hydrated release notes after restart, got %+v", hydrated)
	}
}

func TestMirrorOffSurvivesRestart(t *testing.T) {
	t.Cleanup(func() { setRuntimeGitHubMirror("", false) })
	cfg := Config{DBPath: filepath.Join(t.TempDir(), "db"), RuntimeMode: "managed"}
	s := New(cfg)
	defer s.Close()
	if _, err := s.SetContainerPolicy(update.ContainerPullAuto, "", "https://user:password@example.com/", ""); err == nil {
		t.Fatal("accepted credentials")
	}
	if _, err := s.SetContainerPolicy(update.ContainerPullAuto, "", "off", ""); err != nil {
		t.Fatal(err)
	}
	setRuntimeGitHubMirror("", false)
	next := New(cfg)
	defer next.Close()
	if next.GitHubMirror() != "" || next.Status().GithubMirror != "" {
		t.Fatal("disabled mirror restored")
	}
}

func TestAgentMirrorMigrationAndIsolation(t *testing.T) {
	t.Cleanup(func() { setRuntimeGitHubMirror("", false) })
	dir := t.TempDir()
	cfg := Config{DBPath: filepath.Join(dir, "db"), RuntimeMode: "managed"}
	if err := writeJSONAtomic(filepath.Join(dir, containerPolicyFile), containerPullConfig{GithubMirror: "https://old.example.com/"}); err != nil {
		t.Fatal(err)
	}
	s := New(cfg)
	defer s.Close()
	snap, err := s.SetContainerPolicy("auto", "", "off", "")
	if err != nil || snap.AgentGithubMirror != "https://old.example.com/" || snap.GithubMirror != "" {
		t.Fatalf("migration %q %v", snap.AgentGithubMirror, err)
	}
	if _, err = s.SetContainerPolicy("auto", "", "https://backend.example.com/", "off"); err != nil {
		t.Fatal(err)
	}
	next := New(cfg)
	defer next.Close()
	if next.AgentGitHubMirror() != "off" || next.GitHubMirror() != "https://backend.example.com/" {
		t.Fatal("mirror settings not independent")
	}
}
