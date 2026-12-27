package apikey

const (
	ScopeOverviewRead    = "overview:read"
	ScopeTrafficRead     = "traffic:read"
	ScopeAuditRead       = "audit:read"
	ScopeUpdateRead      = "update:read"
	ScopeUpdateWrite     = "update:write"
	ScopeNotifyRead      = "notify:read"
	ScopeNotifyWrite     = "notify:write"
	ScopeAgentsRead      = "agents:read"
	ScopeAgentsWrite     = "agents:write"
	ScopeTelemetryRead   = "telemetry:read"
	ScopeTelemetryWrite  = "telemetry:write"
	ScopeAccountingRead  = "accounting:read"
	ScopeAccountingWrite = "accounting:write"
	ScopeStorageRead     = "storage:read"
	ScopeStorageWrite    = "storage:write"
	ScopeOpsRead         = "ops:read"
	ScopeOpsPatch        = "ops:patch"
	ScopeShellReboot     = "shell:reboot"
	ScopeShellExec       = "shell:exec"

	PresetReadonly = "readonly"
	PresetAll      = "all"
	PresetCustom   = "custom"
)

type ScopeOption struct {
	Code       string `json:"code"`
	Label      string `json:"label"`
	Group      string `json:"group"`
	GroupLabel string `json:"group_label"`
	ReadOnly   bool   `json:"read_only"`
}

type PresetOption struct {
	Code   string   `json:"code"`
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"`
}

func ScopeOptions() []ScopeOption {
	return []ScopeOption{
		{Code: ScopeOverviewRead, Label: "系统概览与环境", Group: "ops", GroupLabel: "运维观测", ReadOnly: true},
		{Code: ScopeTrafficRead, Label: "流量统计与告警", Group: "ops", GroupLabel: "运维观测", ReadOnly: true},
		{Code: ScopeAuditRead, Label: "审计记录查询", Group: "ops", GroupLabel: "运维观测", ReadOnly: true},
		{Code: ScopeUpdateRead, Label: "查看与检查更新", Group: "update", GroupLabel: "更新与回滚", ReadOnly: true},
		{Code: ScopeUpdateWrite, Label: "执行更新与回滚", Group: "update", GroupLabel: "更新与回滚", ReadOnly: false},
		{Code: ScopeNotifyRead, Label: "查看通知配置", Group: "notify", GroupLabel: "通知渠道", ReadOnly: true},
		{Code: ScopeNotifyWrite, Label: "管理通知与订阅", Group: "notify", GroupLabel: "通知渠道", ReadOnly: false},
		{Code: ScopeAgentsRead, Label: "查看节点、任务与结果", Group: "agents", GroupLabel: "节点与测量", ReadOnly: true},
		{Code: ScopeAgentsWrite, Label: "部署、配置节点与任务", Group: "agents", GroupLabel: "节点与测量", ReadOnly: false},
		{Code: ScopeTelemetryRead, Label: "查看历史指标、频率与进程", Group: "telemetry", GroupLabel: "遥测与进程", ReadOnly: true},
		{Code: ScopeTelemetryWrite, Label: "写入/清理历史与调采集策略", Group: "telemetry", GroupLabel: "遥测与进程", ReadOnly: false},
		{Code: ScopeAccountingRead, Label: "查看自身流量核算与配额", Group: "accounting", GroupLabel: "流量核算", ReadOnly: true},
		{Code: ScopeAccountingWrite, Label: "修改流量配额与重置统计", Group: "accounting", GroupLabel: "流量核算", ReadOnly: false},
		{Code: ScopeStorageRead, Label: "查看磁盘占用与迁移检查", Group: "storage", GroupLabel: "存储与迁移", ReadOnly: true},
		{Code: ScopeStorageWrite, Label: "执行清理、压缩与迁移", Group: "storage", GroupLabel: "存储与迁移", ReadOnly: false},
		{Code: ScopeOpsRead, Label: "节点能力、补丁与审计时间线", Group: "node_ops", GroupLabel: "节点运维与审计", ReadOnly: true},
		{Code: ScopeOpsPatch, Label: "执行受控软件包安全更新", Group: "node_ops", GroupLabel: "节点运维与审计", ReadOnly: false},
		{Code: ScopeShellReboot, Label: "重启节点主机", Group: "node_ops", GroupLabel: "节点运维与审计", ReadOnly: false},
		{Code: ScopeShellExec, Label: "执行任意 Shell 指令（高危）", Group: "node_ops", GroupLabel: "节点运维与审计", ReadOnly: false},
	}
}

func PresetOptions() []PresetOption {
	var readonly, all []string
	for _, s := range ScopeOptions() {
		// Keep high-risk shell scopes opt-in only (excluded from "all" preset unless explicitly checked).
		if s.Code != ScopeShellExec && s.Code != ScopeShellReboot {
			all = append(all, s.Code)
		}
		if s.ReadOnly {
			readonly = append(readonly, s.Code)
		}
	}
	return []PresetOption{
		{Code: PresetReadonly, Label: "只读运维", Scopes: readonly},
		{Code: PresetAll, Label: "全部权限", Scopes: all},
		{Code: PresetCustom, Label: "自定义", Scopes: []string{}},
	}
}

type Key struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Prefix      string   `json:"prefix"`
	Scopes      []string `json:"scopes"`
	Status      string   `json:"status"`
	StatusLabel string   `json:"status_label"`
	StatusTone  string   `json:"status_tone"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
	LastUsedAt  string   `json:"last_used_at,omitempty"`
	CreatedBy   string   `json:"created_by"`
	CreatedAt   string   `json:"created_at"`
	RevokedAt   string   `json:"revoked_at,omitempty"`
}

func (k Key) HasScope(scope string) bool {
	if scope == "" {
		return true
	}
	for _, s := range k.Scopes {
		if s == scope || s == "*" {
			return true
		}
	}
	return false
}

type CreatedKey struct {
	Key       Key    `json:"key"`
	SecretKey string `json:"secret_key"`
}

type ListView struct {
	Items   []Key          `json:"items"`
	Scopes  []ScopeOption  `json:"scopes"`
	Presets []PresetOption `json:"presets"`
}
