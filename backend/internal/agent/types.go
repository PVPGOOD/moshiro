package agent

import (
	"slices"
	"strings"

	"moshiro/backend/internal/metrics"
)

const (
	StatePending  = "pending"
	StateOnline   = "online"
	StateDegraded = "degraded"
	StateOffline  = "offline"
	StateUpdating = "updating"
	StateDisabled = "disabled"

	WorkIdle     = "idle"
	WorkProbing  = "probing"
	WorkUpdating = "updating"
	WorkPaused   = "paused"

	ProtocolTCP     = "tcp"
	ProtocolTLS     = "tls"
	ProtocolQUIC    = "quic"
	ProtocolTCPQUIC = "tcp_quic"
	ProtocolTCPTLS  = "tcp_tls"
	ProtocolTLSQUIC = "tls_quic"
	ProtocolAll     = "all"

	IPFamilyAuto = "auto"
	IPFamilyV4   = "ipv4"
	IPFamilyV6   = "ipv6"
	IPFamilyDual = "dual"

	DiagHTTP  = "http"
	DiagDNS   = "dns"
	DiagDoT   = "dot"
	DiagDoH   = "doh"
	DiagPMTU  = "pmtu"
	DiagPing  = "ping"
	DiagTrace = "trace"

	TaskEnabled = "enabled"
	TaskPaused  = "paused"

	ConfigSyncSynced    = "synced"
	ConfigSyncPending   = "pending"
	ConfigSyncError     = "error"
	ConfigSyncUnclaimed = "unclaimed"

	QUICStatusReady    = "ready"
	QUICStatusDegraded = "degraded"
	QUICStatusDisabled = "disabled"
	QUICStatusOffline  = "offline"

	InstallStepPending      = "pending"
	InstallStepPreflight    = "preflight"
	InstallStepDownloading  = "downloading"
	InstallStepInstalling   = "installing"
	InstallStepEnrolling    = "enrolling"
	InstallStepStarting     = "starting"
	InstallStepHealthy      = "healthy"
	InstallStepTimeout      = "timeout"
	InstallStepEnvError     = "env_error"
	InstallStepFailed       = "failed"
	InstallStepRolledBack   = "rolled_back"
	InstallStepUninstalling = "uninstalling"
	InstallStepUninstalled  = "uninstalled"

	UpdateChannelStable = "stable"
	UpdateChannelPinned = "pinned"
)

type Option struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Tone  string `json:"tone,omitempty"`
}

func StateOptions() []Option {
	return []Option{
		{Code: StatePending, Label: "待接入", Tone: "warning"},
		{Code: StateOnline, Label: "在线", Tone: "success"},
		{Code: StateDegraded, Label: "异常", Tone: "warning"},
		{Code: StateOffline, Label: "离线", Tone: "danger"},
		{Code: StateUpdating, Label: "更新中", Tone: "info"},
		{Code: StateDisabled, Label: "已禁用", Tone: "neutral"},
	}
}

func WorkStateOptions() []Option {
	return []Option{
		{Code: WorkIdle, Label: "空闲", Tone: "neutral"},
		{Code: WorkProbing, Label: "测量中", Tone: "info"},
		{Code: WorkUpdating, Label: "更新中", Tone: "warning"},
		{Code: WorkPaused, Label: "已暂停", Tone: "neutral"},
	}
}

func ProtocolOptions() []Option {
	return []Option{
		{Code: ProtocolTCPQUIC, Label: "TCP + QUIC"},
		{Code: ProtocolAll, Label: "TCP + TLS + QUIC"},
		{Code: ProtocolTCPTLS, Label: "TCP + TLS"},
		{Code: ProtocolTLSQUIC, Label: "TLS + QUIC"},
		{Code: ProtocolTCP, Label: "TCP"},
		{Code: ProtocolQUIC, Label: "QUIC"},
		{Code: ProtocolTLS, Label: "TLS"},
	}
}

// TaskProtocols expands a task protocol code into its canonical ordered list of individual protocols.
func TaskProtocols(code string) []string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case ProtocolTCP, "raw-tcp":
		return []string{ProtocolTCP}
	case ProtocolTLS:
		return []string{ProtocolTLS}
	case ProtocolQUIC, "raw-quic":
		return []string{ProtocolQUIC}
	case ProtocolTCPTLS, "tcp+tls":
		return []string{ProtocolTCP, ProtocolTLS}
	case ProtocolTLSQUIC, "tls+quic":
		return []string{ProtocolTLS, ProtocolQUIC}
	case ProtocolAll:
		return []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC}
	case ProtocolTCPQUIC, "both", "":
		return []string{ProtocolTCP, ProtocolQUIC}
	default:
		return []string{ProtocolTCP, ProtocolQUIC}
	}
}

// ParseTaskProtocolInput validates a task protocol string or composite code (e.g. "tcp", "tcp_tls", "tcp+quic", "all").
func ParseTaskProtocolInput(raw string) (string, bool) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case ProtocolTCP, "raw-tcp":
		return ProtocolTCP, true
	case ProtocolTLS:
		return ProtocolTLS, true
	case ProtocolQUIC, "raw-quic":
		return ProtocolQUIC, true
	case ProtocolTCPQUIC, "tcp+quic", "both":
		return ProtocolTCPQUIC, true
	case ProtocolTCPTLS, "tcp+tls":
		return ProtocolTCPTLS, true
	case ProtocolTLSQUIC, "tls+quic":
		return ProtocolTLSQUIC, true
	case ProtocolAll:
		return ProtocolAll, true
	}
	// Also accept comma/plus separated combinations like "tcp,tls" or "quic+tls".
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == ',' || r == '+' || r == ' ' })
	if len(parts) > 1 {
		return EncodeTaskProtocols(parts)
	}
	return "", false
}

