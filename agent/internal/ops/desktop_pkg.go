package ops

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

func desktopManager(pm string) bool { return pm == "brew" || pm == "winget" }

func desktopPath(pm string) string {
	if pm == "brew" && runtime.GOOS == "darwin" {
		for _, bin := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
			if p, e := exec.LookPath(bin); e == nil {
				return p
			}
		}
	}
	if pm == "winget" && runtime.GOOS == "windows" {
		p, _ := exec.LookPath("winget.exe")
		return p
	}
	return ""
}

func desktopPackages(ctx context.Context, res PkgResult, names, allowed []string) PkgResult {
	start := time.Now()
	pm := res.PkgManager
	res.ExitCode = -1
	if res.SecurityOnly {
		res.Error = "此包管理器不支持只安装安全更新"
		return res
	}
	if !res.DryRun && len(names) == 0 {
		res.Error = "请指定要升级的软件包"
		return res
	}
	if pm == "brew" && os.Geteuid() == 0 {
		res.Error = "Homebrew 需要以安装它的普通用户运行"
		return res
	}
	path := desktopPath(pm)
	if path == "" {
		res.Error = "当前账户无法使用包管理器"
		return res
	}
	var env []string
	if pm == "brew" {
		env = append(os.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
	}
	run := func(args ...string) string {
		stdout, stderr, code, e := runCmd(ctx, env, path, args...)
		res.ExitCode = code
		res.OK = e == nil && code == 0
		res.DurationMS = time.Since(start).Milliseconds()
		if e != nil {
			res.Error = e.Error()
		}
		res.StderrTail, _ = TruncateOutput(stderr, 8192)
		return stdout
	}
	if res.DryRun {
		if pm == "brew" {
			out := run(append([]string{"outdated", "--json=v2"}, names...)...)
			if res.OK {
				var data struct {
					Formulae, Casks []struct {
						Name      string
						Installed []string `json:"installed_versions"`
						Current   string   `json:"current_version"`
					}
				}
				if json.Unmarshal([]byte(out), &data) != nil {
					res.OK = false
					res.Error = "无法解析 Homebrew 输出"
					return res
				}
				for _, v := range append(data.Formulae, data.Casks...) {
					res.Updates = append(res.Updates, PkgUpdate{Name: v.Name, From: strings.Join(v.Installed, ", "), To: v.Current})
				}
			}
		} else {
			out := run("list", "--upgrade-available", "--disable-interactivity")
			if res.OK {
				res.Updates = wingetUpdates(out)
			}
		}
		res.Updates = slices.DeleteFunc(res.Updates, func(v PkgUpdate) bool {
			return !ValidatePackageName(v.Name) || len(names) > 0 && !slices.Contains(names, v.Name) || len(allowed) > 0 && !matchesAllowlist(v.Name, v.Name, allowed)
		})
		return res
	}
	for _, name := range names {
		if pm == "brew" {
			run("upgrade", name)
		} else {
			run("upgrade", "--id", name, "--exact", "--silent", "--disable-interactivity")
		}
		if !res.OK {
			break
		}
		res.Upgraded = append(res.Upgraded, PkgUpdate{Name: name})
	}
	return res
}

func wingetUpdates(out string) []PkgUpdate {
	var updates []PkgUpdate
	table := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "----------") {
			table = true
			continue
		}
		if !table {
			continue
		}
		f := strings.Fields(line)
		n := len(f)
		if n < 5 || !ValidatePackageName(f[n-4]) || !strings.Contains(f[n-4], ".") || !ValidatePackageName(f[n-1]) {
			continue
		}
		updates = append(updates, PkgUpdate{Name: f[n-4], From: f[n-3], To: f[n-2]})
	}
	return updates
}
