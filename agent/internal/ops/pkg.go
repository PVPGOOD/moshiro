package ops

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func runCmd(ctx context.Context, env []string, bin string, args ...string) (stdout, stderr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	if len(env) > 0 {
		cmd.Env = env
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	stdout = outBuf.String()
	stderr = errBuf.String()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return stdout, stderr, exitCode, err
}

// CheckPackagesDirect executes a non-destructive update check using the distro's native package manager.
func CheckPackagesDirect(ctx context.Context, pkgManager string, req PkgCheckRequest, allowlist []string) PkgResult {
	start := time.Now()
	res := PkgResult{
		RequestID:     req.RequestID,
		PkgManager:    pkgManager,
		ExecutionMode: ModeDirect,
		DryRun:        true,
		SecurityOnly:  req.SecurityOnly,
	}
	if pkgManager == "none" {
		res.Error = "no supported package manager detected"
		res.ExitCode = -1
		return res
	}
	pkgs, err := ResolveAndValidatePackages(pkgManager, req.Packages, allowlist)
	if err != nil {
		res.Error = err.Error()
		res.ExitCode = -1
		return res
	}
	refresh := true
	if req.Refresh != nil {
		refresh = *req.Refresh
	}

	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if desktopManager(pkgManager) {
		return desktopPackages(cctx, res, pkgs, allowlist)
	}

	var stdout, stderr string
	var exitCode int
	var cmdErr error
	switch pkgManager {
	case "apt":
		if refresh {
			_, _, _, _ = runCmd(cctx, []string{"DEBIAN_FRONTEND=noninteractive", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}, "apt-get", "update", "-qq")
		}
		args := []string{"-s", "upgrade"}
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, []string{"DEBIAN_FRONTEND=noninteractive", "LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}, "apt-get", args...)
		res.Updates = parseAptSimulated(stdout, req.SecurityOnly, pkgs)
	case "apk":
		if refresh {
			_, _, _, _ = runCmd(cctx, nil, "apk", "update")
		}
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "apk", "version", "-l", "<")
		res.Updates = parseApkVersion(stdout, pkgs)
	case "dnf", "yum":
		args := []string{"check-update"}
		if req.SecurityOnly {
			args = append(args, "--security")
		}
		args = append(args, pkgs...)
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}, pkgManager, args...)
		// dnf/yum return exit code 100 when updates are available.
		if exitCode == 100 {
			exitCode = 0
			cmdErr = nil
		}
		res.Updates = parseDnfCheckUpdate(stdout, req.SecurityOnly)
	case "zypper":
		if refresh {
			_, _, _, _ = runCmd(cctx, nil, "zypper", "--non-interactive", "refresh")
		}
		args := []string{"--non-interactive", "list-updates"}
		if req.SecurityOnly {
			args = []string{"--non-interactive", "list-patches", "--category", "security"}
		}
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "zypper", args...)
		res.Updates = parseZypperUpdates(stdout, req.SecurityOnly, pkgs)
	case "pacman":
		if path, lerr := exec.LookPath("checkupdates"); lerr == nil {
			stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, path)
			if exitCode == 2 && strings.TrimSpace(stdout) == "" {
				exitCode = 0
				cmdErr = nil
			}
			res.Updates = parsePacmanUpdates(stdout, pkgs)
		} else {
			res.Error = "checkupdates (pacman-contrib) not installed"
			res.ExitCode = -1
			return res
		}
	case "opkg":
		if refresh {
			_, _, _, _ = runCmd(cctx, nil, "opkg", "update")
		}
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "opkg", "list-upgradable")
		res.Updates = parseOpkgUpdates(stdout, pkgs)
	default:
		res.Error = "unsupported package manager: " + pkgManager
		res.ExitCode = -1
		return res
	}

	res.DurationMS = time.Since(start).Milliseconds()
	res.ExitCode = exitCode
	res.OK = cmdErr == nil && exitCode == 0
	res.StdoutTail, _ = TruncateOutput(stdout, 16*1024)
	res.StderrTail, _ = TruncateOutput(stderr, 8*1024)
	if cmdErr != nil {
		res.Error = cmdErr.Error()
	}
	res.RebootRequired, res.RebootPackages = DetectRebootRequired(ctx, pkgManager)
	return res
}