// EncodeTaskProtocols converts a list of protocol names (tcp/tls/quic or composite aliases)
// into a canonical task protocol code. Returns ("", false) if empty or containing unknown items.
func EncodeTaskProtocols(protos []string) (string, bool) {
	var hasTCP, hasTLS, hasQUIC bool
	for _, raw := range protos {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case ProtocolTCP, "raw-tcp":
			hasTCP = true
		case ProtocolTLS:
			hasTLS = true
		case ProtocolQUIC, "raw-quic":
			hasQUIC = true
		case ProtocolTCPQUIC, "tcp+quic", "both":
			hasTCP, hasQUIC = true, true
		case ProtocolTCPTLS, "tcp+tls":
			hasTCP, hasTLS = true, true
		case ProtocolTLSQUIC, "tls+quic":
			hasTLS, hasQUIC = true, true
		case ProtocolAll:
			hasTCP, hasTLS, hasQUIC = true, true, true
		default:
			return "", false
		}
	}
	return encodeProtocolFlags(hasTCP, hasTLS, hasQUIC)
}

func encodeProtocolFlags(hasTCP, hasTLS, hasQUIC bool) (string, bool) {
	switch {
	case hasTCP && hasTLS && hasQUIC:
		return ProtocolAll, true
	case hasTCP && hasQUIC:
		return ProtocolTCPQUIC, true
	case hasTCP && hasTLS:
		return ProtocolTCPTLS, true
	case hasTLS && hasQUIC:
		return ProtocolTLSQUIC, true
	case hasTCP:
		return ProtocolTCP, true
	case hasTLS:
		return ProtocolTLS, true
	case hasQUIC:
		return ProtocolQUIC, true
	default:
		return "", false
	}
}

func NodeProtocolOptions() []Option {
	return []Option{
		{Code: ProtocolTCP, Label: "TCP"},
		{Code: ProtocolTLS, Label: "TLS"},
		{Code: ProtocolQUIC, Label: "QUIC"},
	}
}

func IPFamilyOptions() []Option {
	return []Option{
		{Code: IPFamilyAuto, Label: "自动"},
		{Code: IPFamilyV4, Label: "IPv4"},
		{Code: IPFamilyV6, Label: "IPv6"},
		{Code: IPFamilyDual, Label: "IPv4 + IPv6 双栈"},
	}
}

func DiagKindOptions() []Option {
	return []Option{
		{Code: DiagHTTP, Label: "HTTP/HTTPS"},
		{Code: DiagDNS, Label: "DNS"},
		{Code: DiagDoT, Label: "DoT"},
		{Code: DiagDoH, Label: "DoH"},
		{Code: DiagPMTU, Label: "PMTU / QUIC 1200B"},
		{Code: DiagPing, Label: "Ping"},
		{Code: DiagTrace, Label: "Trace 路由追踪"},
	}
}

func UpdateChannelOptions() []Option {
	return []Option{
		{Code: UpdateChannelStable, Label: "最新正式版"},
		{Code: UpdateChannelPinned, Label: "锁定指定版本"},
	}
}

func ConfigSyncMeta(code string) (label, tone string) {
	switch code {
	case ConfigSyncSynced:
		return "已同步", "success"
	case ConfigSyncPending:
		return "待同步", "warning"
	case ConfigSyncError:
		return "同步异常", "danger"
	default:
		return "未接入", "neutral"
	}
}

func QUICStatusMeta(code string) (label, tone string) {
	switch code {
	case QUICStatusReady:
		return "QUIC 就绪", "success"
	case QUICStatusDegraded:
		return "QUIC 异常", "warning"
	case QUICStatusDisabled:
		return "未启用", "neutral"
	default:
		return "离线", "danger"
	}
}

func diagKindLabel(code string) string {
	for _, opt := range DiagKindOptions() {
		if opt.Code == code {
			return opt.Label
		}
	}
	return code
}

func InstallStepMeta(code string) (label, tone string) {
	switch code {
	case "", InstallStepPending:
		return "待执行", "warning"
	case InstallStepPreflight:
		return "检查环境", "info"
	case InstallStepDownloading:
		return "下载校验", "info"
	case InstallStepInstalling:
		return "安装替换", "info"
	case InstallStepEnrolling:
		return "认领配置", "info"
	case InstallStepStarting:
		return "启动自检", "info"
	case InstallStepHealthy:
		return "已就绪", "success"
	case InstallStepTimeout:
		return "安装超时", "warning"
	case InstallStepEnvError:
		return "环境异常", "danger"
	case InstallStepRolledBack:
		return "已回滚", "warning"
	case InstallStepFailed:
		return "安装失败", "danger"
	case InstallStepUninstalling:
		return "卸载中", "warning"
	case InstallStepUninstalled:
		return "已卸载", "neutral"
	default:
		return code, "neutral"
	}
}

func IsActiveInstallStep(code string) bool {
	switch code {
	case InstallStepPending, InstallStepPreflight, InstallStepDownloading, InstallStepInstalling, InstallStepEnrolling, InstallStepStarting:
		return true
	default:
		return false
	}
}

func UpdateStateMeta(code string) (label, tone string) {
	switch code {
	case "", "idle":
		return "未更新", "neutral"
	case "checking":
		return "检查更新中", "info"
	case "downloading":
		return "下载中", "info"
	case "applying":
		return "安装重启中", "warning"
	case "up_to_date":
		return "已是最新", "success"
	case "succeeded":
		return "已更新", "success"
	case "failed":
		return "更新失败", "danger"
	default:
		return code, "neutral"
	}
}

func stateMeta(code string) (label, tone string) {
	for _, opt := range StateOptions() {
		if opt.Code == code {
			return opt.Label, opt.Tone
		}
	}
	return code, "neutral"
}

func workStateMeta(code string) (label, tone string) {
	for _, opt := range WorkStateOptions() {
		if opt.Code == code {
			return opt.Label, opt.Tone
		}
	}
	return code, "neutral"
}

func protocolLabel(code string) string {
	for _, opt := range ProtocolOptions() {
		if opt.Code == code {
			return opt.Label
		}
	}
	return code
}

