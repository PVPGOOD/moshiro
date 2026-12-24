package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/kardianos/service"
)

type backendProgram struct {
	run  func() error
	stop func()
}

func (p *backendProgram) Start(service.Service) error {
	go func() {
		if err := p.run(); err != nil {
			fatal(err)
		}
	}()
	return nil
}

func (p *backendProgram) Stop(service.Service) error {
	if p.stop != nil {
		p.stop()
	}
	return nil
}

func serviceEngine() string {
	switch runtime.GOOS {
	case "windows":
		return "scm"
	case "darwin":
		return "launchd"
	default:
		return "systemd"
	}
}

func newOSService(args []string, run func() error, stop func()) (service.Service, error) {
	cfg := &service.Config{
		Name:        "moshiro-backend",
		DisplayName: "Moshiro Backend",
		Description: "Moshiro backend control plane and monitoring service",
		Arguments:   args,
		EnvVars: map[string]string{
			"MOSHIRO_RUNTIME": "managed",
			"MOSHIRO_ENGINE":  serviceEngine(),
		},
	}
	if wd, err := os.Getwd(); err == nil {
		cfg.WorkingDirectory = wd
	}
	return service.New(&backendProgram{run: run, stop: stop}, cfg)
}

func handleServiceCommand(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: moshiro-backend service <install|uninstall|start|stop|restart|status> [backend flags...]")
	}
	action := args[0]
	svcArgs := args[1:]
	s, err := newOSService(svcArgs, func() error { return nil }, nil)
	if err != nil {
		return err
	}
	if action == "status" {
		st, err := s.Status()
		if err != nil {
			return err
		}
		switch st {
		case service.StatusRunning:
			fmt.Println("running")
		case service.StatusStopped:
			fmt.Println("stopped")
		default:
			fmt.Println("unknown")
		}
		return nil
	}
	if err := service.Control(s, action); err != nil {
		return err
	}
	fmt.Printf("service %s succeeded\n", action)
	return nil
}