// UpgradePackagesDirect performs a structured package upgrade using argv-only exec (never sh -c).
// Defaults to dry_run=true when DryRun is nil, and runs "sshd -t" before restarting sshd.
func UpgradePackagesDirect(ctx context.Context, pkgManager string, req PkgUpgradeRequest, allowlist []string) PkgResult {
	start := time.Now()
	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}
	restartSSHD := true
	if req.RestartSSHD != nil {
		restartSSHD = *req.RestartSSHD
	}
	res := PkgResult{
		RequestID:     req.RequestID,
		PkgManager:    pkgManager,
		ExecutionMode: ModeDirect,
		DryRun:        dryRun,
		SecurityOnly:  req.SecurityOnly,
	}
	if pkgManager == "none" {
		res.Error = "no supported package manager detected"
		res.ExitCode = -1
		return res
	}
	pkgs, err := ResolveAndValidatePackages(pkgManager, req.Packages, allowlist)
	if err != nil {
		res.Error = err.Error()
		res.ExitCode = -1
		return res
	}
	if pkgManager == "pacman" && len(pkgs) > 0 && !dryRun {
		res.Error = "partial upgrades on Arch/pacman are disabled for safety; omit packages for full -Syu"
		res.ExitCode = -1
		return res
	}

	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = 180
	}
	if timeout > 600 {
		timeout = 600
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	if desktopManager(pkgManager) {
		return desktopPackages(cctx, res, pkgs, allowlist)
	}

	// Snapshot versions before upgrade to emit an accurate before/after diff for audit history.
	beforeVers := ReadKeyPkgVersions(ctx, pkgManager)

	if dryRun {
		checkRes := CheckPackagesDirect(cctx, pkgManager, PkgCheckRequest{
			RequestID:    req.RequestID,
			SecurityOnly: req.SecurityOnly,
			Packages:     pkgs,
		}, allowlist)
		checkRes.DryRun = true
		checkRes.DurationMS = time.Since(start).Milliseconds()
		return checkRes
	}

	var stdout, stderr string
	var exitCode int
	var cmdErr error
	switch pkgManager {
	case "apt":
		env := []string{"DEBIAN_FRONTEND=noninteractive", "LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		_, _, _, _ = runCmd(cctx, env, "apt-get", "update", "-qq")
		if len(pkgs) > 0 {
			args := append([]string{"install", "--only-upgrade", "-y", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)
			stdout, stderr, exitCode, cmdErr = runCmd(cctx, env, "apt-get", args...)
		} else if req.SecurityOnly {
			if uaPath, lerr := exec.LookPath("unattended-upgrade"); lerr == nil {
				stdout, stderr, exitCode, cmdErr = runCmd(cctx, env, uaPath, "-v")
			} else {
				args := []string{"upgrade", "-y", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}
				stdout, stderr, exitCode, cmdErr = runCmd(cctx, env, "apt-get", args...)
			}
		} else {
			args := []string{"upgrade", "-y", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}
			stdout, stderr, exitCode, cmdErr = runCmd(cctx, env, "apt-get", args...)
		}
	case "apk":
		_, _, _, _ = runCmd(cctx, nil, "apk", "update")
		args := []string{"upgrade", "--no-cache"}
		args = append(args, pkgs...)
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "apk", args...)
	case "dnf", "yum":
		env := []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		args := []string{"upgrade", "-y"}
		if req.SecurityOnly && len(pkgs) == 0 {
			args = append(args, "--security")
		}
		args = append(args, pkgs...)
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, env, pkgManager, args...)
	case "zypper":
		_, _, _, _ = runCmd(cctx, nil, "zypper", "--non-interactive", "refresh")
		var args []string
		if req.SecurityOnly && len(pkgs) == 0 {
			args = []string{"--non-interactive", "patch", "--category", "security"}
		} else {
			args = append([]string{"--non-interactive", "update"}, pkgs...)
		}
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "zypper", args...)
	case "pacman":
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "pacman", "-Syu", "--noconfirm")
	case "opkg":
		_, _, _, _ = runCmd(cctx, nil, "opkg", "update")
		if len(pkgs) == 0 {
			res.Error = "opkg requires explicit package names to upgrade safely"
			res.ExitCode = -1
			return res
		}
		args := append([]string{"upgrade"}, pkgs...)
		stdout, stderr, exitCode, cmdErr = runCmd(cctx, nil, "opkg", args...)
	default:
		res.Error = "unsupported package manager: " + pkgManager
		res.ExitCode = -1
		return res
	}

	// Pre-restart SSH safety check whenever openssh packages were targeted or changed.
	touchedSSHD := false
	for _, p := range pkgs {
		if IsSSHDPackage(p) {
			touchedSSHD = true
			break
		}
	}
	afterVers := ReadKeyPkgVersions(ctx, pkgManager)
	for k, afterV := range afterVers {
		if beforeV := beforeVers[k]; beforeV != afterV {
			res.Upgraded = append(res.Upgraded, PkgUpdate{Name: k, From: beforeV, To: afterV})
			if k == "openssh" {
				touchedSSHD = true
			}
		}
	}

	if touchedSSHD && restartSSHD && cmdErr == nil && exitCode == 0 {
		if sshdPath, lerr := exec.LookPath("sshd"); lerr == nil {
			res.SSHDChecked = true
			if _, sshdErr, code, err := runCmd(cctx, nil, sshdPath, "-t"); err != nil || code != 0 {
				res.OK = false
				res.ExitCode = 1
				res.Error = fmt.Sprintf("sshd -t failed; skipped restart to prevent lockout: %s", strings.TrimSpace(sshdErr))
				res.DurationMS = time.Since(start).Milliseconds()
				res.StdoutTail, _ = TruncateOutput(stdout, 16*1024)
				res.StderrTail, _ = TruncateOutput(stderr+"\n"+sshdErr, 8*1024)
				return res
			}
			if _, _, rcode, rerr := runCmd(cctx, nil, "systemctl", "reload-or-restart", "ssh"); rerr == nil && rcode == 0 {
				res.SSHDRestarted = true
			} else if _, _, rcode, rerr := runCmd(cctx, nil, "systemctl", "reload-or-restart", "sshd"); rerr == nil && rcode == 0 {
				res.SSHDRestarted = true
			} else if _, _, rcode, rerr := runCmd(cctx, nil, "rc-service", "sshd", "reload"); rerr == nil && rcode == 0 {
				res.SSHDRestarted = true
			}
		}
	}

	res.DurationMS = time.Since(start).Milliseconds()
	res.ExitCode = exitCode
	res.OK = cmdErr == nil && exitCode == 0
	res.StdoutTail, _ = TruncateOutput(stdout, 16*1024)
	res.StderrTail, _ = TruncateOutput(stderr, 8*1024)
	if cmdErr != nil {
		res.Error = cmdErr.Error()
	}
	res.RebootRequired, res.RebootPackages = DetectRebootRequired(ctx, pkgManager)
	return res
}

