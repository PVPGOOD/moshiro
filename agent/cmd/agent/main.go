package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/control"
	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
	"moshiro-agent/internal/uninstall"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "uninstall":
			if len(args) != 1 {
				log.Fatal("用法：moshiro-agent uninstall")
			}
			if err := uninstall.Run(uninstall.Options{Reason: "manual uninstall requested"}); err != nil {
				log.Fatal(err)
			}
			return
		case "enroll":
			if err := exchange(args[1:], os.Stdin, os.Stdout); err != nil {
				log.Fatal(err)
			}
			return
		}
		if isCLISubcommand(args[0]) {
			os.Exit(runCLISubcommand(args[0], args[1:], os.Stdout, os.Stderr))
		}
	}
	var cfg enroll.Config
	flag.StringVar(&cfg.BackendProxy, "backend-proxy", "", "管理连接 HTTP 代理地址")
	flag.StringVar(&cfg.BackendURL, "backend", "", "服务端 HTTP(S) 地址")
	flag.StringVar(&cfg.Credential, "credential", "", "节点长期凭据，可能显示在进程列表中")
	env := flag.Bool("credential-env", false, "从 MOSHIRO_CREDENTIAL 读取节点凭据")
	file := flag.String("credential-file", "", "从受限文件读取节点凭据")
	listen := flag.String("listen", defaultListen(), "本地 API 环回地址")
	flag.StringVar(&cfg.GitHubMirror, "github-mirror", os.Getenv("MOSHIRO_GITHUB_MIRROR"), "首次同步前的 GitHub 镜像前缀，off 关闭")
	update := flag.String("update-api", os.Getenv("MOSHIRO_UPDATE_API"), "更新 API 地址")
	flag.BoolVar(&cfg.AllowOpsPatch, "allow-ops-patch", false, "允许包升级")
	flag.BoolVar(&cfg.AllowShellExec, "allow-shell-exec", false, "允许远程命令")
	flag.BoolVar(&cfg.AllowShellReboot, "allow-shell-reboot", false, "允许受控重启")
	flag.StringVar(&cfg.OpsHelperPath, "ops-helper-path", "", "运维辅助程序路径")
	flag.StringVar(&cfg.OpsHelperSocket, "ops-helper-socket", "", "运维辅助程序套接字")
	packages := flag.String("ops-allowed-packages", "", "允许升级的包名，逗号分隔")
	cfg.AuditCollectEnabled = flag.Bool("audit-collect", true, "采集变更审计")
	service := flag.Bool("service", false, "作为 Windows 系统服务运行")
	userTask := flag.Bool("user-task", false, "作为 Windows 当前用户登录任务运行")
	version := flag.Bool("version", false, "显示版本")
	validate := flag.Bool("check-overrides", false, "校验可执行文件同目录的 moshiro-agent.json")
	check := flag.Bool("check", false, "只检查服务端连通性")
	flag.Parse()
	if *version {
		fmt.Println(buildinfo.Version)
		return
	}
	local, loadErr := localOverrides()
	if loadErr != nil {
		if *validate || *check {
			log.Fatalf("%s 校验失败：%v", overrideName, loadErr)
		}
		log.Printf("忽略 %s，使用服务参数：%v", overrideName, loadErr)
	}
	if *validate {
		if local.present {
			fmt.Println("moshiro-agent.json 校验通过")
		} else {
			fmt.Println("未找到 moshiro-agent.json，使用服务参数")
		}
		return
	}
	if local.proxy != nil {
		cfg.BackendProxy = *local.proxy
	}
	if local.listen != "" {
		*listen = local.listen
	}
	if local.api != "" {
		*update = local.api
	}
	if flag.NArg() != 0 || !validBackend(cfg.BackendURL) {
		log.Fatal("请通过 -backend 指定有效的 HTTP(S) 服务端地址")
	}
	tr, proxyErr := enroll.BackendTransport(cfg.BackendProxy)
	if proxyErr != nil {
		log.Fatal(proxyErr)
	}
	if *check {
		if err := checkBackend(&http.Client{Transport: tr, Timeout: 5 * time.Second}, cfg.BackendURL); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Backend OK")
		return
	}
	for _, p := range strings.Split(*packages, ",") {
		if name := strings.TrimSpace(p); name != "" {
			cfg.OpsAllowedPackages = append(cfg.OpsAllowedPackages, name)
		}
	}
	if *service && *userTask {
		log.Fatal("只能选择一种 Windows 托管方式")
	}
	if *service || *userTask {
		if *env || *file != "" || cfg.Credential != "" {
			log.Fatal("Windows 托管模式从注册表读取凭据")
		}
		var err error
		cfg.Credential, err = serviceCredential(*userTask)
		if err != nil {
			log.Fatal(err)
		}
	}
	cred, err := resolveCredential(cfg.Credential, *env, *file)
	if err != nil {
		log.Fatal(err)
	}
	cfg.Credential = cred
	if *userTask {
		os.Setenv("MOSHIRO_SUPERVISED", "task")
	}
	run := func(ctx context.Context) error {
		return serve(ctx, cfg, *listen, control.Options{UpdateAPIBase: *update, MirrorOverride: local.mirror})
	}
	if *service {
		if err := runService(run); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func validBackend(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func resolveCredential(raw string, env bool, file string) (string, error) {
	if (env && file != "") || (raw != "" && (env || file != "")) {
		return "", fmt.Errorf("只能指定一种凭据来源")
	}
	if env {
		raw = os.Getenv("MOSHIRO_CREDENTIAL")
		os.Unsetenv("MOSHIRO_CREDENTIAL")
	}
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 1025))
		if err != nil || len(data) > 1024 {
			return "", fmt.Errorf("无法读取节点凭据")
		}
		raw = string(data)
	}
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "msa_") || len(raw) != 52 {
		return "", fmt.Errorf("请指定有效的节点凭据")
	}
	if _, err := hex.DecodeString(raw[4:]); err != nil {
		return "", fmt.Errorf("节点凭据格式错误")
	}
	return raw, nil
}

