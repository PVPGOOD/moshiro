package update

import (
	"strconv"
	"strings"
)

// State represents a lifecycle stage in the update state machine.
type State string

const (
	StateIdle        State = "idle"
	StateAvailable   State = "available"
	StatePending     State = "pending"
	StateDownloading State = "downloading"
	StateApplying    State = "applying"
	StateRunning     State = "running"
	StateSucceeded   State = "succeeded"
	StateFailed      State = "failed"
	StateHealthy     State = "healthy"
	StatePaused      State = "paused"
	StateCancelled   State = "cancelled"
	StateRollingBack State = "rolling_back"
)

var allowedTransitions = map[State]map[State]bool{
	StateIdle:        {StateAvailable: true, StateHealthy: true, StateApplying: true, StateRollingBack: true, StateFailed: true},
	StateHealthy:     {StateAvailable: true, StateIdle: true, StateApplying: true, StateRollingBack: true, StateFailed: true},
	StateAvailable:   {StatePending: true, StateDownloading: true, StateApplying: true, StateIdle: true, StateHealthy: true, StateFailed: true, StateCancelled: true},
	StatePending:     {StateDownloading: true, StateApplying: true, StatePaused: true, StateCancelled: true, StateFailed: true, StateAvailable: true},
	StateDownloading: {StatePending: true, StateApplying: true, StatePaused: true, StateCancelled: true, StateFailed: true},
	StatePaused:      {StateDownloading: true, StateApplying: true, StateCancelled: true, StateAvailable: true, StateFailed: true},
	StateCancelled:   {StateAvailable: true, StateDownloading: true, StateApplying: true, StateRollingBack: true, StateHealthy: true, StateIdle: true, StateFailed: true},
	StateApplying:    {StateDownloading: true, StateRunning: true, StateSucceeded: true, StateFailed: true, StateCancelled: true, StateRollingBack: true, StateHealthy: true},
	StateRunning:     {StateSucceeded: true, StateHealthy: true, StateFailed: true, StateRollingBack: true},
	StateSucceeded:   {StateHealthy: true, StateAvailable: true, StateRollingBack: true, StateApplying: true},
	StateFailed:      {StateAvailable: true, StatePending: true, StateDownloading: true, StateApplying: true, StateIdle: true, StateRollingBack: true, StateHealthy: true, StateCancelled: true},
	StateRollingBack: {StateSucceeded: true, StateHealthy: true, StateFailed: true, StateCancelled: true, StateAvailable: true},
}

// CanTransition checks whether moving from one update state to another is valid.
func CanTransition(from, to State) bool {
	if from == to {
		return true
	}
	return allowedTransitions[from][to]
}

// IsActive reports whether an update or rollback operation is currently running.
func (s State) IsActive() bool {
	return s == StateDownloading || s == StateApplying || s == StateRollingBack
}

// IsTerminal reports whether the state represents a settled non-active outcome.
func (s State) IsTerminal() bool {
	return s == StateSucceeded || s == StateFailed || s == StateCancelled || s == StateHealthy || s == StateIdle
}

var stateLabels = map[State]string{
	StateIdle:        "已最新",
	StateHealthy:     "健康",
	StateAvailable:   "有更新",
	StatePending:     "待更新",
	StateDownloading: "下载中",
	StateApplying:    "更新中",
	StateRunning:     "运行中",
	StateSucceeded:   "成功",
	StateFailed:      "失败",
	StatePaused:      "已暂停",
	StateCancelled:   "已取消",
	StateRollingBack: "回滚中",
}

// Label returns the canonical display label for the update state.
func (s State) Label() string {
	if label, ok := stateLabels[s]; ok {
		return label
	}
	return string(s)
}

// ChangelogCategory defines a canonical changelog heading label and semantic tone.
type ChangelogCategory struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Tone  string `json:"tone"`
}

// DefaultChangelogCategories returns the single-source changelog category definitions.
func DefaultChangelogCategories() []ChangelogCategory {
	return []ChangelogCategory{
		{Code: "added", Label: "新增", Tone: "success"},
		{Code: "changed", Label: "优化", Tone: "info"},
		{Code: "fixed", Label: "修复", Tone: "warning"},
		{Code: "security", Label: "安全", Tone: "warning"},
		{Code: "removed", Label: "移除", Tone: "danger"},
	}
}

// UpdateScope classifies whether a release updates binaries/containers or web assets only.
const (
	ScopeFull = "full"
	ScopeWeb  = "web"
)

// Container image pull policies (direct vs mirror fallback).
const (
	ContainerPullAuto      = "auto"
	ContainerPullMirror    = "mirror"
	ContainerPullDirect    = "direct"
	DefaultContainerMirror = "docker.qwq.lu"
)