// TelemetryTick is a compact 1-second telemetry point batched over heartbeats.
type TelemetryTick struct {
	TS               int64   `json:"ts"`
	CPUPercent       float64 `json:"cpu"`
	CPUUserPct       float64 `json:"cpu_user,omitempty"`
	CPUSysPct        float64 `json:"cpu_sys,omitempty"`
	CPUSoftIRQPct    float64 `json:"cpu_softirq,omitempty"`
	CPUIOWaitPct     float64 `json:"cpu_iowait,omitempty"`
	CPUStealPct      float64 `json:"cpu_steal,omitempty"`
	CPUFreqMHz       float64 `json:"cpu_freq_mhz,omitempty"`
	MemPercent       float64 `json:"mem"`
	DiskPercent      float64 `json:"disk"`
	ProcessCount     int     `json:"proc,omitempty"`
	NetRxBytesPerSec uint64  `json:"rx"`
	NetTxBytesPerSec uint64  `json:"tx"`
	// Lightweight /proc health signals sampled every tick + carried-forward micro-bench values.
	PSICPUSome10   float64 `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10   float64 `json:"psi_mem_some10,omitempty"`
	PSIMemFull10   float64 `json:"psi_mem_full10,omitempty"`
	PSIIOSome10    float64 `json:"psi_io_some10,omitempty"`
	PSIIOFull10    float64 `json:"psi_io_full10,omitempty"`
	MemSwapPct     float64 `json:"mem_swap_pct,omitempty"`
	DiskReadBps    uint64  `json:"disk_read_bps,omitempty"`
	DiskWriteBps   uint64  `json:"disk_write_bps,omitempty"`
	DiskReadIOPS   float64 `json:"disk_read_iops,omitempty"`
	DiskWriteIOPS  float64 `json:"disk_write_iops,omitempty"`
	DiskAwaitMS    float64 `json:"disk_await_ms,omitempty"`
	DiskUtilPct    float64 `json:"disk_util_pct,omitempty"`
	CPUSchedP99    float64 `json:"cpu_sched_p99_us,omitempty"`
	MemLatNS       float64 `json:"mem_lat_ns,omitempty"`
	DiskReadLatMS  float64 `json:"disk_read_lat_ms,omitempty"`
	DiskWriteLatMS float64 `json:"disk_write_lat_ms,omitempty"`
	DiskFsyncMS    float64 `json:"disk_fsync_ms,omitempty"`
	OversellScore  int     `json:"oversell_score,omitempty"`
}

// PublicTelemetryTick is the field-filtered 1-second tick streamed to visitors over SSE.
type PublicTelemetryTick struct {
	TS            int64    `json:"ts"`
	CPU           *float64 `json:"cpu,omitempty"`
	Mem           *float64 `json:"mem,omitempty"`
	Disk          *float64 `json:"disk,omitempty"`
	Proc          *int     `json:"proc,omitempty"`
	Rx            *uint64  `json:"rx,omitempty"`
	Tx            *uint64  `json:"tx,omitempty"`
	CPUStealPct   *float64 `json:"cpu_steal_pct,omitempty"`
	CPUSchedP99   *float64 `json:"cpu_sched_p99_us,omitempty"`
	MemLatNS      *float64 `json:"mem_lat_ns,omitempty"`
	DiskAwaitMS   *float64 `json:"disk_await_ms,omitempty"`
	DiskUtilPct   *float64 `json:"disk_util_pct,omitempty"`
	DiskFsyncMS   *float64 `json:"disk_fsync_ms,omitempty"`
	OversellScore *int     `json:"oversell_score,omitempty"`
}

// Telemetry holds host and agent runtime resource metrics reported on heartbeat.
type Telemetry struct {
	CPUCores         int             `json:"cpu_cores"`
	CPUPercent       float64         `json:"cpu_percent"`
	CPUFreqMHz       float64         `json:"cpu_freq_mhz,omitempty"`
	Load1            float64         `json:"load1,omitempty"`
	MemTotalBytes    uint64          `json:"mem_total_bytes"`
	MemUsedBytes     uint64          `json:"mem_used_bytes"`
	MemPercent       float64         `json:"mem_percent"`
	DiskTotalBytes   uint64          `json:"disk_total_bytes"`
	DiskUsedBytes    uint64          `json:"disk_used_bytes"`
	DiskPercent      float64         `json:"disk_percent"`
	DiskPath         string          `json:"disk_path,omitempty"`
	ProcessCount     int             `json:"process_count"`
	HostUptimeSec    uint64          `json:"host_uptime_sec"`
	HostBootTime     string          `json:"host_boot_time,omitempty"`
	OSName           string          `json:"os_name,omitempty"`
	NetRxBytesPerSec uint64          `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec uint64          `json:"net_tx_bytes_per_sec"`
	NetRxTotalBytes  uint64          `json:"net_rx_total_bytes,omitempty"`
	NetTxTotalBytes  uint64          `json:"net_tx_total_bytes,omitempty"`
	AgentPID         int             `json:"agent_pid,omitempty"`
	AgentRSSBytes    uint64          `json:"agent_rss_bytes,omitempty"`
	AgentGoroutines  int             `json:"agent_goroutines,omitempty"`
	AgentUptimeSec   uint64          `json:"agent_uptime_sec,omitempty"`
	HasIPv4          bool            `json:"has_ipv4,omitempty"`
	HasIPv6          bool            `json:"has_ipv6,omitempty"`
	PublicIPv4       string          `json:"public_ipv4,omitempty"`
	PublicIPv6       string          `json:"public_ipv6,omitempty"`
	CollectedAt      string          `json:"collected_at,omitempty"`
	RecentTicks      []TelemetryTick `json:"recent_ticks,omitempty"`
	Health           *HostHealth     `json:"health,omitempty"`
}

