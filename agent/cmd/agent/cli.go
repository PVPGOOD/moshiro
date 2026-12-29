package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
	"moshiro-agent/internal/ops"
)

const defaultListenAddr = "127.0.0.1:19401"

type cliOptions struct {
	configPath string
	listenAddr string
	jsonOut    bool
	noReload   bool
	sshdHost   bool
	args       []string
}

func defaultListen() string {
	if v := strings.TrimSpace(os.Getenv("MOSHIRO_LISTEN")); v != "" {
		return v
	}
	return defaultListenAddr
}

func envDefaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("MOSHIRO_CONFIG")); v != "" {
		return v
	}
	return defaultConfigPath()
}

// parseCLIArgs parses common flags regardless of whether they appear before or after positional args.
func parseCLIArgs(raw []string) (cliOptions, error) {
	opts := cliOptions{
		configPath: envDefaultConfigPath(),
		listenAddr: defaultListen(),
	}
	for i := 0; i < len(raw); i++ {
		arg := raw[i]
		switch {
		case arg == "-json" || arg == "--json":
			opts.jsonOut = true
		case arg == "-no-reload" || arg == "--no-reload":
			opts.noReload = true
		case arg == "-sshd" || arg == "--sshd":
			opts.sshdHost = true
		case arg == "-config" || arg == "--config":
			if i+1 >= len(raw) {
				return opts, fmt.Errorf("flag %s requires a value", arg)
			}
			i++
			opts.configPath = raw[i]
		case strings.HasPrefix(arg, "-config="):
			opts.configPath = strings.TrimPrefix(arg, "-config=")
		case strings.HasPrefix(arg, "--config="):
			opts.configPath = strings.TrimPrefix(arg, "--config=")
		case arg == "-listen" || arg == "--listen":
			if i+1 >= len(raw) {
				return opts, fmt.Errorf("flag %s requires a value", arg)
			}
			i++
			opts.listenAddr = raw[i]
		case strings.HasPrefix(arg, "-listen="):
			opts.listenAddr = strings.TrimPrefix(arg, "-listen=")
		case strings.HasPrefix(arg, "--listen="):
			opts.listenAddr = strings.TrimPrefix(arg, "--listen=")
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("unknown flag: %s", arg)
		default:
			opts.args = append(opts.args, arg)
		}
	}
	return opts, nil
}

func isCLISubcommand(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "health", "healthy", "status", "config", "reload", "ssh", "shell", "ops", "version", "help":
		return true
	default:
		return false
	}
}

func runCLISubcommand(cmd string, rawArgs []string, out, errOut io.Writer) int {
	sub := strings.ToLower(strings.TrimSpace(cmd))
	if sub == "version" {
		_, _ = fmt.Fprintln(out, buildinfo.Version)
		return 0
	}
	if sub == "help" {
		printCLIHelp(out)
		return 0
	}
	opts, err := parseCLIArgs(rawArgs)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "参数错误: %v\n", err)
		return 2
	}
	client := &http.Client{Timeout: 3 * time.Second}

	switch sub {
	case "health", "healthy":
		return runHealthCmd(client, opts, out, errOut)
	case "status":
		return runStatusCmd(client, opts, out, errOut)
	case "config":
		return runConfigCmd(client, opts, out, errOut)
	case "reload":
		return runReloadCmd(client, opts, out, errOut)
	case "ssh", "shell":
		if opts.sshdHost {
			action := "status"
			if len(opts.args) > 0 {
				action = opts.args[0]
			}
			return runHostSSHDCmd(action, out, errOut)
		}
		return runOpsToggleCmd(client, opts, "shell", opts.args, out, errOut)
	case "ops":
		return runOpsCmd(client, opts, out, errOut)
	default:
		printCLIHelp(errOut)
		return 2
	}
}