// 安装器从管道读取一次性令牌，标准输出仅供服务管理器接收。
func exchange(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	proxy := fs.String("backend-proxy", "", "认领 HTTP 代理地址")
	backend := fs.String("backend", "", "服务端地址")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || !validBackend(*backend) {
		return fmt.Errorf("请指定有效的 -backend")
	}
	raw, err := io.ReadAll(io.LimitReader(in, 1025))
	token := strings.TrimSpace(string(raw))
	if err != nil || len(raw) > 1024 || !strings.HasPrefix(token, "mst_") {
		return fmt.Errorf("需要从标准输入提供一次性认领令牌")
	}
	tr, err := enroll.BackendTransport(*proxy)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cfg, err := enroll.Run(context.Background(), client, *backend, token, buildinfo.Version, buildinfo.Commit)
	if err != nil {
		return err
	}
	credential, err := resolveCredential(cfg.Credential, false, "")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, credential)
	return err
}

func serve(ctx context.Context, cfg enroll.Config, listen string, opts control.Options) error {
	addr, err := net.ResolveTCPAddr("tcp", listen)
	if err != nil || !addr.IP.IsLoopback() {
		return fmt.Errorf("本地 API 必须监听环回地址")
	}
	ln, err := net.ListenTCP("tcp", addr)
	if err != nil {
		return err
	}
	api := localapi.New(localapi.Snapshot{Version: buildinfo.Version, OS: runtime.GOOS, Arch: runtime.GOARCH}, localapi.ConfigView{})
	srv := &http.Server{Handler: api, ReadHeaderTimeout: 5 * time.Second}
	defer srv.Close()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("本地接口异常: %v", err)
		}
	}()
	control.Run(ctx, cfg, api, opts)
	return nil
}
func checkBackend(client *http.Client, backend string) error {
	endpoint, err := url.JoinPath(backend, "api", "healthz")
	if err != nil {
		return fmt.Errorf("invalid backend URL: %w", err)
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("backend health check: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("backend health check: HTTP %d", response.StatusCode)
	}
	var health struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&health); err != nil {
		return fmt.Errorf("invalid backend health response: %w", err)
	}
	if health.Status != "ok" {
		return fmt.Errorf("backend health status: %q", health.Status)
	}
	return nil
}
