package agent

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

	ProtocolTCP  = "tcp"
	ProtocolQUIC = "quic"
	ProtocolBoth = "both"

	TaskEnabled = "enabled"
	TaskPaused  = "paused"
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
		{Code: ProtocolTCP, Label: "TCP"},
		{Code: ProtocolQUIC, Label: "QUIC"},
		{Code: ProtocolBoth, Label: "TCP + QUIC"},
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

// Node represents a managed Agent node and its runtime configuration.
type Node struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	Region          string   `json:"region"`
	ProbeHost       string   `json:"probe_host"`
	ProbePort       int      `json:"probe_port"`
	Protocols       []string `json:"protocols"`
	HeartbeatSec    int      `json:"heartbeat_sec"`
	MaxBandwidthMB  int      `json:"max_bandwidth_mb"`
	MaxConcurrency  int      `json:"max_concurrency"`
	State           string   `json:"state"`
	StateLabel      string   `json:"state_label"`
	StateTone       string   `json:"state_tone"`
	WorkState       string   `json:"work_state"`
	WorkStateLabel  string   `json:"work_state_label"`
	WorkStateTone   string   `json:"work_state_tone"`
	Paused          bool     `json:"paused"`
	Disabled        bool     `json:"disabled"`
	Enrolled        bool     `json:"enrolled"`
	TokenPrefix     string   `json:"token_prefix,omitempty"`
	TokenExpiresAt  string   `json:"token_expires_at,omitempty"`
	Version         string   `json:"version,omitempty"`
	Commit          string   `json:"commit,omitempty"`
	BuildTime       string   `json:"build_time,omitempty"`
	GoVersion       string   `json:"go_version,omitempty"`
	RuntimeMode     string   `json:"runtime_mode,omitempty"`
	OS              string   `json:"os,omitempty"`
	Arch            string   `json:"arch,omitempty"`
	LastHeartbeatAt string   `json:"last_heartbeat_at,omitempty"`
	LastError       string   `json:"last_error,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

type NodeListView struct {
	Items            []Node   `json:"items"`
	StateOptions     []Option `json:"state_options"`
	WorkStateOptions []Option `json:"work_state_options"`
	ProtocolOptions  []Option `json:"protocol_options"`
}

// PublicNode is the strictly sanitized view exposed to unauthenticated display visitors.
// It must never include IPs, ports, credentials, tokens, OS/arch, version, or error details.
type PublicNode struct {
	Name            string   `json:"name"`
	Region          string   `json:"region"`
	State           string   `json:"state"`
	StateLabel      string   `json:"state_label"`
	StateTone       string   `json:"state_tone"`
	WorkState       string   `json:"work_state"`
	WorkStateLabel  string   `json:"work_state_label"`
	WorkStateTone   string   `json:"work_state_tone"`
	Protocols       []string `json:"protocols"`
	LastHeartbeatAt string   `json:"last_heartbeat_at,omitempty"`
}

type PublicSummary struct {
	Total    int `json:"total"`
	Online   int `json:"online"`
	Degraded int `json:"degraded"`
	Offline  int `json:"offline"`
	Pending  int `json:"pending"`
}

type PublicNodeListView struct {
	Summary      PublicSummary `json:"summary"`
	Items        []PublicNode  `json:"items"`
	StateOptions []Option      `json:"state_options"`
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
	NodeID         int64    `json:"node_id"`
	Name           string   `json:"name"`
	Credential     string   `json:"credential"`
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
	Paused         bool     `json:"paused"`
}

// Task represents a mutual TCP/QUIC measurement schedule between two Agent nodes.
type Task struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	SourceAgentID   int64  `json:"source_agent_id"`
	SourceAgentName string `json:"source_agent_name"`
	TargetAgentID   int64  `json:"target_agent_id"`
	TargetAgentName string `json:"target_agent_name"`
	Protocol        string `json:"protocol"`
	ProtocolLabel   string `json:"protocol_label"`
	Bidirectional   bool   `json:"bidirectional"`
	IntervalSec     int    `json:"interval_sec"`
	DurationSec     int    `json:"duration_sec"`
	MaxBytesMB      int    `json:"max_bytes_mb"`
	Enabled         bool   `json:"enabled"`
	Status          string `json:"status"`
	StatusLabel     string `json:"status_label"`
	StatusTone      string `json:"status_tone"`
	LastRunAt       string `json:"last_run_at,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type TaskListView struct {
	Items           []Task   `json:"items"`
	ProtocolOptions []Option `json:"protocol_options"`
}
