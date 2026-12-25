//go:build !windows

package uninstall

import (
	"os"
	"os/exec"
	"path/filepath"
)

func removeManagedService(isSelf bool, logf func(string, ...any)) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return
	}
	// System unit (root).
	sysUnit := "/etc/systemd/system/moshiro-agent.service"
	if os.Geteuid() == 0 {
		if _, err := os.Stat(sysUnit); err == nil {
			_ = exec.Command("systemctl", "disable", "moshiro-agent.service").Run()
			if !isSelf {
				_ = exec.Command("systemctl", "stop", "moshiro-agent.service").Run()
			}
			_ = os.Remove(sysUnit)
			_ = exec.Command("systemctl", "reset-failed", "moshiro-agent.service").Run()
			_ = exec.Command("systemctl", "daemon-reload").Run()
			logf("Removed system service: %s", sysUnit)
		}
	}
	// User unit (rootless or non-root).
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		userUnit := filepath.Join(home, ".config", "systemd", "user", "moshiro-agent.service")
		if _, err := os.Stat(userUnit); err == nil {
			_ = exec.Command("systemctl", "--user", "disable", "moshiro-agent.service").Run()
			if !isSelf {
				_ = exec.Command("systemctl", "--user", "stop", "moshiro-agent.service").Run()
			}
			_ = os.Remove(userUnit)
			_ = exec.Command("systemctl", "--user", "reset-failed", "moshiro-agent.service").Run()
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
			logf("Removed user service: %s", userUnit)
		}
	}
}

func removeBinaries(binPath string, logf func(string, ...any)) {
	for _, p := range []string{binPath, binPath + ".bak", binPath + ".prev"} {
		if err := os.Remove(p); err == nil {
			logf("Removed binary: %s", p)
		} else if !os.IsNotExist(err) {
			logf("Warning: failed to remove %s: %v", p, err)
		}
	}
	if matches, err := filepath.Glob(filepath.Join(filepath.Dir(binPath), ".moshiro-agent.new.*")); err == nil {
		for _, m := range matches {
			if err := os.Remove(m); err == nil {
				logf("Removed staged binary: %s", m)
			}
		}
	}
}