func parseAptSimulated(out string, securityOnly bool, filter []string) []PkgUpdate {
	fset := make(map[string]bool, len(filter))
	for _, p := range filter {
		fset[p] = true
	}
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		name := fields[1]
		if len(fset) > 0 && !fset[name] {
			continue
		}
		isSec := strings.Contains(strings.ToLower(line), "security")
		if securityOnly && !isSec {
			continue
		}
		from := ""
		to := ""
		if strings.HasPrefix(fields[2], "[") && strings.HasSuffix(fields[2], "]") {
			from = strings.Trim(fields[2], "[]")
		}
		for _, tok := range fields[2:] {
			if strings.HasPrefix(tok, "(") {
				to = strings.TrimPrefix(tok, "(")
				break
			}
		}
		items = append(items, PkgUpdate{Name: name, From: from, To: to, Security: isSec})
	}
	return items
}

func parseApkVersion(out string, filter []string) []PkgUpdate {
	fset := make(map[string]bool, len(filter))
	for _, p := range filter {
		fset[p] = true
	}
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Installed:") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 3 {
			continue
		}
		full := parts[0]
		idx := strings.LastIndexByte(full, '-')
		name := full
		from := ""
		if idx > 0 {
			name = full[:idx]
			if sub := strings.LastIndexByte(name, '-'); sub > 0 && len(name[sub+1:]) > 0 && name[sub+1] >= '0' && name[sub+1] <= '9' {
				from = name[sub+1:] + full[idx:]
				name = name[:sub]
			} else {
				from = full[idx+1:]
			}
		}
		if len(fset) > 0 && !fset[name] {
			continue
		}
		items = append(items, PkgUpdate{Name: name, From: from, To: parts[2]})
	}
	return items
}

func parseDnfCheckUpdate(out string, securityOnly bool) []PkgUpdate {
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Last metadata") || strings.HasPrefix(line, "Security:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.Contains(fields[0], ".") {
			continue
		}
		name := fields[0]
		if dot := strings.LastIndexByte(name, '.'); dot > 0 {
			name = name[:dot]
		}
		items = append(items, PkgUpdate{Name: name, To: fields[1], Security: securityOnly})
	}
	return items
}

func parseZypperUpdates(out string, securityOnly bool, filter []string) []PkgUpdate {
	fset := make(map[string]bool, len(filter))
	for _, p := range filter {
		fset[p] = true
	}
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "|") {
			continue
		}
		cols := strings.Split(line, "|")
		if len(cols) < 5 {
			continue
		}
		status := strings.TrimSpace(cols[0])
		if status == "S" || strings.HasPrefix(status, "-") {
			continue
		}
		name := strings.TrimSpace(cols[2])
		if name == "" || name == "Name" {
			continue
		}
		if len(fset) > 0 && !fset[name] {
			continue
		}
		items = append(items, PkgUpdate{
			Name:     name,
			From:     strings.TrimSpace(cols[3]),
			To:       strings.TrimSpace(cols[4]),
			Security: securityOnly,
		})
	}
	return items
}

func parsePacmanUpdates(out string, filter []string) []PkgUpdate {
	fset := make(map[string]bool, len(filter))
	for _, p := range filter {
		fset[p] = true
	}
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "->" {
			continue
		}
		if len(fset) > 0 && !fset[fields[0]] {
			continue
		}
		items = append(items, PkgUpdate{Name: fields[0], From: fields[1], To: fields[3]})
	}
	return items
}

func parseOpkgUpdates(out string, filter []string) []PkgUpdate {
	fset := make(map[string]bool, len(filter))
	for _, p := range filter {
		fset[p] = true
	}
	var items []PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[1] != "-" || fields[3] != "-" {
			continue
		}
		if len(fset) > 0 && !fset[fields[0]] {
			continue
		}
		items = append(items, PkgUpdate{Name: fields[0], From: fields[2], To: fields[4]})
	}
	return items
}