// HostHealth mirrors agent telemetry.HostHealth plus backend-computed oversell assessment.
type HostHealth struct {
	Capabilities  []string `json:"capabilities,omitempty"`
	TCPCount      *uint64  `json:"tcp_established,omitempty"`
	Temperature   *float64 `json:"cpu_temp_c,omitempty"`
	Queue         *uint64  `json:"processor_queue,omitempty"`
	Commit        *float64 `json:"commit_pct,omitempty"`
	Pressure      uint32   `json:"memory_pressure,omitempty"`
	PressureLabel string   `json:"memory_pressure_label,omitempty"`

	VirtLabel         string   `json:"virt_label,omitempty"`
	OversellSupported bool     `json:"oversell_supported,omitempty"`
	VirtType          string   `json:"virt_type,omitempty"`
	CPUModel          string   `json:"cpu_model,omitempty"`
	CPUBaseMHz        float64  `json:"cpu_base_mhz,omitempty"`
	CPUStealPct       float64  `json:"cpu_steal_pct,omitempty"`
	CPUIOWaitPct      float64  `json:"cpu_iowait_pct,omitempty"`
	CPUSchedJitter    float64  `json:"cpu_sched_jitter_us,omitempty"`
	CPUSchedP99       float64  `json:"cpu_sched_p99_us,omitempty"`
	PSICPUSome10      float64  `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10      float64  `json:"psi_mem_some10,omitempty"`
	PSIMemFull10      float64  `json:"psi_mem_full10,omitempty"`
	PSIIOSome10       float64  `json:"psi_io_some10,omitempty"`
	PSIIOFull10       float64  `json:"psi_io_full10,omitempty"`
	MemLatNS          float64  `json:"mem_lat_ns,omitempty"`
	MemSwapTotal      uint64   `json:"mem_swap_total_bytes,omitempty"`
	MemSwapUsed       uint64   `json:"mem_swap_used_bytes,omitempty"`
	MemSwapPct        float64  `json:"mem_swap_pct,omitempty"`
	MemPgMajFaultPS   float64  `json:"mem_pgmajfault_ps,omitempty"`
	MemSwapInPS       float64  `json:"mem_swap_in_ps,omitempty"`
	MemSwapOutPS      float64  `json:"mem_swap_out_ps,omitempty"`
	DiskReadBps       uint64   `json:"disk_read_bps,omitempty"`
	DiskWriteBps      uint64   `json:"disk_write_bps,omitempty"`
	DiskReadIOPS      float64  `json:"disk_read_iops,omitempty"`
	DiskWriteIOPS     float64  `json:"disk_write_iops,omitempty"`
	DiskAwaitMS       float64  `json:"disk_await_ms,omitempty"`
	DiskUtilPct       float64  `json:"disk_util_pct,omitempty"`
	DiskReadLatMS     float64  `json:"disk_read_lat_ms,omitempty"`
	DiskWriteLatMS    float64  `json:"disk_write_lat_ms,omitempty"`
	DiskFsyncMS       float64  `json:"disk_fsync_ms,omitempty"`
	BenchAt           string   `json:"bench_at,omitempty"`
	OversellScore     int      `json:"oversell_score"`
	OversellLevel     string   `json:"oversell_level,omitempty"`
	OversellLabel     string   `json:"oversell_label,omitempty"`
	OversellTone      string   `json:"oversell_tone,omitempty"`
	OversellReasons   []string `json:"oversell_reasons,omitempty"`
}

func (h *HostHealth) ToSample(nodeID, ts int64) metrics.HealthSample {
	if h == nil {
		return metrics.HealthSample{}
	}
	return metrics.HealthSample{
		NodeID:          nodeID,
		TS:              ts,
		CPUStealPct:     h.CPUStealPct,
		CPUIOWaitPct:    h.CPUIOWaitPct,
		CPUSchedJitter:  h.CPUSchedJitter,
		CPUSchedP99:     h.CPUSchedP99,
		PSICPUSome10:    h.PSICPUSome10,
		PSIMemSome10:    h.PSIMemSome10,
		PSIMemFull10:    h.PSIMemFull10,
		PSIIOSome10:     h.PSIIOSome10,
		PSIIOFull10:     h.PSIIOFull10,
		MemLatNS:        h.MemLatNS,
		MemSwapPct:      h.MemSwapPct,
		MemPgMajFaultPS: h.MemPgMajFaultPS,
		MemSwapInPS:     h.MemSwapInPS,
		MemSwapOutPS:    h.MemSwapOutPS,
		DiskReadBps:     h.DiskReadBps,
		DiskWriteBps:    h.DiskWriteBps,
		DiskReadIOPS:    h.DiskReadIOPS,
		DiskWriteIOPS:   h.DiskWriteIOPS,
		DiskAwaitMS:     h.DiskAwaitMS,
		DiskUtilPct:     h.DiskUtilPct,
		DiskReadLatMS:   h.DiskReadLatMS,
		DiskWriteLatMS:  h.DiskWriteLatMS,
		DiskFsyncMS:     h.DiskFsyncMS,
	}
}

func (h *HostHealth) describeHost() {
	h.PressureLabel = map[uint32]string{1: "正常", 2: "警告", 4: "严重"}[h.Pressure]
	h.OversellSupported = false
	switch h.VirtType {
	case "baremetal":
		h.VirtLabel = "物理机"
	case "kvm", "vmware", "virtualbox", "hyperv", "xen", "vm":
		h.VirtLabel = "虚拟机"
		h.OversellSupported = len(h.Capabilities) == 0 || slices.Contains(h.Capabilities, "steal")
	case "lxc", "docker", "openvz", "container":
		h.VirtLabel = "容器"
	default:
		h.VirtLabel = "主机"
	}
	if !h.OversellSupported {
		h.OversellScore = 0
		h.OversellLevel, h.OversellLabel, h.OversellTone = "", "", ""
		h.OversellReasons = nil
	}
}

func (h *HostHealth) evaluate(sample metrics.HealthSample) metrics.OversellAssessment {
	if h != nil {
		h.describeHost()
		if h.OversellSupported {
			return metrics.EvaluateOversell(sample)
		}
	}
	return metrics.OversellAssessment{}
}

func (h *HostHealth) ApplyOversell(ev metrics.OversellAssessment) {
	if h == nil {
		return
	}
	h.describeHost()
	if !h.OversellSupported {
		return
	}
	h.OversellScore = ev.Score
	h.OversellLevel = ev.Level
	h.OversellLabel = ev.Label
	h.OversellTone = ev.Tone
	h.OversellReasons = ev.Reasons
}

// HostSnapshot bundles real-time telemetry, oversell assessment, and Top-K processes from an online Agent.
type HostSnapshot struct {
	TS        int64                `json:"ts"`
	Telemetry Telemetry            `json:"telemetry"`
	Processes metrics.ProcSnapshot `json:"processes"`
}

// QUICHealthSummary aggregates recent 24h QUIC / HTTP/3 probe and PMTU observations for a node.
type QUICHealthSummary struct {
	Runs           int     `json:"runs"`
	SuccessRate    float64 `json:"success_rate"`
	AvgHandshakeMS float64 `json:"avg_handshake_ms,omitempty"`
	AvgRTTMS       float64 `json:"avg_rtt_ms,omitempty"`
	AvgLossRate    float64 `json:"avg_loss_rate,omitempty"`
	PMTU1200OK     *bool   `json:"pmtu_1200_ok,omitempty"`
	LastErrorKind  string  `json:"last_error_kind,omitempty"`
	LastProbeAt    string  `json:"last_probe_at,omitempty"`
}

// DisplayTelemetryFields controls which host telemetry items are exposed on the public visitor page.
type DisplayTelemetryFields struct {
	System  bool `json:"system"`
	CPU     bool `json:"cpu"`
	Memory  bool `json:"memory"`
	Disk    bool `json:"disk"`
	Network bool `json:"network"`
	Process bool `json:"process"`
	Uptime  bool `json:"uptime"`
	Health  bool `json:"health"`
}

func DefaultDisplayTelemetryFields() DisplayTelemetryFields {
	return DisplayTelemetryFields{
		System:  true,
		CPU:     true,
		Memory:  true,
		Disk:    true,
		Network: true,
		Process: false,
		Uptime:  true,
		Health:  true,
	}
}

// PublicTelemetry is the server-filtered telemetry view returned to visitors.
// Disabled fields are nil and omitted from JSON so hidden metrics are never leaked.
type PublicTelemetry struct {
	CPUFreqMHz       float64               `json:"cpu_freq_mhz,omitempty"`
	CPUCores         *int                  `json:"cpu_cores,omitempty"`
	CPUPercent       *float64              `json:"cpu_percent,omitempty"`
	Load1            *float64              `json:"load1,omitempty"`
	MemTotalBytes    *uint64               `json:"mem_total_bytes,omitempty"`
	MemUsedBytes     *uint64               `json:"mem_used_bytes,omitempty"`
	MemPercent       *float64              `json:"mem_percent,omitempty"`
	DiskTotalBytes   *uint64               `json:"disk_total_bytes,omitempty"`
	DiskUsedBytes    *uint64               `json:"disk_used_bytes,omitempty"`
	DiskPercent      *float64              `json:"disk_percent,omitempty"`
	NetRxBytesPerSec *uint64               `json:"net_rx_bytes_per_sec,omitempty"`
	NetTxBytesPerSec *uint64               `json:"net_tx_bytes_per_sec,omitempty"`
	NetRxTotalBytes  *uint64               `json:"net_rx_total_bytes,omitempty"`
	NetTxTotalBytes  *uint64               `json:"net_tx_total_bytes,omitempty"`
	ProcessCount     *int                  `json:"process_count,omitempty"`
	AgentRSSBytes    *uint64               `json:"agent_rss_bytes,omitempty"`
	AgentGoroutines  *int                  `json:"agent_goroutines,omitempty"`
	HostUptimeSec    *uint64               `json:"host_uptime_sec,omitempty"`
	HostBootTime     string                `json:"host_boot_time,omitempty"`
	AgentUptimeSec   *uint64               `json:"agent_uptime_sec,omitempty"`
	CollectedAt      string                `json:"collected_at,omitempty"`
	RecentTicks      []PublicTelemetryTick `json:"recent_ticks,omitempty"`
	Health           *HostHealth           `json:"health,omitempty"`
}

func FilterPublicTelemetry(t *Telemetry, fields DisplayTelemetryFields) *PublicTelemetry {
	if t == nil {
		return nil
	}
	if !fields.CPU && !fields.Memory && !fields.Disk && !fields.Network && !fields.Process && !fields.Uptime && !fields.Health {
		return nil
	}
	out := &PublicTelemetry{CollectedAt: t.CollectedAt}
	if fields.Health && t.Health != nil {
		h := *t.Health
		if !fields.Network {
			h.TCPCount = nil
		}
		if !fields.CPU {
			h.Temperature = nil
			h.Queue = nil
		}
		if !fields.Memory {
			h.Commit = nil
			h.Pressure = 0
		}
		h.describeHost()
		out.Health = &h
	}
	if fields.CPU {
		cores := t.CPUCores
		pct := t.CPUPercent
		out.CPUFreqMHz = t.CPUFreqMHz
		out.CPUCores = &cores
		out.CPUPercent = &pct
		if t.Load1 > 0 {
			l1 := t.Load1
			out.Load1 = &l1
		}
	}
	if fields.Memory && t.MemTotalBytes > 0 {
		tot := t.MemTotalBytes
		used := t.MemUsedBytes
		pct := t.MemPercent
		out.MemTotalBytes = &tot
		out.MemUsedBytes = &used
		out.MemPercent = &pct
	}
	if fields.Disk && t.DiskTotalBytes > 0 {
		tot := t.DiskTotalBytes
		used := t.DiskUsedBytes
		pct := t.DiskPercent
		out.DiskTotalBytes = &tot
		out.DiskUsedBytes = &used
		out.DiskPercent = &pct
	}
	if fields.Network {
		rx := t.NetRxBytesPerSec
		tx := t.NetTxBytesPerSec
		out.NetRxBytesPerSec = &rx
		out.NetTxBytesPerSec = &tx
		if t.NetRxTotalBytes > 0 {
			rt := t.NetRxTotalBytes
			out.NetRxTotalBytes = &rt
		}
		if t.NetTxTotalBytes > 0 {
			tt := t.NetTxTotalBytes
			out.NetTxTotalBytes = &tt
		}
	}
	if fields.Process {
		procs := t.ProcessCount
		out.ProcessCount = &procs
		if t.AgentRSSBytes > 0 {
			rss := t.AgentRSSBytes
			out.AgentRSSBytes = &rss
		}
		if t.AgentGoroutines > 0 {
			g := t.AgentGoroutines
			out.AgentGoroutines = &g
		}
	}
	if fields.Uptime {
		if t.HostUptimeSec > 0 {
			u := t.HostUptimeSec
			out.HostUptimeSec = &u
		}
		if t.HostBootTime != "" {
			out.HostBootTime = t.HostBootTime
		}
		if t.AgentUptimeSec > 0 {
			au := t.AgentUptimeSec
			out.AgentUptimeSec = &au
		}
	}
	if len(t.RecentTicks) > 0 {
		ticks := make([]PublicTelemetryTick, 0, len(t.RecentTicks))
		for _, tk := range t.RecentTicks {
			if tk.TS <= 0 {
				continue
			}
			pt := PublicTelemetryTick{TS: tk.TS}
			if fields.CPU {
				v := tk.CPUPercent
				pt.CPU = &v
			}
			if fields.Memory {
				v := tk.MemPercent
				pt.Mem = &v
			}
			if fields.Disk {
				v := tk.DiskPercent
				pt.Disk = &v
			}
			if fields.Process {
				v := tk.ProcessCount
				pt.Proc = &v
			}
			if fields.Network {
				rx, tx := tk.NetRxBytesPerSec, tk.NetTxBytesPerSec
				pt.Rx, pt.Tx = &rx, &tx
			}
			if fields.Health {
				steal := tk.CPUStealPct
				awaitMS := tk.DiskAwaitMS
				util := tk.DiskUtilPct
				score := tk.OversellScore
				if out.Health == nil || len(out.Health.Capabilities) == 0 || slices.Contains(out.Health.Capabilities, "steal") {
					pt.CPUStealPct = &steal
				}
				if out.Health == nil || len(out.Health.Capabilities) == 0 || slices.Contains(out.Health.Capabilities, "disk_latency") {
					pt.DiskAwaitMS = &awaitMS
					pt.DiskUtilPct = &util
				}
				if out.Health != nil && out.Health.OversellSupported {
					pt.OversellScore = &score
				}
				if tk.CPUSchedP99 > 0 {
					v := tk.CPUSchedP99
					pt.CPUSchedP99 = &v
				}
				if tk.MemLatNS > 0 {
					v := tk.MemLatNS
					pt.MemLatNS = &v
				}
				if tk.DiskFsyncMS > 0 {
					v := tk.DiskFsyncMS
					pt.DiskFsyncMS = &v
				}
			}
			ticks = append(ticks, pt)
		}
		if len(ticks) > 0 {
			out.RecentTicks = ticks
		}
	}
	return out
}

// Node represents a managed Agent node and its runtime configuration.
type Node struct {
	ID                     int64                   `json:"id"`
	Name                   string                  `json:"name"`
	Region                 string                  `json:"region"`
	ProbeHost              string                  `json:"probe_host"`
	ProbeHostV4            string                  `json:"probe_host_v4,omitempty"`
	ProbeHostV6            string                  `json:"probe_host_v6,omitempty"`
	ProbePort              int                     `json:"probe_port"`
	Protocols              []string                `json:"protocols"`
	HeartbeatSec           int                     `json:"heartbeat_sec"`
	TelemetrySampleSec     int                     `json:"telemetry_sample_sec"`
	TelemetryReportSec     int                     `json:"telemetry_report_sec"`
	LightReportSec         int                     `json:"light_report_sec"`
	CPUFreqEnabled         bool                    `json:"cpu_freq_enabled"`
	ProcLive               bool                    `json:"proc_live"`
	ProcCmd                bool                    `json:"proc_cmd"`
	ProcHistory            bool                    `json:"proc_history"`
	ProcSampleSec          int                     `json:"proc_sample_sec"`
	ProcTopK               int                     `json:"proc_top_k"`
	HealthProbeSec         int                     `json:"health_probe_sec"`
	MaxBandwidthMB         int                     `json:"max_bandwidth_mb"`
	MaxConcurrency         int                     `json:"max_concurrency"`
	AutoUpdate             bool                    `json:"auto_update"`
	UpdateCheckIntervalMin int                     `json:"update_check_interval_min"`
	UpdateChannel          string                  `json:"update_channel"`
	UpdatePinnedVersion    string                  `json:"update_pinned_version,omitempty"`
	GitHubMirror           string                  `json:"github_mirror,omitempty"`
	UpdateDownloadBase     string                  `json:"update_download_base,omitempty"`
	Paused                 bool                    `json:"paused"`
	Disabled               bool                    `json:"disabled"`
	Enrolled               bool                    `json:"enrolled"`
	ProbeReady             bool                    `json:"probe_ready"`
	TCPReady               bool                    `json:"tcp_ready"`
	QUICReady              bool                    `json:"quic_ready"`
	QUICALPN               string                  `json:"quic_alpn,omitempty"`
	QUICError              string                  `json:"quic_error,omitempty"`
	QUICStatus             string                  `json:"quic_status"`
	QUICStatusLabel        string                  `json:"quic_status_label"`
	QUICStatusTone         string                  `json:"quic_status_tone"`
	QUICSummary            *QUICHealthSummary      `json:"quic_summary,omitempty"`
	PublicIPv4             string                  `json:"public_ipv4,omitempty"`
	PublicIPv6             string                  `json:"public_ipv6,omitempty"`
	ConfigVersion          int                     `json:"config_version"`
	ConfigAppliedVersion   int                     `json:"config_applied_version"`
	ConfigSyncedAt         string                  `json:"config_synced_at,omitempty"`
	ConfigSyncError        string                  `json:"config_sync_error,omitempty"`
	ConfigSyncState        string                  `json:"config_sync_state"`
	ConfigSyncLabel        string                  `json:"config_sync_label"`
	ConfigSyncTone         string                  `json:"config_sync_tone"`
	State                  string                  `json:"state"`
	StateLabel             string                  `json:"state_label"`
	StateTone              string                  `json:"state_tone"`
	WorkState              string                  `json:"work_state"`
	WorkStateLabel         string                  `json:"work_state_label"`
	WorkStateTone          string                  `json:"work_state_tone"`
	UpdateState            string                  `json:"update_state"`
	UpdateStateLabel       string                  `json:"update_state_label"`
	UpdateStateTone        string                  `json:"update_state_tone"`
	UpdateProgress         int                     `json:"update_progress"`
	UpdateTargetVersion    string                  `json:"update_target_version,omitempty"`
	UpdateMessage          string                  `json:"update_message,omitempty"`
	InstallStep            string                  `json:"install_step,omitempty"`
	InstallStepLabel       string                  `json:"install_step_label,omitempty"`
	InstallStepTone        string                  `json:"install_step_tone,omitempty"`
	InstallProgress        int                     `json:"install_progress,omitempty"`
	InstallMessage         string                  `json:"install_message,omitempty"`
	InstallError           string                  `json:"install_error,omitempty"`
	InstallUpdatedAt       string                  `json:"install_updated_at,omitempty"`
	InstallDeadlineAt      string                  `json:"install_deadline_at,omitempty"`
	TokenPrefix            string                  `json:"token_prefix,omitempty"`
	TokenExpiresAt         string                  `json:"token_expires_at,omitempty"`
	Version                string                  `json:"version,omitempty"`
	Commit                 string                  `json:"commit,omitempty"`
	BuildTime              string                  `json:"build_time,omitempty"`
	GoVersion              string                  `json:"go_version,omitempty"`
	RuntimeMode            string                  `json:"runtime_mode,omitempty"`
	OS                     string                  `json:"os,omitempty"`
	Arch                   string                  `json:"arch,omitempty"`
	Telemetry              *Telemetry              `json:"telemetry,omitempty"`
	DisplayFields          *DisplayTelemetryFields `json:"display_fields,omitempty"`
	LastHeartbeatAt        string                  `json:"last_heartbeat_at,omitempty"`
	LastError              string                  `json:"last_error,omitempty"`
	CreatedAt              string                  `json:"created_at"`
	UpdatedAt              string                  `json:"updated_at"`
}

type NodeListView struct {
	Items                []Node                 `json:"items"`
	StateOptions         []Option               `json:"state_options"`
	WorkStateOptions     []Option               `json:"work_state_options"`
	ProtocolOptions      []Option               `json:"protocol_options"`
	UpdateChannelOptions []Option               `json:"update_channel_options"`
	DisplayDefaults      DisplayTelemetryFields `json:"display_defaults"`
}

// AdminAgentOverviewItem is the compact node runtime summary exposed on the Admin Overview page.
type AdminAgentOverviewItem struct {
	ID                   int64              `json:"id"`
	Name                 string             `json:"name"`
	Region               string             `json:"region"`
	OS                   string             `json:"os,omitempty"`
	Arch                 string             `json:"arch,omitempty"`
	State                string             `json:"state"`
	StateLabel           string             `json:"state_label"`
	StateTone            string             `json:"state_tone"`
	WorkState            string             `json:"work_state"`
	WorkStateLabel       string             `json:"work_state_label"`
	WorkStateTone        string             `json:"work_state_tone"`
	Version              string             `json:"version,omitempty"`
	Commit               string             `json:"commit,omitempty"`
	UpdateMessage        string             `json:"update_message,omitempty"`
	UpdateTargetVersion  string             `json:"update_target_version,omitempty"`
	UpdateAvailable      bool               `json:"update_available"`
	AutoUpdate           bool               `json:"auto_update"`
	UpdateChannel        string             `json:"update_channel"`
	UpdateState          string             `json:"update_state"`
	UpdateStateLabel     string             `json:"update_state_label"`
	UpdateStateTone      string             `json:"update_state_tone"`
	InstallStep          string             `json:"install_step,omitempty"`
	InstallStepLabel     string             `json:"install_step_label,omitempty"`
	InstallStepTone      string             `json:"install_step_tone,omitempty"`
	InstallProgress      int                `json:"install_progress,omitempty"`
	InstallMessage       string             `json:"install_message,omitempty"`
	InstallError         string             `json:"install_error,omitempty"`
	PublicIPv4           string             `json:"public_ipv4,omitempty"`
	PublicIPv6           string             `json:"public_ipv6,omitempty"`
	ProbePort            int                `json:"probe_port"`
	TCPReady             bool               `json:"tcp_ready"`
	QUICReady            bool               `json:"quic_ready"`
	QUICALPN             string             `json:"quic_alpn,omitempty"`
	QUICError            string             `json:"quic_error,omitempty"`
	QUICStatus           string             `json:"quic_status"`
	QUICStatusLabel      string             `json:"quic_status_label"`
	QUICStatusTone       string             `json:"quic_status_tone"`
	QUICSummary          *QUICHealthSummary `json:"quic_summary,omitempty"`
	ConfigVersion        int                `json:"config_version"`
	ConfigAppliedVersion int                `json:"config_applied_version"`
	ConfigSyncState      string             `json:"config_sync_state"`
	ConfigSyncLabel      string             `json:"config_sync_label"`
	ConfigSyncTone       string             `json:"config_sync_tone"`
	ConfigSyncError      string             `json:"config_sync_error,omitempty"`
	LastHeartbeatAt      string             `json:"last_heartbeat_at,omitempty"`
	LastError            string             `json:"last_error,omitempty"`
}

type AdminAgentOverview struct {
	Total            int                      `json:"total"`
	Online           int                      `json:"online"`
	Degraded         int                      `json:"degraded"`
	Offline          int                      `json:"offline"`
	Pending          int                      `json:"pending"`
	QUICReadyCount   int                      `json:"quic_ready_count"`
	DualStackCount   int                      `json:"dual_stack_count"`
	LatestReleaseTag string                   `json:"latest_release_tag,omitempty"`
	Nodes            []AdminAgentOverviewItem `json:"nodes"`
}

// PublicNode is the strictly sanitized view exposed to unauthenticated display visitors.
// It must never include IPs, ports, credentials, tokens, version, or error details.
type PublicNode struct {
	Name            string           `json:"name"`
	Region          string           `json:"region"`
	OS              string           `json:"os,omitempty"`
	OSName          string           `json:"os_name,omitempty"`
	Arch            string           `json:"arch,omitempty"`
	RuntimeMode     string           `json:"runtime_mode,omitempty"`
	State           string           `json:"state"`
	StateLabel      string           `json:"state_label"`
	StateTone       string           `json:"state_tone"`
	WorkState       string           `json:"work_state"`
	WorkStateLabel  string           `json:"work_state_label"`
	WorkStateTone   string           `json:"work_state_tone"`
	Protocols       []string         `json:"protocols"`
	Telemetry       *PublicTelemetry `json:"telemetry,omitempty"`
	LastHeartbeatAt string           `json:"last_heartbeat_at,omitempty"`
}

type PublicSummary struct {
	Total    int `json:"total"`
	Online   int `json:"online"`
	Degraded int `json:"degraded"`
	Offline  int `json:"offline"`
	Pending  int `json:"pending"`
}

type PublicNodeListView struct {
	Summary       PublicSummary          `json:"summary"`
	Items         []PublicNode           `json:"items"`
	StateOptions  []Option               `json:"state_options"`
	DisplayFields DisplayTelemetryFields `json:"display_fields"`
}

type InstallCommands struct {
	Token      string `json:"token"`
	ExpiresAt  string `json:"expires_at"`
	ShellCmd   string `json:"shell_cmd"`
	PowerShell string `json:"powershell_cmd"`
}

type CreatedNode struct {
	Node    Node            `json:"node"`
	Install InstallCommands `json:"install"`
}

type EnrollResult struct {
	BackendURL             string   `json:"backend_url,omitempty"`
	NodeID                 int64    `json:"node_id"`
	Name                   string   `json:"name"`
	Credential             string   `json:"credential"`
	ConfigVersion          int      `json:"config_version"`
	ProbePort              int      `json:"probe_port"`
	Protocols              []string `json:"protocols"`
	HeartbeatSec           int      `json:"heartbeat_sec"`
	TelemetrySampleSec     int      `json:"telemetry_sample_sec"`
	TelemetryReportSec     int      `json:"telemetry_report_sec"`
	LightReportSec         int      `json:"light_report_sec"`
	CPUFreqEnabled         *bool    `json:"cpu_freq_enabled,omitempty"`
	ProcSampleSec          int      `json:"proc_sample_sec,omitempty"`
	ProcTopK               int      `json:"proc_top_k,omitempty"`
	HealthProbeSec         *int     `json:"health_probe_sec,omitempty"`
	MaxBandwidthMB         int      `json:"max_bandwidth_mb"`
	MaxConcurrency         int      `json:"max_concurrency"`
	AutoUpdate             bool     `json:"auto_update"`
	UpdateCheckIntervalMin int      `json:"update_check_interval_min"`
	UpdateChannel          string   `json:"update_channel"`
	UpdatePinnedVersion    string   `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     string   `json:"update_download_base,omitempty"`
	Paused                 bool     `json:"paused"`
}

