//go:build windows

package uninstall

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func removeManagedService(_ bool, _ func(string, ...any)) {}

func removeBinaries(binPath string, logf func(string, ...any)) {
	for _, p := range []string{binPath + ".bak", binPath + ".prev"} {
		if err := os.Remove(p); err == nil {
			logf("Removed backup binary: %s", p)
		}
	}
	if err := os.Remove(binPath); err == nil {
		logf("Removed binary: %s", binPath)
		return
	}
	// Schedule delayed self-removal after process exits on Windows.
	escaped := strings.ReplaceAll(binPath, `"`, `""`)
	cmd := exec.Command("cmd.exe", "/C", fmt.Sprintf(`ping -n 2 127.0.0.1 >nul & del /f /q "%s"`, escaped))
	_ = cmd.Start()
	logf("Scheduled binary removal on exit: %s", binPath)
}
