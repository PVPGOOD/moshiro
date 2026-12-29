package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Runner struct {
	mu    sync.RWMutex
	cfg   Config
	audit *AuditCollector
}

func NewRunner(cfg Config) *Runner {
	if strings.TrimSpace(cfg.HelperPath) == "" {
		cfg.HelperPath = DefaultHelperPath
	}
	if strings.TrimSpace(cfg.HelperSocket) == "" {
		cfg.HelperSocket = DefaultHelperSocket
	}
	return &Runner{
		cfg:   cfg,
		audit: NewAuditCollector(),
	}
}

func (r *Runner) Config() Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// UpdateConfig hot-reloads local-only ops settings without restarting the agent.
func (r *Runner) UpdateConfig(cfg Config) {
	if strings.TrimSpace(cfg.HelperPath) == "" {
		cfg.HelperPath = DefaultHelperPath
	}
	if strings.TrimSpace(cfg.HelperSocket) == "" {
		cfg.HelperSocket = DefaultHelperSocket
	}
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
}

func (r *Runner) AuditCollector() *AuditCollector {
	return r.audit
}

func (r *Runner) DetectMode() (mode string, isRoot, inContainer, helperAvail bool) {
	cfg := r.Config()
	inContainer = DetectInContainer()
	isRoot = runtime.GOOS != "windows" && os.Geteuid() == 0
	if isRoot && !inContainer {
		return ModeDirect, true, false, false
	}
	if inContainer {
		if st, err := os.Stat(cfg.HelperSocket); err == nil && st.Mode()&os.ModeSocket != 0 {
			return ModeSocketHelper, false, true, true
		}
		return ModeUnprivileged, false, true, false
	}
	if st, err := os.Stat(cfg.HelperPath); err == nil && !st.IsDir() {
		if _, lerr := exec.LookPath("sudo"); lerr == nil {
			return ModeSudoHelper, false, false, true
		}
	}
	return ModeUnprivileged, false, false, false
}

func (r *Runner) Capabilities(ctx context.Context) Capabilities {
	cfg := r.Config()
	pm := DetectPkgManager()
	distroID, distroVer := DetectDistro()
	mode, isRoot, inContainer, helperAvail := r.DetectMode()
	rebootReq, rebootPkgs := DetectRebootRequired(ctx, pm)
	vers := ReadKeyPkgVersions(ctx, pm)
	caps := Capabilities{
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		DistroID:         distroID,
		DistroVersion:    distroVer,
		PkgManager:       pm,
		IsRoot:           isRoot,
		InContainer:      inContainer,
		ExecutionMode:    mode,
		HelperAvailable:  helperAvail,
		AllowOpsPatch:    cfg.AllowOpsPatch,
		AllowShellExec:   cfg.AllowShellExec,
		AllowShellReboot: cfg.AllowShellReboot,
		AllowedPackages:  cfg.AllowedPackages,
		RebootRequired:   rebootReq,
		RebootPackages:   rebootPkgs,
		KeyPkgVersions:   vers,
	}
	switch mode {
	case ModeUnprivileged:
		if inContainer {
			caps.Notes = "rootless container without ops socket helper mounted; pkg_upgrade/reboot unavailable"
		} else {
			caps.Notes = "non-root agent without moshiro-ops-helper; install helper + sudoers once as root to enable pkg_upgrade/reboot"
		}
	case ModeDirect:
		if !cfg.AllowOpsPatch || !cfg.AllowShellExec {
			caps.Notes = "running as root; enable allow_ops_patch / allow_shell_exec / allow_shell_reboot in local agent config.json as needed"
		}
	}
	return caps
}

func (r *Runner) CheckPackages(ctx context.Context, req PkgCheckRequest) PkgResult {
	cfg := r.Config()
	pm := DetectPkgManager()
	mode, _, _, _ := r.DetectMode()
	if mode == ModeSudoHelper || mode == ModeSocketHelper {
		refresh := true
		if req.Refresh != nil {
			refresh = *req.Refresh
		}
		pkgs, err := ResolveAndValidatePackages(pm, req.Packages, cfg.AllowedPackages)
		if err != nil {
			return PkgResult{RequestID: req.RequestID, PkgManager: pm, ExecutionMode: mode, DryRun: true, ExitCode: -1, Error: err.Error()}
		}
		return r.callHelperPkg(ctx, mode, req.RequestID, pm, HelperRequest{
			Action:       "pkg_check",
			SecurityOnly: req.SecurityOnly,
			DryRun:       true,
			Packages:     pkgs,
			Refresh:      refresh,
		})
	}
	res := CheckPackagesDirect(ctx, pm, req, cfg.AllowedPackages)
	res.ExecutionMode = mode
	return res
}

