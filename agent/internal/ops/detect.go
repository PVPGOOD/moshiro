package ops

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func DetectPkgManager() string {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		for _, pm := range []string{"brew", "winget"} {
			if desktopPath(pm) != "" {
				return pm
			}
		}
		return "none"
	}
	candidates := []struct {
		bin  string
		name string
	}{
		{"apt-get", "apt"},
		{"apk", "apk"},
		{"dnf", "dnf"},
		{"yum", "yum"},
		{"zypper", "zypper"},
		{"pacman", "pacman"},
		{"opkg", "opkg"},
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c.bin); err == nil {
			return c.name
		}
	}
	return "none"
}

func DetectDistro() (id, version string) {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS, ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ID=") {
			id = strings.Trim(strings.TrimPrefix(line, "ID="), `"'`)
		} else if strings.HasPrefix(line, "VERSION_ID=") {
			version = strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), `"'`)
		}
	}
	return id, version
}

func DetectInContainer() bool {
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return strings.TrimSpace(os.Getenv("container")) != ""
}

func DetectRebootRequired(ctx context.Context, pkgManager string) (bool, []string) {
	if _, err := os.Stat("/var/run/reboot-required"); err == nil {
		var pkgs []string
		if b, rerr := os.ReadFile("/var/run/reboot-required.pkgs"); rerr == nil {
			seen := make(map[string]bool)
			for _, line := range strings.Split(string(b), "\n") {
				p := strings.TrimSpace(line)
				if p != "" && !seen[p] {
					seen[p] = true
					pkgs = append(pkgs, p)
				}
			}
		}
		return true, pkgs
	}
	if pkgManager == "dnf" || pkgManager == "yum" {
		if path, err := exec.LookPath("needs-restarting"); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := exec.CommandContext(cctx, path, "-r").Run(); err != nil {
				if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func ReadKeyPkgVersions(ctx context.Context, pkgManager string) map[string]string {
	out := make(map[string]string)
	if runtime.GOOS == "linux" {
		if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			if v := strings.TrimSpace(string(b)); v != "" {
				out["kernel"] = v
			}
		}
	}
	queryPkg := func(pkg string) string {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		switch pkgManager {
		case "apt":
			cmd = exec.CommandContext(cctx, "dpkg-query", "-W", "-f=${Version}", pkg)
		case "apk":
			cmd = exec.CommandContext(cctx, "apk", "info", "-v", pkg)
		case "dnf", "yum", "zypper":
			cmd = exec.CommandContext(cctx, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", pkg)
		case "pacman":
			cmd = exec.CommandContext(cctx, "pacman", "-Q", pkg)
		case "opkg":
			cmd = exec.CommandContext(cctx, "opkg", "status", pkg)
		default:
			return ""
		}
		b, err := cmd.Output()
		if err != nil {
			return ""
		}
		s := strings.TrimSpace(string(b))
		if pkgManager == "opkg" {
			for _, line := range strings.Split(s, "\n") {
				if strings.HasPrefix(line, "Version:") {
					return strings.TrimSpace(strings.TrimPrefix(line, "Version:"))
				}
			}
			return ""
		}
		if pkgManager == "pacman" {
			if parts := strings.Fields(s); len(parts) >= 2 {
				return parts[1]
			}
		}
		if pkgManager == "apk" {
			if idx := strings.IndexByte(s, '\n'); idx >= 0 {
				s = s[:idx]
			}
			return strings.TrimPrefix(strings.TrimSpace(s), pkg+"-")
		}
		return s
	}
	for _, logical := range []string{"openssh", "openssl", "curl", "sudo", "systemd", "glibc"} {
		target := logical
		switch pkgManager {
		case "apt":
			if logical == "openssh" {
				target = "openssh-server"
			} else if logical == "glibc" {
				target = "libc6"
			}
		case "dnf", "yum", "zypper":
			if logical == "openssh" {
				target = "openssh-server"
			}
		case "apk":
			if logical == "glibc" {
				target = "musl"
			}
		case "opkg":
			if logical == "openssh" {
				target = "openssh-server"
			} else if logical == "openssl" {
				target = "libopenssl"
			}
		}
		if v := queryPkg(target); v != "" {
			out[logical] = v
		}
	}
	return out
}
