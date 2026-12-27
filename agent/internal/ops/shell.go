package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ExecShell runs an arbitrary shell command strictly gated by local allow_shell_exec opt-in.
func (r *Runner) ExecShell(ctx context.Context, req ShellExecRequest) ShellExecResult {
	start := time.Now()
	cfg := r.Config()
	mode, _, inContainer, _ := r.DetectMode()
	res := ShellExecResult{
		RequestID:     req.RequestID,
		ExecutionMode: mode,
	}
	if !cfg.AllowShellExec {
		res.ExitCode = -1
		res.Error = "allow_shell_exec is disabled in local agent config.json"
		return res
	}
	cmdStr := strings.TrimSpace(req.Cmd)
	if cmdStr == "" {
		res.ExitCode = -1
		res.Error = "cmd is required"
		return res
	}
	if inContainer {
		res.ExitCode = -1
		res.Error = "shell_exec is unavailable inside distroless nonroot container"
		return res
	}
	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = DefaultShellTimeout
	}
	if timeout > MaxShellTimeout {
		timeout = MaxShellTimeout
	}
	maxBytes := req.MaxOutputBytes
	if maxBytes <= 0 || maxBytes > MaxOutputBytes {
		maxBytes = MaxOutputBytes
	}

	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, "cmd.exe", "/C", cmdStr)
	} else {
		shellBin := "/bin/sh"
		if p, err := exec.LookPath("bash"); err == nil {
			shellBin = p
		}
		cmd = exec.CommandContext(cctx, shellBin, "-c", cmdStr)
	}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		if !filepath.IsAbs(cwd) {
			res.ExitCode = -1
			res.Error = "cwd must be an absolute path"
			return res
		}
		cmd.Dir = cwd
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	res.DurationMS = time.Since(start).Milliseconds()

	var t1, t2 bool
	res.Stdout, t1 = TruncateOutput(outBuf.String(), maxBytes)
	res.Stderr, t2 = TruncateOutput(errBuf.String(), maxBytes/2)
	res.Truncated = t1 || t2
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			res.ExitCode = -1
			res.Error = fmt.Sprintf("command timed out after %ds", timeout)
		} else if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
			res.Error = err.Error()
		} else {
			res.ExitCode = -1
			res.Error = err.Error()
		}
		return res
	}
	res.OK = true
	res.ExitCode = 0
	return res
}

// Reboot schedules a delayed host reboot so the WSS ACK reaches the Backend before shutdown.
func (r *Runner) Reboot(ctx context.Context, req RebootRequest) RebootResult {
	cfg := r.Config()
	mode, _, _, _ := r.DetectMode()
	delay := req.DelaySec
	if delay <= 0 {
		delay = 5
	}
	if delay > 600 {
		delay = 600
	}
	res := RebootResult{
		RequestID:     req.RequestID,
		ExecutionMode: mode,
		DelaySec:      delay,
	}
	if !req.Confirm {
		res.Error = "confirm=true is required to reboot node"
		return res
	}
	if !cfg.AllowShellReboot {
		res.Error = "allow_shell_reboot is disabled in local agent config.json"
		return res
	}
	if mode == ModeSudoHelper || mode == ModeSocketHelper {
		raw, err := r.callHelper(ctx, mode, HelperRequest{Action: "reboot", DelaySec: delay})
		if err != nil {
			res.Error = err.Error()
			return res
		}
		_ = json.Unmarshal(raw, &res)
		res.RequestID = req.RequestID
		res.ExecutionMode = mode
		if res.Error == "" {
			res.OK = true
			res.Scheduled = true
			res.DelaySec = delay
			if res.Message == "" {
				res.Message = fmt.Sprintf("reboot scheduled in %ds", delay)
			}
		}
		return res
	}

	if runtime.GOOS == "windows" {
		cmd := exec.CommandContext(ctx, "shutdown", "/r", "/t", fmt.Sprintf("%d", delay))
		if out, err := cmd.CombinedOutput(); err != nil {
			res.Error = fmt.Sprintf("shutdown failed: %s (%v)", strings.TrimSpace(string(out)), err)
			return res
		}
		res.OK = true
		res.Scheduled = true
		res.Message = fmt.Sprintf("reboot scheduled in %ds", delay)
		return res
	}

	// Delay in a detached goroutine so the WSS response flushes before systemd stops the network/agent.
	// Also allows unprivileged users on hosts with polkit rules permitting org.freedesktop.login1.reboot.
	go func() {
		time.Sleep(time.Duration(delay) * time.Second)
		if p, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.Command(p, "reboot").Run()
			return
		}
		if p, err := exec.LookPath("reboot"); err == nil {
			_ = exec.Command(p).Run()
			return
		}
		if p, err := exec.LookPath("shutdown"); err == nil {
			_ = exec.Command(p, "-r", "now").Run()
		}
	}()
	res.OK = true
	res.Scheduled = true
	res.Message = fmt.Sprintf("reboot scheduled in %ds via %s", delay, mode)
	return res
}
