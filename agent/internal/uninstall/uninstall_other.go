//go:build !windows

package uninstall

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// 仅移除当前用户范围内指向本程序的服务，避免独立副本影响其他实例。
func removeManagedService(binary string, isSelf bool, logf func(string, ...any)) error {
	home, _ := os.UserHomeDir()
	root := os.Geteuid() == 0
	if runtime.GOOS == "darwin" {
		const label = "io.moshiro.agent"
		path := filepath.Join(home, "Library/LaunchAgents", label+".plist")
		domain := fmt.Sprintf("gui/%d", os.Geteuid())
		if root {
			path = "/Library/LaunchDaemons/" + label + ".plist"
			domain = "system"
		}
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !bytes.Contains(data, []byte("<string>"+html.EscapeString(binary)+"</string>")) {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		target := domain + "/" + label
		if exec.Command("launchctl", "print", target).Run() == nil {
			return exec.Command("launchctl", "bootout", target).Run()
		}
		return nil
	}
	unit := filepath.Join(home, ".config/systemd/user/moshiro-agent.service")
	secret := filepath.Join(home, ".config/moshiro/agent.credential")
	args := []string{"--user"}
	if root {
		unit = "/etc/systemd/system/moshiro-agent.service"
		secret = "/etc/moshiro/agent.credential"
		args = nil
		const path = "/etc/init.d/moshiro-agent"
		if data, err := os.ReadFile(path); err == nil && bytes.Contains(data, []byte(binary)) {
			if bytes.Contains(data, []byte("openrc-run")) {
				_ = exec.Command("rc-update", "del", "moshiro-agent", "default").Run()
				if !isSelf {
					_ = exec.Command("rc-service", "moshiro-agent", "stop").Run()
				}
			} else {
				_ = exec.Command(path, "disable").Run()
				if !isSelf {
					_ = exec.Command(path, "stop").Run()
				}
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			return removeSecret(secret)
		}
	}
	data, err := os.ReadFile(unit)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.Contains(data, []byte(binary)) {
		return nil
	}
	run := func(argv ...string) error { return exec.Command("systemctl", append(args, argv...)...).Run() }
	if err := run("disable", "moshiro-agent.service"); err != nil {
		logf("无法禁用服务: %v", err)
	}
	if !isSelf {
		_ = run("stop", "moshiro-agent.service")
	}
	if err := os.Remove(unit); err != nil {
		return err
	}
	if err := removeSecret(secret); err != nil {
		return err
	}
	if err := run("daemon-reload"); err != nil {
		return err
	}
	if isSelf {
		return run("--no-block", "stop", "moshiro-agent.service")
	}
	return nil
}
func removeSecret(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeBinaries(binPath string, logf func(string, ...any)) {
	const link = "/usr/local/bin/moshiro-agent"
	if binPath == "/opt/moshiro/bin/moshiro-agent" {
		if target, err := os.Readlink(link); err == nil && target == binPath {
			_ = os.Remove(link)
		}
	}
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
