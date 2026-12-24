package system

import (
	"os"
	"runtime"
	"strings"

	"moshiro/internal/buildinfo"
)

const (
	RuntimeDirect    = "direct"
	RuntimeManaged   = "managed"
	RuntimeContainer = "container"

	EnvDevelopment = "development"
	EnvProduction  = "production"
)

var runtimeLabels = map[string]string{
	RuntimeDirect:    "直接运行",
	RuntimeManaged:   "托管运行",
	RuntimeContainer: "容器运行",
}

var envLabels = map[string]string{
	EnvDevelopment: "开发环境",
	EnvProduction:  "生产环境",
}

type RuntimeInfo struct {
	Mode      string `json:"mode"`
	ModeLabel string `json:"mode_label"`
	Env       string `json:"env"`
	EnvLabel  string `json:"env_label"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Go        string `json:"go"`
	Engine    string `json:"engine,omitempty"`
}

func ModeLabel(mode string) string {
	if label, ok := runtimeLabels[mode]; ok {
		return label
	}
	return mode
}

func EnvLabel(env string) string {
	if label, ok := envLabels[env]; ok {
		return label
	}
	return env
}

func DetectRuntime() RuntimeInfo {
	env := detectEnv()
	info := RuntimeInfo{
		Mode:      RuntimeDirect,
		ModeLabel: ModeLabel(RuntimeDirect),
		Env:       env,
		EnvLabel:  EnvLabel(env),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Go:        runtime.Version(),
	}
	if override := strings.ToLower(strings.TrimSpace(os.Getenv("MOSHIRO_RUNTIME"))); override != "" {
		switch override {
		case RuntimeContainer, RuntimeManaged, RuntimeDirect:
			info.Mode = override
			info.ModeLabel = ModeLabel(override)
			if engine := strings.TrimSpace(os.Getenv("MOSHIRO_ENGINE")); engine != "" {
				info.Engine = engine
			}
			return info
		}
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		info.Mode = RuntimeContainer
		info.ModeLabel = ModeLabel(RuntimeContainer)
		info.Engine = "podman"
		return info
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		info.Mode = RuntimeContainer
		info.ModeLabel = ModeLabel(RuntimeContainer)
		info.Engine = "docker"
		return info
	}
	if os.Getenv("INVOCATION_ID") != "" || os.Getenv("JOURNAL_STREAM") != "" {
		info.Mode = RuntimeManaged
		info.ModeLabel = ModeLabel(RuntimeManaged)
		info.Engine = "systemd"
		return info
	}
	if xpc := os.Getenv("XPC_SERVICE_NAME"); xpc != "" && xpc != "0" {
		info.Mode = RuntimeManaged
		info.ModeLabel = ModeLabel(RuntimeManaged)
		info.Engine = "launchd"
		return info
	}
	if _, err := os.Stat("/etc/openwrt_release"); err == nil {
		if _, err := os.Stat("/sbin/procd"); err == nil {
			info.Mode = RuntimeManaged
			info.ModeLabel = ModeLabel(RuntimeManaged)
			info.Engine = "procd"
			return info
		}
	}
	return info
}

func detectEnv() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MOSHIRO_ENV"))) {
	case "dev", "development":
		return EnvDevelopment
	case "prod", "production":
		return EnvProduction
	}
	if buildinfo.Version == "" || buildinfo.Version == "dev" {
		return EnvDevelopment
	}
	return EnvProduction
}
