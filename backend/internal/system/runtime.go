package system

import (
	"os"
	"runtime"
	"strings"
)

const (
	RuntimeDirect    = "direct"
	RuntimeManaged   = "managed"
	RuntimeContainer = "container"
)

type RuntimeInfo struct {
	Mode   string `json:"mode"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Go     string `json:"go"`
	Engine string `json:"engine,omitempty"`
}

func DetectRuntime() RuntimeInfo {
	info := RuntimeInfo{
		Mode: RuntimeDirect,
		OS:   runtime.GOOS,
		Arch: runtime.GOARCH,
		Go:   runtime.Version(),
	}
	if override := strings.ToLower(strings.TrimSpace(os.Getenv("MOSHIRO_RUNTIME"))); override != "" {
		switch override {
		case RuntimeContainer, RuntimeManaged, RuntimeDirect:
			info.Mode = override
			return info
		}
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		info.Mode = RuntimeContainer
		info.Engine = "podman"
		return info
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		info.Mode = RuntimeContainer
		info.Engine = "docker"
		return info
	}
	if os.Getenv("INVOCATION_ID") != "" || os.Getenv("JOURNAL_STREAM") != "" {
		info.Mode = RuntimeManaged
		info.Engine = "systemd"
		return info
	}
	return info
}