func printCLIHelp(w io.Writer) {
	_, _ = fmt.Fprint(w, `Moshiro Agent CLI 运维指令

用法:
  moshiro-agent <command> [args] [flags]

常用运维子命令:
  health | healthy            检查运行中的 Agent 健康状态（返回码 0=健康 / 1=异常）
  status                      查看节点运行状态、探测就绪态与本地 Ops 开关
  ssh   [on|off|status]       快速开启/关闭远程 Shell 执行（allow_shell_exec）并自动热重载
                              加 --sshd 可直接启停宿主机 sshd 服务
  shell [on|off|status]       同 ssh，快速开启/关闭 allow_shell_exec 并自动热重载
  ops   [status]              查看全部本地运维开关与执行权限模式
  ops   <patch|reboot|shell|ssh|audit|all> <on|off|status>
                              快速开关对应本地运维权限并自动热重载
  ops   sshd <start|stop|restart|status>
                              （Linux）控制宿主机 ssh/sshd systemd 服务
  config [show|path]          查看脱敏后的本地 agent.json 或配置文件路径
  config get <key>            读取指定配置项
  config set <key> <value>    修改本地运维配置项并自动热重载
  reload                      热重载本地运维配置（不中断 WSS 连接）
  uninstall                   卸载本地 Agent 与系统服务
  version                     输出当前版本号

通用参数:
  -config <path>              指定 agent.json 路径（默认自动探测或读取 MOSHIRO_CONFIG）
  -listen <addr>              本地 API 地址（默认 127.0.0.1:19401 或 MOSHIRO_LISTEN）
  -json                       以 JSON 格式输出
  -no-reload                  修改配置后仅落盘，不触发热重载

示例:
  moshiro-agent health
  moshiro-agent ssh on
  moshiro-agent ssh off
  moshiro-agent ops patch on
  moshiro-agent ops all off
  moshiro-agent reload
`)
}

func localBaseURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = defaultListenAddr
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	return "http://" + addr
}

func fetchLocalJSON(client *http.Client, method, baseURL, path string, dest any) (int, error) {
	req, err := http.NewRequest(method, baseURL+path, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if dest != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, dest); err != nil {
			return resp.StatusCode, fmt.Errorf("decode %s: %w", path, err)
		}
	}
	return resp.StatusCode, nil
}

func detectSystemdState(unit string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return ""
	}
	args := []string{"is-active", unit}
	if os.Geteuid() != 0 {
		args = []string{"--user", "is-active", unit}
	}
	out, _ := exec.Command("systemctl", args...).CombinedOutput()
	state := strings.TrimSpace(string(out))
	if state == "" {
		return ""
	}
	return state
}

func detectHostSSHDState() (unit string, state string) {
	if runtime.GOOS != "linux" {
		return "", ""
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return "", ""
	}
	for _, name := range []string{"ssh.service", "sshd.service"} {
		out, _ := exec.Command("systemctl", "is-active", name).CombinedOutput()
		st := strings.TrimSpace(string(out))
		if st == "active" || st == "activating" || st == "reloading" {
			return name, st
		}
		if st == "inactive" || st == "failed" {
			// Check if unit file actually exists.
			if err := exec.Command("systemctl", "cat", name).Run(); err == nil {
				unit = name
				state = st
			}
		}
	}
	return unit, state
}

func runHealthCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	base := localBaseURL(opts.listenAddr)
	var health map[string]any
	code, err := fetchLocalJSON(client, http.MethodGet, base, "/healthz", &health)
	svcState := detectSystemdState("moshiro-agent.service")
	if err != nil {
		if opts.jsonOut {
			_ = json.NewEncoder(out).Encode(map[string]any{
				"status":  "unreachable",
				"listen":  opts.listenAddr,
				"systemd": svcState,
				"error":   err.Error(),
			})
			return 1
		}
		_, _ = fmt.Fprintf(errOut, "健康状态: 不可达 (%s)\n", opts.listenAddr)
		if svcState != "" {
			_, _ = fmt.Fprintf(errOut, "systemd:  %s\n", svcState)
		}
		_, _ = fmt.Fprintf(errOut, "错误详情: %v\n", err)
		return 1
	}

	var status map[string]any
	_, _ = fetchLocalJSON(client, http.MethodGet, base, "/status", &status)
	ok := code == http.StatusOK && fmt.Sprint(health["status"]) == "ok"

	if opts.jsonOut {
		payload := map[string]any{
			"status":  health["status"],
			"ok":      ok,
			"healthz": health,
			"systemd": svcState,
		}
		if status != nil {
			payload["name"] = status["name"]
			payload["node_id"] = status["node_id"]
			payload["tcp_ready"] = status["tcp_ready"]
			payload["quic_ready"] = status["quic_ready"]
			payload["last_heartbeat_at"] = status["last_heartbeat_at"]
			payload["uptime_sec"] = status["uptime_sec"]
			payload["last_error"] = status["last_error"]
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		if ok {
			return 0
		}
		return 1
	}

	label := "健康 (ok)"
	if !ok {
		label = fmt.Sprintf("异常 (%s)", fmt.Sprint(health["status"]))
	}
	_, _ = fmt.Fprintf(out, "健康状态: %s\n", label)
	if status != nil {
		_, _ = fmt.Fprintf(out, "节点:     %v (id=%v, version=%v)\n", status["name"], status["node_id"], status["version"])
		_, _ = fmt.Fprintf(out, "控制连接: connected=%v  work_state=%v\n", status["connected"], status["work_state"])
		_, _ = fmt.Fprintf(out, "探测端口: %v  probe_ready=%v (tcp=%v, quic=%v)\n", status["probe_port"], status["probe_ready"], status["tcp_ready"], status["quic_ready"])
		if hb := strings.TrimSpace(fmt.Sprint(status["last_heartbeat_at"])); hb != "" && hb != "<nil>" {
			_, _ = fmt.Fprintf(out, "最近心跳: %s\n", hb)
		}
		if le := strings.TrimSpace(fmt.Sprint(status["last_error"])); le != "" && le != "<nil>" {
			_, _ = fmt.Fprintf(out, "最近错误: %s\n", le)
		}
	}
	if svcState != "" {
		_, _ = fmt.Fprintf(out, "systemd:  %s\n", svcState)
	}
	if ok {
		return 0
	}
	return 1
}

func runStatusCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	base := localBaseURL(opts.listenAddr)
	var status map[string]any
	_, statusErr := fetchLocalJSON(client, http.MethodGet, base, "/status", &status)
	var liveCfg localapi.ConfigView
	_, cfgLiveErr := fetchLocalJSON(client, http.MethodGet, base, "/config", &liveCfg)
	diskCfg, diskErr := loadConfig(opts.configPath)
	svcState := detectSystemdState("moshiro-agent.service")
	sshdUnit, sshdState := detectHostSSHDState()

	if opts.jsonOut {
		payload := map[string]any{
			"config_path": opts.configPath,
			"listen":      opts.listenAddr,
			"systemd":     svcState,
			"daemon_up":   statusErr == nil,
		}
		if statusErr == nil {
			payload["runtime"] = status
		} else {
			payload["runtime_error"] = statusErr.Error()
		}
		if cfgLiveErr == nil {
			payload["live_config"] = liveCfg
		}
		if diskErr == nil {
			payload["disk_ops"] = map[string]any{
				"allow_shell_exec":      diskCfg.AllowShellExec,
				"allow_ops_patch":       diskCfg.AllowOpsPatch,
				"allow_shell_reboot":    diskCfg.AllowShellReboot,
				"audit_collect_enabled": auditFlagValue(diskCfg.AuditCollectEnabled),
				"ops_allowed_packages":  diskCfg.OpsAllowedPackages,
			}
		}
		if sshdUnit != "" {
			payload["host_sshd"] = map[string]any{"unit": sshdUnit, "state": sshdState}
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		if statusErr != nil && diskErr != nil {
			return 1
		}
		return 0
	}

	if statusErr == nil {
		_, _ = fmt.Fprintf(out, "节点:       %v (id=%v)\n", status["name"], status["node_id"])
		_, _ = fmt.Fprintf(out, "版本/平台:  %v (%v/%v)\n", status["version"], status["os"], status["arch"])
		_, _ = fmt.Fprintf(out, "运行状态:   connected=%v  work_state=%v  uptime=%vs\n", status["connected"], status["work_state"], status["uptime_sec"])
		_, _ = fmt.Fprintf(out, "探测服务:   port=%v  ready=%v (tcp=%v, quic=%v)\n", status["probe_port"], status["probe_ready"], status["tcp_ready"], status["quic_ready"])
		if v4 := strings.TrimSpace(fmt.Sprint(status["public_ipv4"])); v4 != "" && v4 != "<nil>" {
			_, _ = fmt.Fprintf(out, "公网 IPv4:  %s\n", v4)
		}
		if v6 := strings.TrimSpace(fmt.Sprint(status["public_ipv6"])); v6 != "" && v6 != "<nil>" {
			_, _ = fmt.Fprintf(out, "公网 IPv6:  %s\n", v6)
		}
	} else {
		_, _ = fmt.Fprintf(errOut, "运行状态:   未连接到本地 API (%s: %v)\n", opts.listenAddr, statusErr)
	}
	if svcState != "" {
		_, _ = fmt.Fprintf(out, "systemd:    %s\n", svcState)
	}
	_, _ = fmt.Fprintf(out, "配置文件:   %s\n", opts.configPath)

	if diskErr == nil {
		r := ops.NewRunner(ops.Config{
			AllowOpsPatch:    diskCfg.AllowOpsPatch,
			AllowShellExec:   diskCfg.AllowShellExec,
			AllowShellReboot: diskCfg.AllowShellReboot,
			HelperPath:       diskCfg.OpsHelperPath,
			HelperSocket:     diskCfg.OpsHelperSocket,
			AllowedPackages:  diskCfg.OpsAllowedPackages,
		})
		mode, isRoot, inContainer, helperAvail := r.DetectMode()
		_, _ = fmt.Fprintf(out, "执行模式:   %s (root=%v, container=%v, helper=%v)\n", mode, isRoot, inContainer, helperAvail)
		_, _ = fmt.Fprintf(out, "远程 Shell: %s (allow_shell_exec)\n", onOffText(diskCfg.AllowShellExec))
		_, _ = fmt.Fprintf(out, "包升级运维: %s (allow_ops_patch)\n", onOffText(diskCfg.AllowOpsPatch))
		_, _ = fmt.Fprintf(out, "受控重启:   %s (allow_shell_reboot)\n", onOffText(diskCfg.AllowShellReboot))
		_, _ = fmt.Fprintf(out, "变更审计:   %s (audit_collect_enabled)\n", onOffText(auditFlagValue(diskCfg.AuditCollectEnabled)))
		if cfgLiveErr == nil && (liveCfg.AllowShellExec != diskCfg.AllowShellExec ||
			liveCfg.AllowOpsPatch != diskCfg.AllowOpsPatch ||
			liveCfg.AllowShellReboot != diskCfg.AllowShellReboot ||
			liveCfg.AuditCollectEnabled != auditFlagValue(diskCfg.AuditCollectEnabled)) {
			_, _ = fmt.Fprintln(out, "提示:       磁盘配置与运行中进程不一致，请执行 `moshiro-agent reload` 热重载")
		}
	} else {
		_, _ = fmt.Fprintf(errOut, "配置读取失败: %v\n", diskErr)
	}
	if sshdUnit != "" {
		_, _ = fmt.Fprintf(out, "宿主机 SSH: %s (%s)\n", sshdState, sshdUnit)
	}
	if statusErr != nil && diskErr != nil {
		return 1
	}
	return 0
}

