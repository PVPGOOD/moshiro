package ops

import (
	"context"
	"strings"
	"testing"
)

func TestPackageValidationAndAliases(t *testing.T) {
	if !ValidatePackageName("openssh-server") || !ValidatePackageName("libssl3:amd64") {
		t.Fatal("expected valid package names accepted")
	}
	for _, bad := range []string{"", "-y", "openssh;id", "pkg$(whoami)", "../etc/passwd", "a b"} {
		if ValidatePackageName(bad) {
			t.Fatalf("expected invalid package rejected: %q", bad)
		}
	}
	got, err := ResolvePackageName("apt", "openssh")
	if err != nil || got != "openssh-server" {
		t.Fatalf("expected openssh-server for apt, got %q err=%v", got, err)
	}
	got, err = ResolvePackageName("apk", "openssh")
	if err != nil || got != "openssh" {
		t.Fatalf("expected openssh for apk, got %q err=%v", got, err)
	}
	if _, err := ResolveAndValidatePackages("apt", []string{"curl"}, []string{"openssh*"}); err == nil {
		t.Fatal("expected allowlist rejection for curl")
	}
	okList, err := ResolveAndValidatePackages("apt", []string{"openssh"}, []string{"openssh*"})
	if err != nil || len(okList) != 1 || okList[0] != "openssh-server" {
		t.Fatalf("expected allowed openssh-server, got %+v err=%v", okList, err)
	}
}

func TestShellAndRebootGuardrails(t *testing.T) {
	r := NewRunner(Config{
		AllowShellExec:   false,
		AllowShellReboot: false,
		AllowOpsPatch:    false,
	})
	ctx := context.Background()
	sr := r.ExecShell(ctx, ShellExecRequest{Cmd: "echo hi"})
	if sr.OK || !strings.Contains(sr.Error, "disabled") {
		t.Fatalf("expected disabled error for shell_exec, got %+v", sr)
	}
	rr := r.Reboot(ctx, RebootRequest{Confirm: false})
	if rr.OK || !strings.Contains(rr.Error, "confirm") {
		t.Fatalf("expected confirm required error, got %+v", rr)
	}
	rr2 := r.Reboot(ctx, RebootRequest{Confirm: true})
	if rr2.OK || !strings.Contains(rr2.Error, "disabled") {
		t.Fatalf("expected disabled error for reboot, got %+v", rr2)
	}
	pr := r.UpgradePackages(ctx, PkgUpgradeRequest{DryRun: boolPtr(false), Packages: []string{"openssh"}})
	if pr.OK || !strings.Contains(pr.Error, "disabled") {
		t.Fatalf("expected disabled error for non-dry upgrade, got %+v", pr)
	}
}

func TestTruncateAndAuditParsers(t *testing.T) {
	long := strings.Repeat("a", 500) + " --token=secret123"
	out, trunc := TruncateOutput(long, 200)
	if !trunc || strings.Contains(out, "secret123") {
		t.Fatalf("expected truncated and redacted output, trunc=%v out=%q", trunc, out)
	}

	ev, ip, user := ParseAuthLine("Dec 27 10:00:01 vps sshd[123]: Failed password for invalid user bob from 203.0.113.5 port 4444 ssh2")
	if ev != "ssh_failed" || ip != "203.0.113.5" || user != "bo***" {
		t.Fatalf("unexpected auth parse: ev=%q ip=%q user=%q", ev, ip, user)
	}
	ev, _, _ = ParseAuthLine("Dec 27 10:00:02 vps sudo: admin : COMMAND=/usr/bin/apt update")
	if ev != "sudo" {
		t.Fatalf("expected sudo, got %q", ev)
	}
	k, sev := ClassifyKernelLine("Out of memory: Killed process 999 (python3) total-vm:200000kB")
	if k != "oom_kill" || sev != "critical" {
		t.Fatalf("expected oom_kill/critical, got %q/%q", k, sev)
	}
	diffs := diffMap(100, "port", map[string]string{"tcp:22": "all"}, map[string]string{"tcp:22": "all", "tcp:8080": "all"})
	if len(diffs) != 1 || diffs[0].Action != "added" || diffs[0].Subject != "tcp:8080" {
		t.Fatalf("unexpected drift diff: %+v", diffs)
	}
}

func boolPtr(v bool) *bool { return &v }
