package ops

// Execution mode constants describe how privileged ops execute on the host.
const (
	ModeDirect       = "direct"
	ModeSudoHelper   = "sudo_helper"
	ModeSocketHelper = "socket_helper"
	ModeUnprivileged = "unprivileged"
)

// Config holds local-only opt-in controls loaded from the agent config file.
// Backend config.sync never modifies these fields.
type Config struct {
	AllowOpsPatch    bool
	AllowShellExec   bool
	AllowShellReboot bool
	HelperPath       string
	HelperSocket     string
	AllowedPackages  []string
}

const (
	DefaultHelperPath   = "/usr/local/sbin/moshiro-ops-helper"
	DefaultHelperSocket = "/run/moshiro-ops/ops.sock"
	DefaultShellTimeout = 30
	MaxShellTimeout     = 300
	MaxOutputBytes      = 64 * 1024
)

type Capabilities struct {
	OS                   string            `json:"os"`
	Arch                 string            `json:"arch"`
	DistroID             string            `json:"distro_id,omitempty"`
	DistroVersion        string            `json:"distro_version,omitempty"`
	PkgManager           string            `json:"pkg_manager"`
	IsRoot               bool              `json:"is_root"`
	InContainer          bool              `json:"in_container"`
	ExecutionMode        string            `json:"execution_mode"`
	HelperAvailable      bool              `json:"helper_available"`
	AllowOpsPatch        bool              `json:"allow_ops_patch"`
	AllowShellExec       bool              `json:"allow_shell_exec"`
	AllowShellReboot     bool              `json:"allow_shell_reboot"`
	AllowedPackages      []string          `json:"allowed_packages,omitempty"`
	RebootRequired       bool              `json:"reboot_required"`
	RebootPackages       []string          `json:"reboot_packages,omitempty"`
	PendingUpdatesCount  int               `json:"pending_updates_count,omitempty"`
	SecurityUpdatesCount int               `json:"security_updates_count,omitempty"`
	KeyPkgVersions       map[string]string `json:"key_pkg_versions,omitempty"`
	Notes                string            `json:"notes,omitempty"`
}

type PkgUpdate struct {
	Name     string `json:"name"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Security bool   `json:"security,omitempty"`
}

type PkgCheckRequest struct {
	RequestID    string   `json:"request_id,omitempty"`
	SecurityOnly bool     `json:"security_only,omitempty"`
	Packages     []string `json:"packages,omitempty"`
	Refresh      *bool    `json:"refresh,omitempty"`
}

type PkgUpgradeRequest struct {
	RequestID    string   `json:"request_id,omitempty"`
	SecurityOnly bool     `json:"security_only,omitempty"`
	Packages     []string `json:"packages,omitempty"`
	DryRun       *bool    `json:"dry_run,omitempty"`
	RestartSSHD  *bool    `json:"restart_sshd,omitempty"`
	TimeoutSec   int      `json:"timeout_sec,omitempty"`
}

type PkgResult struct {
	RequestID      string      `json:"request_id,omitempty"`
	PkgManager     string      `json:"pkg_manager"`
	ExecutionMode  string      `json:"execution_mode"`
	DryRun         bool        `json:"dry_run"`
	SecurityOnly   bool        `json:"security_only,omitempty"`
	OK             bool        `json:"ok"`
	ExitCode       int         `json:"exit_code"`
	DurationMS     int64       `json:"duration_ms"`
	Updates        []PkgUpdate `json:"updates,omitempty"`
	Upgraded       []PkgUpdate `json:"upgraded,omitempty"`
	RebootRequired bool        `json:"reboot_required"`
	RebootPackages []string    `json:"reboot_packages,omitempty"`
	SSHDChecked    bool        `json:"sshd_checked,omitempty"`
	SSHDRestarted  bool        `json:"sshd_restarted,omitempty"`
	StdoutTail     string      `json:"stdout_tail,omitempty"`
	StderrTail     string      `json:"stderr_tail,omitempty"`
	Error          string      `json:"error,omitempty"`
}

type ShellExecRequest struct {
	RequestID      string `json:"request_id,omitempty"`
	Cmd            string `json:"cmd"`
	Cwd            string `json:"cwd,omitempty"`
	TimeoutSec     int    `json:"timeout_sec,omitempty"`
	MaxOutputBytes int    `json:"max_output_bytes,omitempty"`
}

type ShellExecResult struct {
	RequestID     string `json:"request_id,omitempty"`
	ExecutionMode string `json:"execution_mode"`
	OK            bool   `json:"ok"`
	ExitCode      int    `json:"exit_code"`
	DurationMS    int64  `json:"duration_ms"`
	Truncated     bool   `json:"truncated,omitempty"`
	Stdout        string `json:"stdout,omitempty"`
	Stderr        string `json:"stderr,omitempty"`
	Error         string `json:"error,omitempty"`
}

type RebootRequest struct {
	RequestID string `json:"request_id,omitempty"`
	Confirm   bool   `json:"confirm"`
	DelaySec  int    `json:"delay_sec,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type RebootResult struct {
	RequestID     string `json:"request_id,omitempty"`
	ExecutionMode string `json:"execution_mode"`
	OK            bool   `json:"ok"`
	Scheduled     bool   `json:"scheduled"`
	DelaySec      int    `json:"delay_sec"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
}

type HelperRequest struct {
	Action       string   `json:"action"`
	SecurityOnly bool     `json:"security_only,omitempty"`
	DryRun       bool     `json:"dry_run,omitempty"`
	Packages     []string `json:"packages,omitempty"`
	DelaySec     int      `json:"delay_sec,omitempty"`
	TimeoutSec   int      `json:"timeout_sec,omitempty"`
	Refresh      bool     `json:"refresh,omitempty"`
}

type AuthMinute struct {
	TS          int64            `json:"ts"`
	SSHFailed   int              `json:"ssh_failed"`
	SSHAccepted int              `json:"ssh_accepted"`
	SudoCount   int              `json:"sudo_count"`
	TopIPs      map[string]int   `json:"top_ips,omitempty"`
	TopUsers    map[string]int   `json:"top_users,omitempty"`
}

type DriftEvent struct {
	TS      int64  `json:"ts"`
	Kind    string `json:"kind"` // port | service | file_hash
	Subject string `json:"subject"`
	Action  string `json:"action"` // added | removed | changed
	OldVal  string `json:"old_val,omitempty"`
	NewVal  string `json:"new_val,omitempty"`
}

type KernelEvent struct {
	TS       int64  `json:"ts"`
	Kind     string `json:"kind"` // oom_kill | conntrack_full | io_error | fs_ro | segfault | link_state
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type PkgInventory struct {
	TS                   int64             `json:"ts"`
	PkgManager           string            `json:"pkg_manager"`
	DistroID             string            `json:"distro_id,omitempty"`
	DistroVersion        string            `json:"distro_version,omitempty"`
	RebootRequired       bool              `json:"reboot_required"`
	RebootPackages       []string          `json:"reboot_packages,omitempty"`
	PendingSecurityCount int               `json:"pending_security_count"`
	Versions             map[string]string `json:"versions"`
}

type AuditBatch struct {
	AuthMinutes  []AuthMinute  `json:"auth_minutes,omitempty"`
	DriftEvents  []DriftEvent  `json:"drift_events,omitempty"`
	KernelEvents []KernelEvent `json:"kernel_events,omitempty"`
	PkgInventory *PkgInventory `json:"pkg_inventory,omitempty"`
}