func redactedConfig(cfg enroll.Config) enroll.Config {
	cp := cfg
	if cp.Credential != "" {
		cp.Credential = "***"
	}
	return cp
}

func runConfigCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	action := "show"
	rest := opts.args
	if len(rest) > 0 {
		action = strings.ToLower(strings.TrimSpace(rest[0]))
		rest = rest[1:]
	}

	switch action {
	case "path":
		_, _ = fmt.Fprintln(out, opts.configPath)
		return 0
	case "show":
		cfg, err := loadConfig(opts.configPath)
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "读取配置失败 (%s): %v\n", opts.configPath, err)
			return 1
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(redactedConfig(cfg))
		return 0
	case "get":
		if len(rest) < 1 {
			_, _ = fmt.Fprintln(errOut, "用法: moshiro-agent config get <key>")
			return 2
		}
		cfg, err := loadConfig(opts.configPath)
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "读取配置失败 (%s): %v\n", opts.configPath, err)
			return 1
		}
		val, ok := getConfigKey(cfg, rest[0])
		if !ok {
			_, _ = fmt.Fprintf(errOut, "未知配置项: %s\n", rest[0])
			return 2
		}
		_, _ = fmt.Fprintln(out, val)
		return 0
	case "set":
		if len(rest) < 2 {
			_, _ = fmt.Fprintln(errOut, "用法: moshiro-agent config set <key> <value>")
			return 2
		}
		cfg, err := loadConfig(opts.configPath)
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "读取配置失败 (%s): %v\n", opts.configPath, err)
			return 1
		}
		canonical, summary, err := setConfigKey(&cfg, rest[0], rest[1])
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "设置失败: %v\n", err)
			return 2
		}
		if err := enroll.Save(opts.configPath, cfg); err != nil {
			_, _ = fmt.Fprintf(errOut, "保存配置失败 (%s): %v\n", opts.configPath, err)
			return 1
		}
		reloaded, reloadMsg := maybeReload(client, opts)
		if opts.jsonOut {
			_ = json.NewEncoder(out).Encode(map[string]any{
				"key":        canonical,
				"value":      summary,
				"saved":      opts.configPath,
				"reloaded":   reloaded,
				"reload_msg": reloadMsg,
			})
			return 0
		}
		_, _ = fmt.Fprintf(out, "已更新 %s = %s (%s)\n", canonical, summary, opts.configPath)
		if reloadMsg != "" {
			_, _ = fmt.Fprintln(out, reloadMsg)
		}
		return 0
	default:
		_, _ = fmt.Fprintf(errOut, "未知 config 子命令: %s（支持 show / path / get / set）\n", action)
		return 2
	}
}

func runReloadCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	ok, msg, cfgView := triggerReload(client, opts.listenAddr)
	if opts.jsonOut {
		payload := map[string]any{"reloaded": ok, "message": msg}
		if cfgView != nil {
			payload["config"] = cfgView
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		if ok {
			return 0
		}
		return 1
	}
	if !ok {
		_, _ = fmt.Fprintf(errOut, "热重载失败: %s\n", msg)
		return 1
	}
	_, _ = fmt.Fprintln(out, msg)
	return 0
}

func runOpsCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	if len(opts.args) == 0 || strings.EqualFold(opts.args[0], "status") {
		return printOpsStatus(client, opts, out, errOut)
	}
	target := strings.ToLower(strings.TrimSpace(opts.args[0]))
	rest := opts.args[1:]
	if target == "sshd" {
		action := "status"
		if len(rest) > 0 {
			action = rest[0]
		}
		return runHostSSHDCmd(action, out, errOut)
	}
	return runOpsToggleCmd(client, opts, target, rest, out, errOut)
}

func printOpsStatus(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	cfg, err := loadConfig(opts.configPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "读取配置失败 (%s): %v\n", opts.configPath, err)
		return 1
	}
	r := ops.NewRunner(ops.Config{
		AllowOpsPatch:    cfg.AllowOpsPatch,
		AllowShellExec:   cfg.AllowShellExec,
		AllowShellReboot: cfg.AllowShellReboot,
		HelperPath:       cfg.OpsHelperPath,
		HelperSocket:     cfg.OpsHelperSocket,
		AllowedPackages:  cfg.OpsAllowedPackages,
	})
	mode, isRoot, inContainer, helperAvail := r.DetectMode()
	var liveCfg localapi.ConfigView
	_, liveErr := fetchLocalJSON(client, http.MethodGet, localBaseURL(opts.listenAddr), "/config", &liveCfg)
	sshdUnit, sshdState := detectHostSSHDState()

	if opts.jsonOut {
		payload := map[string]any{
			"config_path":           opts.configPath,
			"execution_mode":        mode,
			"is_root":               isRoot,
			"in_container":          inContainer,
			"helper_available":      helperAvail,
			"allow_shell_exec":      cfg.AllowShellExec,
			"allow_ops_patch":       cfg.AllowOpsPatch,
			"allow_shell_reboot":    cfg.AllowShellReboot,
			"audit_collect_enabled": auditFlagValue(cfg.AuditCollectEnabled),
			"ops_allowed_packages":  cfg.OpsAllowedPackages,
			"daemon_synced":         liveErr == nil && liveCfg.AllowShellExec == cfg.AllowShellExec && liveCfg.AllowOpsPatch == cfg.AllowOpsPatch && liveCfg.AllowShellReboot == cfg.AllowShellReboot,
		}
		if sshdUnit != "" {
			payload["host_sshd"] = map[string]any{"unit": sshdUnit, "state": sshdState}
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return 0
	}

	_, _ = fmt.Fprintf(out, "配置文件:   %s\n", opts.configPath)
	_, _ = fmt.Fprintf(out, "执行模式:   %s (root=%v, helper=%v)\n", mode, isRoot, helperAvail)
	_, _ = fmt.Fprintf(out, "远程 Shell: %s  (allow_shell_exec)\n", onOffText(cfg.AllowShellExec))
	_, _ = fmt.Fprintf(out, "包升级运维: %s  (allow_ops_patch)\n", onOffText(cfg.AllowOpsPatch))
	_, _ = fmt.Fprintf(out, "受控重启:   %s  (allow_shell_reboot)\n", onOffText(cfg.AllowShellReboot))
	_, _ = fmt.Fprintf(out, "变更审计:   %s  (audit_collect_enabled)\n", onOffText(auditFlagValue(cfg.AuditCollectEnabled)))
	if len(cfg.OpsAllowedPackages) > 0 {
		_, _ = fmt.Fprintf(out, "包白名单:   %s\n", strings.Join(cfg.OpsAllowedPackages, ", "))
	}
	if sshdUnit != "" {
		_, _ = fmt.Fprintf(out, "宿主机 SSH: %s (%s)\n", sshdState, sshdUnit)
	}
	if liveErr == nil {
		inSync := liveCfg.AllowShellExec == cfg.AllowShellExec &&
			liveCfg.AllowOpsPatch == cfg.AllowOpsPatch &&
			liveCfg.AllowShellReboot == cfg.AllowShellReboot &&
			liveCfg.AuditCollectEnabled == auditFlagValue(cfg.AuditCollectEnabled)
		if inSync {
			_, _ = fmt.Fprintln(out, "运行同步:   已生效")
		} else {
			_, _ = fmt.Fprintln(out, "运行同步:   待重载（执行 `moshiro-agent reload` 立即生效）")
		}
	}
	return 0
}

