package updater

import (
	"os"
	"os/exec"
	"time"
)

// ScheduleRestart waits briefly so in-flight HTTP responses flush, then invokes
// shutdown (if provided) and either exits for managed supervisors or spawns the
// newly replaced binary directly on Windows, Linux, and macOS.
func ScheduleRestart(binaryPath, runtimeMode string, shutdown func()) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		if shutdown != nil {
			shutdown()
		}
		if runtimeMode != "managed" {
			cmd := exec.Command(binaryPath, os.Args[1:]...)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			_ = cmd.Start()
		}
		os.Exit(0)
	}()
}
