package enroll

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
)

type Request struct {
	Token   string `json:"token"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Config 仅用于内存中的启动参数和服务端下发的运行配置。
type Config struct {
	GitHubMirror           string   `json:"-"`
	BackendProxy           string   `json:"-"`
	BackendURL             string   `json:"backend_url,omitempty"`
	NodeID                 int64    `json:"node_id"`
	Name                   string   `json:"name"`
	Credential             string   `json:"credential"`
	ConfigVersion          int      `json:"config_version,omitempty"`
	ProbePort              int      `json:"probe_port"`
	Protocols              []string `json:"protocols"`
	HeartbeatSec           int      `json:"heartbeat_sec"`
	TelemetrySampleSec     int      `json:"telemetry_sample_sec,omitempty"`
	TelemetryReportSec     int      `json:"telemetry_report_sec,omitempty"`
	LightReportSec         int      `json:"light_report_sec,omitempty"`
	CPUFreqEnabled         *bool    `json:"cpu_freq_enabled,omitempty"`
	ProcLive               bool     `json:"proc_live"`
	ProcCmd                bool     `json:"proc_cmd"`
	ProcHistory            bool     `json:"proc_history"`
	ProcSampleSec          int      `json:"proc_sample_sec,omitempty"`
	ProcTopK               int      `json:"proc_top_k,omitempty"`
	HealthProbeSec         int      `json:"health_probe_sec,omitempty"`
	MaxBandwidthMB         int      `json:"max_bandwidth_mb"`
	MaxConcurrency         int      `json:"max_concurrency"`
	AutoUpdate             bool     `json:"auto_update"`
	UpdateCheckIntervalMin int      `json:"update_check_interval_min,omitempty"`
	UpdateChannel          string   `json:"update_channel,omitempty"`
	UpdatePinnedVersion    string   `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     string   `json:"update_download_base,omitempty"`
	Paused                 bool     `json:"paused"`
	// Local-only opt-in controls (never overwritten by backend config.sync).
	AllowOpsPatch       bool     `json:"allow_ops_patch,omitempty"`
	AllowShellExec      bool     `json:"allow_shell_exec,omitempty"`
	AllowShellReboot    bool     `json:"allow_shell_reboot,omitempty"`
	OpsHelperPath       string   `json:"ops_helper_path,omitempty"`
	OpsHelperSocket     string   `json:"ops_helper_socket,omitempty"`
	OpsAllowedPackages  []string `json:"ops_allowed_packages,omitempty"`
	AuditCollectEnabled *bool    `json:"audit_collect_enabled,omitempty"`
}

func Run(ctx context.Context, client *http.Client, backendURL, token, version, commit string) (Config, error) {
	base := strings.TrimRight(strings.TrimSpace(backendURL), "/")
	endpoint, err := url.JoinPath(base, "api", "v1", "agent", "enroll")
	if err != nil {
		return Config{}, fmt.Errorf("invalid backend URL: %w", err)
	}
	body, err := json.Marshal(Request{
		Token:   strings.TrimSpace(token),
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Version: version,
		Commit:  commit,
	})
	if err != nil {
		return Config{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Config{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Config{}, fmt.Errorf("enroll request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Config{}, fmt.Errorf("enroll failed: HTTP %d", resp.StatusCode)
	}
	var cfg Config
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode enroll response: %w", err)
	}
	if cfg.Credential == "" {
		return Config{}, fmt.Errorf("enroll response missing credential")
	}
	cfg.BackendURL = base
	return cfg, nil
}

// BackendTransport is private to enrollment, connectivity checks and WSS.
func BackendTransport(raw string) (http.RoundTripper, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("代理格式应为 http://主机:端口")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("代理端口无效")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(u)
	return tr, nil
}
