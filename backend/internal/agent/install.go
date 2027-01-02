package agent

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"moshiro/backend/internal/installcode"
)

func BuildInstallCommands(origin, token, shell, windows string) InstallCommands {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	if !safeOrigin.MatchString(base) || !safeToken.MatchString(token) || !installcode.Valid(shell) || !installcode.Valid(windows) || shell == windows {
		return InstallCommands{}
	}
	return InstallCommands{
		Token:      token,
		ShellCmd:   fmt.Sprintf("curl -fsSL %s/%s | sh", base, shell),
		PowerShell: fmt.Sprintf("irm %s/%s | iex", base, windows),
	}
}

const (
	DefaultDownloadBase = "https://github.com/PVPGOOD/moshiro/releases/latest/download"
	DefaultGitHubMirror = "https://gh.qwq.lu/"
)

func normalizeMirrorPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "none", "off", "false", "0":
		return ""
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		s = "https://" + s
	}
	if !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

func RenderShellScript(origin, token string) string {
	return RenderShellScriptWithMirror(origin, token, DefaultGitHubMirror)
}

//go:embed install.sh.tmpl
var shellInstaller string

//go:embed install.ps1.tmpl
var windowsInstaller string

var safeOrigin = regexp.MustCompile(`^https?://[a-zA-Z0-9._:\[\]-]+(/[a-zA-Z0-9._/-]*)?$`)
var safeToken = regexp.MustCompile(`^mst_[a-zA-Z0-9_-]+$`)

func renderInstaller(template, origin, token, githubMirror string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	mirror := normalizeMirrorPrefix(githubMirror)
	if !safeOrigin.MatchString(base) || !safeToken.MatchString(token) || (mirror != "" && !safeOrigin.MatchString(mirror)) {
		if template == windowsInstaller {
			return "throw '安装地址或令牌无效'\n"
		}
		return "echo '安装地址或令牌无效' >&2; exit 1\n"
	}
	return strings.NewReplacer("@@BACKEND@@", base, "@@TOKEN@@", token, "@@DOWNLOAD@@", DefaultDownloadBase, "@@MIRROR@@", mirror).Replace(template)
}
func RenderShellScriptWithMirror(origin, token, githubMirror string) string {
	return renderInstaller(shellInstaller, origin, token, githubMirror)
}
func RenderPowerShellScript(origin, token string) string {
	return RenderPowerShellScriptWithMirror(origin, token, DefaultGitHubMirror)
}
func RenderPowerShellScriptWithMirror(origin, token, githubMirror string) string {
	return renderInstaller(windowsInstaller, origin, token, githubMirror)
}
