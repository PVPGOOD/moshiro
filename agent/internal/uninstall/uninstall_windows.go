//go:build windows

package uninstall

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func removeUserTask(isSelf bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	name := "MoshiroAgent-" + user.User.Sid.String()
	if !isSelf {
		_ = exec.Command("schtasks.exe", "/End", "/TN", name).Run()
	}
	if err := exec.Command("schtasks.exe", "/Delete", "/TN", name, "/F").Run(); err != nil {
		if exec.Command("schtasks.exe", "/Query", "/TN", name).Run() == nil {
			return err
		}
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, `Software\Moshiro\Agent`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func removeManagedService(binary string, isSelf bool, _ func(string, ...any)) error {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err == nil && strings.EqualFold(binary, filepath.Join(local, "Programs", "Moshiro", "Agent", "moshiro-agent.exe")) {
		return removeUserTask(isSelf)
	}
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	service, err := manager.OpenService("MoshiroAgent")
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	defer service.Close()
	cfg, err := service.Config()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(cfg.BinaryPathName), strings.ToLower(`"`+binary+`" `)) {
		return nil
	}
	if !isSelf {
		if _, err := service.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return err
		}
		for i := 0; i < 50; i++ {
			status, err := service.Query()
			if err != nil {
				return err
			}
			if status.State == svc.Stopped {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\MoshiroAgent\Parameters`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return service.Delete()
}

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