func runOpsToggleCmd(client *http.Client, opts cliOptions, target string, args []string, out, errOut io.Writer) int {
	action := "status"
	if len(args) > 0 {
		action = strings.ToLower(strings.TrimSpace(args[0]))
	}
	cfg, err := loadConfig(opts.configPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "读取配置失败 (%s): %v\n", opts.configPath, err)
		return 1
	}

	if action == "status" {
		if target == "all" {
			return printOpsStatus(client, opts, out, errOut)
		}
		label, val, ok := readOpsTarget(cfg, target)
		if !ok {
			_, _ = fmt.Fprintf(errOut, "未知 ops 目标: %s（支持 shell / ssh / patch / reboot / audit / all / sshd）\n", target)
			return 2
		}
		var liveCfg localapi.ConfigView
		_, liveErr := fetchLocalJSON(client, http.MethodGet, localBaseURL(opts.listenAddr), "/config", &liveCfg)
		sshdUnit, sshdState := "", ""
		if target == "shell" || target == "ssh" {
			sshdUnit, sshdState = detectHostSSHDState()
		}
		if opts.jsonOut {
			payload := map[string]any{
				"target":      target,
				"label":       label,
				"enabled":     val,
				"config_path": opts.configPath,
			}
			if liveErr == nil {
				payload["daemon_reachable"] = true
				payload["live_enabled"] = readLiveOpsTarget(liveCfg, target)
			}
			if sshdUnit != "" {
				payload["host_sshd"] = map[string]any{"unit": sshdUnit, "state": sshdState}
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			_ = enc.Encode(payload)
			return 0
		}
		_, _ = fmt.Fprintf(out, "%s: %s\n", label, onOffText(val))
		if liveErr == nil {
			liveVal := readLiveOpsTarget(liveCfg, target)
			if liveVal == val {
				_, _ = fmt.Fprintln(out, "运行进程: 已同步生效")
			} else {
				_, _ = fmt.Fprintf(out, "运行进程: 当前为 %s（执行 `moshiro-agent reload` 立即生效）\n", onOffText(liveVal))
			}
		}
		if sshdUnit != "" {
			_, _ = fmt.Fprintf(out, "宿主机 SSH (%s): %s\n", sshdUnit, sshdState)
		}
		return 0
	}

	enable, ok := parseOnOff(action)
	if !ok {
		_, _ = fmt.Fprintf(errOut, "无效操作: %s（请使用 on / off / status）\n", action)
		return 2
	}

	label, applied := writeOpsTarget(&cfg, target, enable)
	if !applied {
		_, _ = fmt.Fprintf(errOut, "未知 ops 目标: %s（支持 shell / ssh / patch / reboot / audit / all / sshd）\n", target)
		return 2
	}
	if err := enroll.Save(opts.configPath, cfg); err != nil {
		_, _ = fmt.Fprintf(errOut, "保存配置失败 (%s): %v\n", opts.configPath, err)
		return 1
	}

	reloaded, reloadMsg := maybeReload(client, opts)
	if opts.jsonOut {
		_ = json.NewEncoder(out).Encode(map[string]any{
			"target":      target,
			"label":       label,
			"enabled":     enable,
			"config_path": opts.configPath,
			"reloaded":    reloaded,
			"reload_msg":  reloadMsg,
		})
		return 0
	}
	verb := "已关闭"
	if enable {
		verb = "已开启"
	}
	_, _ = fmt.Fprintf(out, "%s %s (%s)\n", verb, label, opts.configPath)
	if reloadMsg != "" {
		_, _ = fmt.Fprintln(out, reloadMsg)
	}
	return 0
}

func runHostSSHDCmd(action string, out, errOut io.Writer) int {
	if runtime.GOOS != "linux" {
		_, _ = fmt.Fprintln(errOut, "宿主机 sshd 服务控制仅支持 Linux systemd 环境")
		return 1
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		_, _ = fmt.Fprintln(errOut, "未检测到 systemctl，无法管理 sshd 服务")
		return 1
	}
	unit, state := detectHostSSHDState()
	if unit == "" {
		unit = "ssh.service"
	}
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "", "status":
		if state == "" {
			state = "unknown"
		}
		_, _ = fmt.Fprintf(out, "宿主机 SSH (%s): %s\n", unit, state)
		if state == "active" {
			return 0
		}
		return 1
	case "on", "start", "enable":
		cmd := exec.Command("systemctl", "start", unit)
		if raw, err := cmd.CombinedOutput(); err != nil {
			_, _ = fmt.Fprintf(errOut, "启动 %s 失败: %s (%v)\n", unit, strings.TrimSpace(string(raw)), err)
			return 1
		}
		_, _ = fmt.Fprintf(out, "已启动宿主机 SSH 服务 (%s)\n", unit)
		return 0
	case "off", "stop", "disable":
		cmd := exec.Command("systemctl", "stop", unit)
		if raw, err := cmd.CombinedOutput(); err != nil {
			_, _ = fmt.Fprintf(errOut, "停止 %s 失败: %s (%v)\n", unit, strings.TrimSpace(string(raw)), err)
			return 1
		}
		_, _ = fmt.Fprintf(out, "已停止宿主机 SSH 服务 (%s)\n", unit)
		return 0
	case "restart", "reload":
		cmd := exec.Command("systemctl", act, unit)
		if raw, err := cmd.CombinedOutput(); err != nil {
			_, _ = fmt.Fprintf(errOut, "%s %s 失败: %s (%v)\n", act, unit, strings.TrimSpace(string(raw)), err)
			return 1
		}
		_, _ = fmt.Fprintf(out, "已执行 %s (%s)\n", act, unit)
		return 0
	default:
		_, _ = fmt.Fprintf(errOut, "未知 sshd 操作: %s（支持 start / stop / restart / status）\n", action)
		return 2
	}
}

