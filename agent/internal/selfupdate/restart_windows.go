//go:build windows

package selfupdate

import (
	"os"
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup  = 0x00000200
	detachedProcess        = 0x00000008
	createBreakawayFromJob = 0x01000000
)

func restartDetached(exePath string) error {
	cmd := exec.Command(exePath, os.Args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess | createBreakawayFromJob,
	}
	if err := cmd.Start(); err == nil {
		return nil
	}
	// Fallback when the current Job Object disallows breakaway.
	fallback := exec.Command(exePath, os.Args[1:]...)
	fallback.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess,
	}
	return fallback.Start()
}
