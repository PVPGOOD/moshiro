package notify

const (
	ProviderGeneric  = "generic"
	ProviderShiroBot = "shirobot"
)

type Option struct {
	Code       string `json:"code"`
	Label      string `json:"label"`
	Group      string `json:"group,omitempty"`
	GroupLabel string `json:"group_label,omitempty"`
}

func ProviderOptions() []Option {
	return []Option{
		{Code: ProviderGeneric, Label: "通用 Webhook"},
		{Code: ProviderShiroBot, Label: "ShiroBot Webhook"},
	}
}

func EventOptions() []Option {
	return []Option{
		{Code: "sensitive_request_blocked", Label: "敏感请求拦截", Group: "audit", GroupLabel: "安全与审计"},
		{Code: "login", Label: "登录成功", Group: "audit", GroupLabel: "安全与审计"},
		{Code: "login_failed", Label: "登录失败", Group: "audit", GroupLabel: "安全与审计"},
		{Code: "registered", Label: "注册成功", Group: "audit", GroupLabel: "安全与审计"},
		{Code: "register_failed", Label: "注册失败", Group: "audit", GroupLabel: "安全与审计"},
		{Code: "member_created", Label: "新增用户", Group: "members", GroupLabel: "成员与权限"},
		{Code: "member_deleted", Label: "删除用户", Group: "members", GroupLabel: "成员与权限"},
		{Code: "role_changed", Label: "变更角色", Group: "members", GroupLabel: "成员与权限"},
		{Code: "password_changed", Label: "修改密码", Group: "members", GroupLabel: "成员与权限"},
		{Code: "update_applied", Label: "执行更新", Group: "system", GroupLabel: "系统与更新"},
		{Code: "update_rolled_back", Label: "回滚版本", Group: "system", GroupLabel: "系统与更新"},
	}
}

type Config struct {
	Enabled   bool     `json:"enabled"`
	Provider  string   `json:"provider"`
	URL       string   `json:"url"`
	Secret    string   `json:"-"`
	HasSecret bool     `json:"has_secret"`
	Events    []string `json:"events"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

type PendingEntry struct {
	Event      string `json:"event"`
	IP         string `json:"ip,omitempty"`
	Target     string `json:"target,omitempty"`
	Suppressed int    `json:"suppressed"`
	Total5m    int    `json:"total_5m"`
	LastSent   string `json:"last_sent"`
}

type ConfigView struct {
	Config
	Providers    []Option       `json:"providers"`
	EventOptions []Option       `json:"event_options"`
	PendingCount int            `json:"pending_count"`
	Pending      []PendingEntry `json:"pending"`
}

type Message struct {
	Event     string `json:"event"`
	Label     string `json:"label"`
	Title     string `json:"title"`
	Text      string `json:"message"`
	Actor     string `json:"actor,omitempty"`
	Target    string `json:"target,omitempty"`
	Detail    string `json:"detail,omitempty"`
	IP        string `json:"ip,omitempty"`
	UA        string `json:"ua,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	AuditURL  string `json:"audit_url,omitempty"`
	CreatedAt string `json:"created_at"`
}

func (c Config) Subscribed(event string) bool {
	if !c.Enabled || c.URL == "" {
		return false
	}
	if event == "test" {
		return true
	}
	for _, ev := range c.Events {
		if ev == event {
			return true
		}
	}
	return false
}
