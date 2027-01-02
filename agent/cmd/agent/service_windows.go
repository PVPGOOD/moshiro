package main

import (
	"context"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
)

type agentService func(context.Context) error

func runService(run func(context.Context) error) error {
	os.Setenv("MOSHIRO_SUPERVISED", "1")
	return svc.Run("MoshiroAgent", agentService(run))
}

func (run agentService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- current
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- current
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				return false, 0
			}
		}
	}
}

func serviceCredential(userTask bool) (string, error) {
	if userTask {
		key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Moshiro\Agent`, registry.QUERY_VALUE)
		if err != nil {
			return "", err
		}
		defer key.Close()
		data, _, err := key.GetBinaryValue("Credential")
		if err != nil {
			return "", err
		}
		if len(data) == 0 || len(data) > 4096 {
			return "", fmt.Errorf("用户凭据长度无效")
		}
		encrypted := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
		var plain windows.DataBlob
		if err := windows.CryptUnprotectData(&encrypted, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &plain); err != nil {
			return "", err
		}
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(plain.Data)))
		buf := unsafe.Slice(plain.Data, plain.Size)
		defer clear(buf)
		return string(buf), nil
	}

	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\MoshiroAgent\Parameters`, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("Credential")
	return value, err
}
