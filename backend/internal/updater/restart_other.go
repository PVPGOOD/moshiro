//go:build !windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// ScheduleRestart waits briefly so HTTP responses flush, closes resources via
// shutdown, then either exits for managed supervisors or spawns the replaced
// binary in a new session on Unix-like systems, logging startup output to
// restart.log next to the binary.
func ScheduleRestart(binaryPath, runtimeMode string, shutdown func()) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		if shutdown != nil {
			shutdown()
		}
		if runtimeMode != "managed" {
			cmd := exec.Command(binaryPath, os.Args[1:]...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if logFile, err := os.OpenFile(filepath.Join(filepath.Dir(binaryPath), "restart.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				cmd.Stdout = logFile
				cmd.Stderr = logFile
			}
			_ = cmd.Start()
		}
		os.Exit(0)
	}()
}
