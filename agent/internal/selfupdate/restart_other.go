//go:build !windows

package selfupdate

import (
	"os"
	"os/exec"
	"syscall"
)

func restartDetached(exePath string) error {
	cmd := exec.Command(exePath, os.Args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
