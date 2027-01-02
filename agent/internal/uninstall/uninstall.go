package uninstall

import (
	"fmt"
	"os"
	"strings"
)

type Options struct {
	BinaryPath  string
	ProbePort   int
	Reason      string
	IsSelf      bool
	SkipService bool
	InContainer bool
	Logf        func(format string, args ...any)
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

	if !opts.InContainer {
		binPath := strings.TrimSpace(opts.BinaryPath)
		if binPath == "" {
			if exe, err := os.Executable(); err == nil {
				binPath = exe
			}
		}
		if !opts.SkipService && !opts.IsSelf {
			if err := removeManagedService(binPath, false, logf); err != nil {
				return err
			}
		}
		if binPath != "" {
			removeBinaries(binPath, logf)
		}
		if !opts.SkipService && opts.IsSelf {
			if err := removeManagedService(binPath, true, logf); err != nil {
				return err
			}
		}
	} else {
		logf("Container mode detected; skipping binary and systemd removal.")
	}

	if opts.ProbePort > 0 {
		logf("如曾放行探测端口，请检查 %d/tcp 和 %d/udp。", opts.ProbePort, opts.ProbePort)
	} else {
		logf("如曾放行探测端口，请检查防火墙规则。")
	}
	logf("Moshiro Agent uninstall complete.")
	return nil
}
