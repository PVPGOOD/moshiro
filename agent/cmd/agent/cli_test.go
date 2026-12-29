package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
)

func TestCLISSHAndOpsToggleWithHotReload(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	initial := enroll.Config{
		BackendURL: "http://127.0.0.1:8080",
		NodeID:     7,
		Name:       "hk-test",
		Credential: "secret-credential-value",
		ProbePort:  19400,
		Protocols:  []string{"tcp", "tls", "quic"},
	}
	if err := enroll.Save(cfgPath, initial); err != nil {
		t.Fatalf("save initial config: %v", err)
	}

	api := localapi.New(localapi.Snapshot{
		NodeID:     7,
		Name:       "hk-test",
		Version:    "v0.7.14",
		Connected:  true,
		ProbeReady: true,
		TCPReady:   true,
		QUICReady:  true,
		ProbePort:  19400,
		WorkState:  "idle",
		Protocols:  []string{"tcp", "tls", "quic"},
	}, localapi.ConfigView{
		BackendURL:          "http://127.0.0.1:8080",
		ProbePort:           19400,
		Protocols:           []string{"tcp", "tls", "quic"},
		AuditCollectEnabled: true,
	})
	reloadCalls := 0
	api.SetReloadHandler(func() (localapi.ConfigView, error) {
		reloadCalls++
		cfg, err := loadConfig(cfgPath)
		if err != nil {
			return localapi.ConfigView{}, err
		}
		v := localapi.ConfigView{
			BackendURL:          cfg.BackendURL,
			ProbePort:           cfg.ProbePort,
			Protocols:           cfg.Protocols,
			AllowOpsPatch:       cfg.AllowOpsPatch,
			AllowShellExec:      cfg.AllowShellExec,
			AllowShellReboot:    cfg.AllowShellReboot,
			AuditCollectEnabled: auditFlagValue(cfg.AuditCollectEnabled),
		}
		api.UpdateConfig(v)
		return v, nil
	})
	ts := httptest.NewServer(api)
	defer ts.Close()
	listenAddr := strings.TrimPrefix(ts.URL, "http://")

	// 1. healthy / health returns 0 when connected & probe_ready.
	var out, errOut bytes.Buffer
	if rc := runCLISubcommand("healthy", []string{"-listen", listenAddr, "-json"}, &out, &errOut); rc != 0 {
		t.Fatalf("healthy failed: rc=%d err=%s out=%s", rc, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"ok": true`) {
		t.Fatalf("unexpected healthy output: %s", out.String())
	}

	// 2. config show must redact credential.
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("config", []string{"show", "-config", cfgPath}, &out, &errOut); rc != 0 {
		t.Fatalf("config show failed: rc=%d err=%s", rc, errOut.String())
	}
	if strings.Contains(out.String(), "secret-credential-value") || !strings.Contains(out.String(), `"credential": "***"`) {
		t.Fatalf("config show leaked or missed credential redaction: %s", out.String())
	}

	// 3. ssh on enables allow_shell_exec and triggers hot reload.
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("ssh", []string{"on", "-config", cfgPath, "-listen", listenAddr}, &out, &errOut); rc != 0 {
		t.Fatalf("ssh on failed: rc=%d err=%s", rc, errOut.String())
	}
	if reloadCalls != 1 {
		t.Fatalf("expected 1 reload call after ssh on, got %d", reloadCalls)
	}
	disk, err := loadConfig(cfgPath)
	if err != nil || !disk.AllowShellExec || disk.Credential != "secret-credential-value" {
		t.Fatalf("expected allow_shell_exec=true & credential preserved, got %+v err=%v", disk, err)
	}

	// 4. ssh off disables allow_shell_exec and hot reloads again.
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("ssh", []string{"off", "-config", cfgPath, "-listen", listenAddr}, &out, &errOut); rc != 0 {
		t.Fatalf("ssh off failed: rc=%d err=%s", rc, errOut.String())
	}
	if reloadCalls != 2 {
		t.Fatalf("expected 2 reload calls after ssh off, got %d", reloadCalls)
	}
	disk, _ = loadConfig(cfgPath)
	if disk.AllowShellExec {
		t.Fatalf("expected allow_shell_exec=false after ssh off")
	}

	// 5. ops all on enables patch + shell + reboot together.
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("ops", []string{"all", "on", "-config", cfgPath, "-listen", listenAddr, "-json"}, &out, &errOut); rc != 0 {
		t.Fatalf("ops all on failed: rc=%d err=%s", rc, errOut.String())
	}
	var res map[string]any
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["reloaded"] != true {
		t.Fatalf("unexpected ops all on json output: %s", out.String())
	}
	disk, _ = loadConfig(cfgPath)
	if !disk.AllowShellExec || !disk.AllowOpsPatch || !disk.AllowShellReboot {
		t.Fatalf("expected all ops flags enabled, got %+v", disk)
	}

	// 6. config set allow_ops_patch false + explicit reload command.
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("config", []string{"set", "allow_ops_patch", "false", "-no-reload", "-config", cfgPath}, &out, &errOut); rc != 0 {
		t.Fatalf("config set failed: rc=%d err=%s", rc, errOut.String())
	}
	if reloadCalls != 3 {
		t.Fatalf("expected reloadCalls unchanged at 3 with -no-reload, got %d", reloadCalls)
	}
	out.Reset()
	errOut.Reset()
	if rc := runCLISubcommand("reload", []string{"-listen", listenAddr}, &out, &errOut); rc != 0 {
		t.Fatalf("reload cmd failed: rc=%d err=%s", rc, errOut.String())
	}
	if reloadCalls != 4 {
		t.Fatalf("expected 4 reload calls after reload cmd, got %d", reloadCalls)
	}
}
