//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

// ScheduleRestart waits briefly so HTTP responses flush, closes resources via
// shutdown, then either exits for managed supervisors or spawns the replaced
// binary detached from the current console/pipes on Windows, logging startup
// output to restart.log next to the binary.
func ScheduleRestart(binaryPath, runtimeMode string, shutdown func()) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		if shutdown != nil {
			shutdown()
		}
		if runtimeMode != "managed" {
			cmd := exec.Command(binaryPath, os.Args[1:]...)
			cmd.SysProcAttr = &syscall.SysProcAttr{
				CreationFlags: createNewProcessGroup | detachedProcess,
			}
			if logFile, err := os.OpenFile(filepath.Join(filepath.Dir(binaryPath), "restart.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				cmd.Stdout = logFile
				cmd.Stderr = logFile
			}
			_ = cmd.Start()
		}
		os.Exit(0)
	}()
}