// PeerGrant authorizes incoming peer probes via config.sync.
type PeerGrant struct {
	TaskID     int64  `json:"task_id"`
	Token      string `json:"token"`
	MaxBytesMB int    `json:"max_bytes_mb"`
}

// ProbeSchedule is pushed to sending Agents via config.sync for autonomous execution.
type ProbeSchedule struct {
	TaskID            int64    `json:"task_id"`
	Direction         string   `json:"direction"`
	SourceAgentID     int64    `json:"source_agent_id"`
	TargetAgentID     int64    `json:"target_agent_id"`
	TargetHost        string   `json:"target_host"`
	TargetHostV4      string   `json:"target_host_v4,omitempty"`
	TargetHostV6      string   `json:"target_host_v6,omitempty"`
	TargetPort        int      `json:"target_port"`
	Protocols         []string `json:"protocols"`
	IPFamily          string   `json:"ip_family,omitempty"`
	Token             string   `json:"token"`
	LightEnabled      bool     `json:"light_enabled"`
	LightIntervalSec  int      `json:"light_interval_sec"`
	LightPayloadBytes int      `json:"light_payload_bytes"`
	BulkEnabled       bool     `json:"bulk_enabled"`
	BulkIntervalSec   int      `json:"bulk_interval_sec"`
	DurationSec       int      `json:"duration_sec"`
	MaxBytesMB        int      `json:"max_bytes_mb"`
	MaxBandwidthMB    int      `json:"max_bandwidth_mb,omitempty"`
}