func maybeReload(client *http.Client, opts cliOptions) (bool, string) {
	if opts.noReload {
		return false, "已跳过热重载（-no-reload）"
	}
	ok, msg, _ := triggerReload(client, opts.listenAddr)
	if !ok {
		return false, "配置已写入磁盘，但未能自动热重载运行中进程（" + msg + "）；如服务正在运行请手动执行 `moshiro-agent reload` 或重启服务"
	}
	return true, msg
}

func triggerReload(client *http.Client, listenAddr string) (bool, string, *localapi.ConfigView) {
	var resp struct {
		Status string               `json:"status"`
		Error  string               `json:"error"`
		Config *localapi.ConfigView `json:"config"`
	}
	code, err := fetchLocalJSON(client, http.MethodPost, localBaseURL(listenAddr), "/reload", &resp)
	if err == nil && code == http.StatusOK && resp.Status == "reloaded" {
		return true, fmt.Sprintf("已通过本地 API (%s) 热重载生效（未中断 WSS 连接）", listenAddr), resp.Config
	}
	if err == nil && resp.Error != "" {
		return false, resp.Error, nil
	}

	// Fallback on Linux: try systemd reload (sends SIGHUP via ExecReload).
	if runtime.GOOS == "linux" {
		if _, lerr := exec.LookPath("systemctl"); lerr == nil {
			args := []string{"reload", "moshiro-agent.service"}
			if os.Geteuid() != 0 {
				args = []string{"--user", "reload", "moshiro-agent.service"}
			}
			if out, serr := exec.Command("systemctl", args...).CombinedOutput(); serr == nil {
				return true, "已通过 systemctl reload 触发热重载", nil
			} else if msg := strings.TrimSpace(string(out)); msg != "" && err != nil {
				return false, fmt.Sprintf("localapi=%v; systemctl=%s", err, msg), nil
			}
		}
	}
	if err != nil {
		return false, err.Error(), nil
	}
	return false, fmt.Sprintf("HTTP %d", code), nil
}

func auditFlagValue(p *bool) bool {
	if p == nil {
		return true
	}
	return *p
}

func onOffText(v bool) string {
	if v {
		return "已开启 (on)"
	}
	return "已关闭 (off)"
}

func parseOnOff(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "enable", "enabled", "true", "1", "yes":
		return true, true
	case "off", "disable", "disabled", "false", "0", "no":
		return false, true
	default:
		return false, false
	}
}

func readOpsTarget(cfg enroll.Config, target string) (label string, val bool, ok bool) {
	switch target {
	case "shell", "ssh", "allow_shell_exec":
		return "远程 Shell 执行 (allow_shell_exec)", cfg.AllowShellExec, true
	case "patch", "allow_ops_patch":
		return "包升级运维 (allow_ops_patch)", cfg.AllowOpsPatch, true
	case "reboot", "allow_shell_reboot":
		return "受控重启 (allow_shell_reboot)", cfg.AllowShellReboot, true
	case "audit", "audit_collect_enabled":
		return "变更审计采集 (audit_collect_enabled)", auditFlagValue(cfg.AuditCollectEnabled), true
	default:
		return "", false, false
	}
}

func readLiveOpsTarget(cfg localapi.ConfigView, target string) bool {
	switch target {
	case "shell", "ssh", "allow_shell_exec":
		return cfg.AllowShellExec
	case "patch", "allow_ops_patch":
		return cfg.AllowOpsPatch
	case "reboot", "allow_shell_reboot":
		return cfg.AllowShellReboot
	case "audit", "audit_collect_enabled":
		return cfg.AuditCollectEnabled
	default:
		return false
	}
}