func (r *Runner) UpgradePackages(ctx context.Context, req PkgUpgradeRequest) PkgResult {
	cfg := r.Config()
	pm := DetectPkgManager()
	mode, _, _, _ := r.DetectMode()
	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}
	if !dryRun && !cfg.AllowOpsPatch {
		return PkgResult{
			RequestID:     req.RequestID,
			PkgManager:    pm,
			ExecutionMode: mode,
			DryRun:        false,
			ExitCode:      -1,
			Error:         "allow_ops_patch is disabled in local agent config.json",
		}
	}
	if mode == ModeUnprivileged && !dryRun {
		return PkgResult{
			RequestID:     req.RequestID,
			PkgManager:    pm,
			ExecutionMode: mode,
			DryRun:        false,
			ExitCode:      -1,
			Error:         "unprivileged agent requires moshiro-ops-helper (sudoers or socket bridge) for package upgrades",
		}
	}
	if mode == ModeSudoHelper || mode == ModeSocketHelper {
		pkgs, err := ResolveAndValidatePackages(pm, req.Packages, cfg.AllowedPackages)
		if err != nil {
			return PkgResult{RequestID: req.RequestID, PkgManager: pm, ExecutionMode: mode, DryRun: dryRun, ExitCode: -1, Error: err.Error()}
		}
		return r.callHelperPkg(ctx, mode, req.RequestID, pm, HelperRequest{
			Action:       "pkg_upgrade",
			SecurityOnly: req.SecurityOnly,
			DryRun:       dryRun,
			Packages:     pkgs,
			TimeoutSec:   req.TimeoutSec,
		})
	}
	return UpgradePackagesDirect(ctx, pm, req, cfg.AllowedPackages)
}

func (r *Runner) callHelperPkg(ctx context.Context, mode, reqID, pm string, hreq HelperRequest) PkgResult {
	start := time.Now()
	raw, err := r.callHelper(ctx, mode, hreq)
	res := PkgResult{
		RequestID:     reqID,
		PkgManager:    pm,
		ExecutionMode: mode,
		DryRun:        hreq.DryRun,
		SecurityOnly:  hreq.SecurityOnly,
		DurationMS:    time.Since(start).Milliseconds(),
	}
	if err != nil {
		res.ExitCode = -1
		res.Error = err.Error()
		return res
	}
	if jerr := json.Unmarshal(raw, &res); jerr != nil {
		res.ExitCode = -1
		res.Error = "invalid helper response: " + jerr.Error()
		res.StdoutTail, _ = TruncateOutput(string(raw), 4096)
		return res
	}
	res.RequestID = reqID
	res.ExecutionMode = mode
	if res.PkgManager == "" {
		res.PkgManager = pm
	}
	res.DurationMS = time.Since(start).Milliseconds()
	return res
}

func (r *Runner) callHelper(ctx context.Context, mode string, hreq HelperRequest) ([]byte, error) {
	cfg := r.Config()
	payload, err := json.Marshal(hreq)
	if err != nil {
		return nil, err
	}
	timeout := hreq.TimeoutSec
	if timeout <= 0 {
		timeout = 180
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	if mode == ModeSocketHelper {
		d := net.Dialer{Timeout: 5 * time.Second}
		conn, derr := d.DialContext(cctx, "unix", cfg.HelperSocket)
		if derr != nil {
			return nil, fmt.Errorf("connect ops helper socket: %w", derr)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Duration(timeout) * time.Second))
		if _, werr := conn.Write(append(payload, '\n')); werr != nil {
			return nil, fmt.Errorf("write ops helper socket: %w", werr)
		}
		var buf bytes.Buffer
		if _, rerr := buf.ReadFrom(conn); rerr != nil {
			return nil, fmt.Errorf("read ops helper socket: %w", rerr)
		}
		return bytes.TrimSpace(buf.Bytes()), nil
	}

	args := []string{"-n", cfg.HelperPath, hreq.Action}
	if hreq.SecurityOnly {
		args = append(args, "--security-only")
	}
	if hreq.DryRun {
		args = append(args, "--dry-run")
	}
	if hreq.DelaySec > 0 {
		args = append(args, fmt.Sprintf("--delay=%d", hreq.DelaySec))
	}
	if len(hreq.Packages) > 0 {
		args = append(args, "--")
		args = append(args, hreq.Packages...)
	}
	cmd := exec.CommandContext(cctx, "sudo", args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		errTxt := strings.TrimSpace(errBuf.String())
		if outBuf.Len() > 0 && json.Valid(bytes.TrimSpace(outBuf.Bytes())) {
			return bytes.TrimSpace(outBuf.Bytes()), nil
		}
		if errTxt != "" {
			return nil, fmt.Errorf("ops helper failed: %s", errTxt)
		}
		return nil, fmt.Errorf("ops helper failed: %w", err)
	}
	return bytes.TrimSpace(outBuf.Bytes()), nil
}