// ProbeLightSample matches agent/internal/probe.LightSample.
type ProbeLightSample struct {
	TaskID       int64   `json:"task_id"`
	Direction    string  `json:"direction"`
	Protocol     string  `json:"protocol"`
	IPFamily     string  `json:"ip_family"`
	TS           int64   `json:"ts"`
	Seq          uint32  `json:"seq"`
	OK           bool    `json:"ok"`
	RTTMS        float64 `json:"rtt_ms,omitempty"`
	ConnectMS    float64 `json:"connect_ms,omitempty"`
	TLSMS        float64 `json:"tls_ms,omitempty"`
	RetransDelta int64   `json:"retrans_delta,omitempty"`
	ErrorKind    string  `json:"error_kind,omitempty"`
}

// PublicProbeLightTick is the strictly sanitized real-time probe tick streamed over SSE.
type PublicProbeLightTick struct {
	TaskID    int64   `json:"task_id"`
	Direction string  `json:"direction"`
	Protocol  string  `json:"protocol"`
	IPFamily  string  `json:"ip_family"`
	TS        int64   `json:"ts"`
	OK        bool    `json:"ok"`
	RTTMS     float64 `json:"rtt_ms"`
	ConnectMS float64 `json:"connect_ms,omitempty"`
	Retrans   int64   `json:"retrans,omitempty"`
}

