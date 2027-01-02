package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/localapi"
)

const defaultListenAddr = "127.0.0.1:19401"

type cliOptions struct {
	listenAddr string
	jsonOut    bool
	sshdHost   bool
	args       []string
}

func defaultListen() string {
	if v := strings.TrimSpace(os.Getenv("MOSHIRO_LISTEN")); v != "" {
		return v
	}
	return defaultListenAddr
}

// parseCLIArgs parses common flags regardless of whether they appear before or after positional args.
func parseCLIArgs(raw []string) (cliOptions, error) {
	opts := cliOptions{
		listenAddr: defaultListen(),
	}
	if local, err := localOverrides(); err == nil && local.listen != "" {
		opts.listenAddr = local.listen
	}
	for i := 0; i < len(raw); i++ {
		arg := raw[i]
		switch {
		case arg == "-json" || arg == "--json":
			opts.jsonOut = true
		case arg == "-sshd" || arg == "--sshd":
			opts.sshdHost = true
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
	case "health", "healthy", "status", "config", "ssh", "version", "help":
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
	case "ssh":
		if opts.sshdHost {
			action := "status"
			if len(opts.args) > 0 {
				action = opts.args[0]
			}
			return runHostSSHDCmd(action, out, errOut)
		}
		fallthrough
	default:
		printCLIHelp(errOut)
		return 2
	}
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
	if os.Geteuid() != 0 {
		if _, err := exec.Command("systemctl", "--user", "cat", unit).Output(); err == nil {
			out, _ := exec.Command("systemctl", "--user", "is-active", unit).Output()
			return strings.TrimSpace(string(out))
		}
	}
	out, _ := exec.Command("systemctl", "is-active", unit).Output()
	return strings.TrimSpace(string(out))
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
	svcState := detectSystemdState("moshiro-agent.service")
	sshdUnit, sshdState := detectHostSSHDState()

	if opts.jsonOut {
		payload := map[string]any{
			"listen":    opts.listenAddr,
			"systemd":   svcState,
			"daemon_up": statusErr == nil,
		}
		if statusErr == nil {
			payload["runtime"] = status
		} else {
			payload["runtime_error"] = statusErr.Error()
		}
		if cfgLiveErr == nil {
			payload["live_config"] = liveCfg
		}
		if sshdUnit != "" {
			payload["host_sshd"] = map[string]any{"unit": sshdUnit, "state": sshdState}
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		if statusErr != nil {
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

	if sshdUnit != "" {
		_, _ = fmt.Fprintf(out, "宿主机 SSH: %s (%s)\n", sshdState, sshdUnit)
	}
	if statusErr != nil {
		return 1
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

func printCLIHelp(w io.Writer) {
	fmt.Fprintln(w, `moshiro-agent -backend <URL> -credential <节点凭据>
moshiro-agent enroll -backend <URL>    从标准输入读取一次性令牌，仅输出节点凭据
moshiro-agent health | status | config [-listen 地址] [-json]
moshiro-agent ssh -sshd [status|start|stop|restart]
moshiro-agent uninstall | version
使用 -h 查看启动参数，本机权限变更需重启服务。`)
}

func runConfigCmd(client *http.Client, opts cliOptions, out, errOut io.Writer) int {
	if len(opts.args) > 1 || len(opts.args) == 1 && opts.args[0] != "show" {
		fmt.Fprintln(errOut, "配置只读，请在管理端修改任务，或调整本机启动参数后重启")
		return 2
	}
	var cfg localapi.ConfigView
	code, err := fetchLocalJSON(client, http.MethodGet, localBaseURL(opts.listenAddr), "/config", &cfg)
	if err != nil || code != http.StatusOK {
		fmt.Fprintln(errOut, "无法获取运行配置")
		return 1
	}
	enc := json.NewEncoder(out)
	if !opts.jsonOut {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(cfg); err != nil {
		return 1
	}
	return 0
}