func writeOpsTarget(cfg *enroll.Config, target string, enable bool) (label string, ok bool) {
	switch target {
	case "shell", "ssh", "allow_shell_exec":
		cfg.AllowShellExec = enable
		return "远程 Shell 执行 (allow_shell_exec)", true
	case "patch", "allow_ops_patch":
		cfg.AllowOpsPatch = enable
		return "包升级运维 (allow_ops_patch)", true
	case "reboot", "allow_shell_reboot":
		cfg.AllowShellReboot = enable
		return "受控重启 (allow_shell_reboot)", true
	case "audit", "audit_collect_enabled":
		v := enable
		cfg.AuditCollectEnabled = &v
		return "变更审计采集 (audit_collect_enabled)", true
	case "all":
		cfg.AllowShellExec = enable
		cfg.AllowOpsPatch = enable
		cfg.AllowShellReboot = enable
		return "全部远程 Ops 开关 (shell / patch / reboot)", true
	default:
		return "", false
	}
}

func getConfigKey(cfg enroll.Config, key string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "backend_url":
		return cfg.BackendURL, true
	case "node_id":
		return strconv.FormatInt(cfg.NodeID, 10), true
	case "name":
		return cfg.Name, true
	case "credential":
		if cfg.Credential == "" {
			return "", true
		}
		return "***", true
	case "probe_port":
		return strconv.Itoa(cfg.ProbePort), true
	case "protocols":
		return strings.Join(cfg.Protocols, ","), true
	case "allow_shell_exec", "shell", "ssh":
		return strconv.FormatBool(cfg.AllowShellExec), true
	case "allow_ops_patch", "patch":
		return strconv.FormatBool(cfg.AllowOpsPatch), true
	case "allow_shell_reboot", "reboot":
		return strconv.FormatBool(cfg.AllowShellReboot), true
	case "audit_collect_enabled", "audit":
		return strconv.FormatBool(auditFlagValue(cfg.AuditCollectEnabled)), true
	case "ops_helper_path":
		return cfg.OpsHelperPath, true
	case "ops_helper_socket":
		return cfg.OpsHelperSocket, true
	case "ops_allowed_packages":
		return strings.Join(cfg.OpsAllowedPackages, ","), true
	default:
		return "", false
	}
}

func setConfigKey(cfg *enroll.Config, key, rawVal string) (canonical, summary string, err error) {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "allow_shell_exec", "shell", "ssh":
		v, ok := parseOnOff(rawVal)
		if !ok {
			return "", "", errors.New("布尔值请传入 on/off 或 true/false")
		}
		cfg.AllowShellExec = v
		return "allow_shell_exec", strconv.FormatBool(v), nil
	case "allow_ops_patch", "patch":
		v, ok := parseOnOff(rawVal)
		if !ok {
			return "", "", errors.New("布尔值请传入 on/off 或 true/false")
		}
		cfg.AllowOpsPatch = v
		return "allow_ops_patch", strconv.FormatBool(v), nil
	case "allow_shell_reboot", "reboot":
		v, ok := parseOnOff(rawVal)
		if !ok {
			return "", "", errors.New("布尔值请传入 on/off 或 true/false")
		}
		cfg.AllowShellReboot = v
		return "allow_shell_reboot", strconv.FormatBool(v), nil
	case "audit_collect_enabled", "audit":
		v, ok := parseOnOff(rawVal)
		if !ok {
			return "", "", errors.New("布尔值请传入 on/off 或 true/false")
		}
		cfg.AuditCollectEnabled = &v
		return "audit_collect_enabled", strconv.FormatBool(v), nil
	case "ops_helper_path":
		cfg.OpsHelperPath = strings.TrimSpace(rawVal)
		return "ops_helper_path", cfg.OpsHelperPath, nil
	case "ops_helper_socket":
		cfg.OpsHelperSocket = strings.TrimSpace(rawVal)
		return "ops_helper_socket", cfg.OpsHelperSocket, nil
	case "ops_allowed_packages":
		trimmed := strings.TrimSpace(rawVal)
		if trimmed == "" || trimmed == "none" || trimmed == "-" {
			cfg.OpsAllowedPackages = nil
			return "ops_allowed_packages", "[]", nil
		}
		parts := strings.Split(trimmed, ",")
		pkgs := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				pkgs = append(pkgs, s)
			}
		}
		cfg.OpsAllowedPackages = pkgs
		return "ops_allowed_packages", strings.Join(pkgs, ","), nil
	default:
		return "", "", fmt.Errorf("仅支持修改本地运维配置项（allow_shell_exec / allow_ops_patch / allow_shell_reboot / audit_collect_enabled / ops_helper_path / ops_helper_socket / ops_allowed_packages），不支持 %q", key)
	}
}
