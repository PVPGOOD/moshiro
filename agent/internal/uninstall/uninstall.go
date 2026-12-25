package uninstall

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Options struct {
	ConfigPath  string
	BinaryPath  string
	ProbePort   int
	Reason      string
	IsSelf      bool
	SkipService bool
	InContainer bool
	Logf        func(format string, args ...any)
}

func readProbePort(configPath string) int {
	if configPath == "" {
		return 0
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return 0
	}
	var cfg struct {
		ProbePort int `json:"probe_port"`
	}
	if json.Unmarshal(raw, &cfg) == nil && cfg.ProbePort > 0 {
		return cfg.ProbePort
	}
	return 0
}

// Run performs zero-residue Agent uninstallation: stops/removes managed services,
// deletes config/credentials and binaries (including .bak/.prev backups), and prints
// a firewall port cleanup hint without modifying firewall rules.
func Run(opts Options) error {
	logf := opts.Logf
	if logf == nil {
		logf = func(format string, args ...any) {
			fmt.Printf(format+"\n", args...)
		}
	}
	if opts.Reason != "" {
		logf("Moshiro Agent uninstalling: %s", opts.Reason)
	} else {
		logf("Moshiro Agent uninstalling...")
	}

	probePort := opts.ProbePort
	if probePort <= 0 {
		probePort = readProbePort(opts.ConfigPath)
	}
	if probePort <= 0 {
		probePort = 19400
	}

	// Order matters for zero-residue self-uninstall:
	// 1) Remove credentials/config + temp files first (never kill ourselves before wiping secrets).
	// 2) Remove binaries + .bak/.prev + interrupted staging files (.moshiro-agent.new.*).
	// 3) Disable/remove systemd unit, reset-failed, and daemon-reload (and stop on active uninstall).
	if strings.TrimSpace(opts.ConfigPath) != "" {
		cfgPath := strings.TrimSpace(opts.ConfigPath)
		for _, p := range []string{cfgPath, cfgPath + ".tmp"} {
			if err := os.Remove(p); err == nil {
				logf("Removed config: %s", p)
			} else if !os.IsNotExist(err) {
				logf("Warning: failed to remove %s: %v", p, err)
			}
		}
		dir := filepath.Dir(cfgPath)
		if matches, err := filepath.Glob(filepath.Join(dir, "agent.json.tmp.*")); err == nil {
			for _, m := range matches {
				if err := os.Remove(m); err == nil {
					logf("Removed temp config: %s", m)
				}
			}
		}
		if dir != "." && dir != "/" && strings.Contains(strings.ToLower(filepath.Base(dir)), "moshiro") {
			if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
				if err := os.Remove(dir); err == nil {
					logf("Removed empty config directory: %s", dir)
				}
			}
		}
	}

	if !opts.InContainer {
		binPath := strings.TrimSpace(opts.BinaryPath)
		if binPath == "" {
			if exe, err := os.Executable(); err == nil {
				binPath = exe
			}
		}
		if binPath != "" {
			removeBinaries(binPath, logf)
		}
		if !opts.SkipService {
			removeManagedService(opts.IsSelf, logf)
		}
	} else {
		logf("Container mode detected; skipping binary and systemd removal.")
	}

	logf("Note: if you manually opened firewall ports for peer probing, remember to close %d/tcp and %d/udp.", probePort, probePort)
	logf("Moshiro Agent uninstall complete.")
	return nil
}