// PolicyOption defines a canonical selectable code/label pair.
type PolicyOption struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// ContainerPullPolicyLabel returns the canonical display label for a container pull policy.
func ContainerPullPolicyLabel(policy string) string {
	switch policy {
	case ContainerPullMirror:
		return "镜像优先 + 直连兜底"
	case ContainerPullDirect:
		return "仅直连官方源"
	default:
		return "直连优先 + 镜像兜底"
	}
}

// DefaultContainerPullPolicyOptions returns the single-source container pull policy options.
func DefaultContainerPullPolicyOptions() []PolicyOption {
	return []PolicyOption{
		{Code: ContainerPullAuto, Label: ContainerPullPolicyLabel(ContainerPullAuto)},
		{Code: ContainerPullMirror, Label: ContainerPullPolicyLabel(ContainerPullMirror)},
		{Code: ContainerPullDirect, Label: ContainerPullPolicyLabel(ContainerPullDirect)},
	}
}

// ScopeLabel returns the canonical Chinese label for an update scope.
func ScopeLabel(scope string) string {
	switch scope {
	case ScopeWeb:
		return "前端热更新"
	case ScopeFull:
		return "全量更新"
	default:
		return ""
	}
}

// Snapshot is the structured update status exposed to admins and agents.
type Snapshot struct {
	AutomaticUpdateLabel       string              `json:"automatic_update_label"`
	State                      State               `json:"state"`
	StateLabel                 string              `json:"state_label"`
	CurrentVersion             string              `json:"current_version"`
	WebVersion                 string              `json:"web_version,omitempty"`
	TargetVersion              string              `json:"target_version,omitempty"`
	PreviousVersion            string              `json:"previous_version,omitempty"`
	UpdateScope                string              `json:"update_scope,omitempty"`
	UpdateScopeLabel           string              `json:"update_scope_label,omitempty"`
	ReleaseURL                 string              `json:"release_url,omitempty"`
	ReleaseNotes               string              `json:"release_notes,omitempty"`
	PreviousReleaseNotes       string              `json:"previous_release_notes,omitempty"`
	ChangelogCategories        []ChangelogCategory `json:"changelog_categories,omitempty"`
	AssetName                  string              `json:"asset_name,omitempty"`
	HasBackup                  bool                `json:"has_backup"`
	AgentsPaused               bool                `json:"agents_paused"`
	Progress                   int                 `json:"progress"`
	DownloadedBytes            int64               `json:"downloaded_bytes,omitempty"`
	TotalBytes                 int64               `json:"total_bytes,omitempty"`
	Message                    string              `json:"message,omitempty"`
	TriggerMode                string              `json:"trigger_mode,omitempty"`
	ContainerPullPolicy        string              `json:"container_pull_policy,omitempty"`
	ContainerPullPolicyLabel   string              `json:"container_pull_policy_label,omitempty"`
	ContainerPullPolicyOptions []PolicyOption      `json:"container_pull_policy_options,omitempty"`
	ContainerMirror            string              `json:"container_mirror,omitempty"`
	AgentGithubMirror          string              `json:"agent_github_mirror"`
	GithubMirror               string              `json:"github_mirror"`
	DeadlineAt                 string              `json:"deadline_at,omitempty"`
	HasLogs                    bool                `json:"has_logs,omitempty"`
	CheckedAt                  string              `json:"checked_at,omitempty"`
	UpdatedAt                  string              `json:"updated_at,omitempty"`
}

// Advisory is broadcast by Backend so connected Agents can independently
// decide whether they should update.
type Advisory struct {
	TargetVersion string `json:"target_version"`
	ReleaseURL    string `json:"release_url,omitempty"`
	ChecksumURL   string `json:"checksum_url,omitempty"`
	PublishedAt   string `json:"published_at,omitempty"`
	Paused        bool   `json:"paused,omitempty"`
}

// NeedsUpdate reports whether an agent running currentVersion should update to TargetVersion.
func (a Advisory) NeedsUpdate(currentVersion string) bool {
	if a.Paused || a.TargetVersion == "" {
		return false
	}
	return CompareVersions(a.TargetVersion, currentVersion) > 0
}

// CompareVersions compares two SemVer strings (with optional leading "v").
// Returns 1 if a > b, -1 if a < b, 0 if equal or non-comparable.
func CompareVersions(a, b string) int {
	pa, oka := parseSemver(a)
	pb, okb := parseSemver(b)
	if !oka || !okb {
		return 0
	}
	for i := range 3 {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func parseSemver(raw string) ([3]int, bool) {
	var out [3]int
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if trimmed == "" || trimmed == "dev" {
		return out, false
	}
	if cut, _, found := strings.Cut(trimmed, "-"); found {
		trimmed = cut
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