// Task represents a dual-track (high-frequency small-packet + periodic bulk) mutual task between two Agents.
type Task struct {
	ID                int64    `json:"id"`
	Name              string   `json:"name"`
	SourceAgentID     int64    `json:"source_agent_id"`
	SourceAgentName   string   `json:"source_agent_name"`
	TargetAgentID     int64    `json:"target_agent_id"`
	TargetAgentName   string   `json:"target_agent_name"`
	Protocol          string   `json:"protocol"`
	ProtocolLabel     string   `json:"protocol_label"`
	Protocols         []string `json:"protocols"`
	IPFamily          string   `json:"ip_family"`
	Bidirectional     bool     `json:"bidirectional"`
	LightEnabled      bool     `json:"light_enabled"`
	LightIntervalSec  int      `json:"light_interval_sec"`
	LightPayloadBytes int      `json:"light_payload_bytes"`
	BulkEnabled       bool     `json:"bulk_enabled"`
	IntervalSec       int      `json:"interval_sec"`
	DurationSec       int      `json:"duration_sec"`
	MaxBytesMB        int      `json:"max_bytes_mb"`
	TaskToken         string   `json:"-"`
	Enabled           bool     `json:"enabled"`
	Status            string   `json:"status"`
	StatusLabel       string   `json:"status_label"`
	StatusTone        string   `json:"status_tone"`
	LastRunAt         string   `json:"last_run_at,omitempty"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
}

type TaskListView struct {
	Items           []Task   `json:"items"`
	ProtocolOptions []Option `json:"protocol_options"`
	IPFamilyOptions []Option `json:"ip_family_options"`
}
