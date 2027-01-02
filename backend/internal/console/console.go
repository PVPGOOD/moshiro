package console

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/alexedwards/scs/v2"
	"golang.org/x/time/rate"
	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/asn"
	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/notify"
	"moshiro/backend/internal/system"
	"moshiro/backend/internal/traffic"
	"moshiro/backend/internal/updater"
	"moshiro/internal/buildinfo"
)

const sessionMember = "member_id"

type Console struct {
	installBudget  *rate.Limiter
	installClients *httpx.RateLimiter
	db             *sql.DB
	dbPath         string
	members        memberDirectory
	audit          auditLog
	system         *system.Service
	updater        *updater.Service
	traffic        *traffic.Store
	notify         *notify.Service
	apikeys        *apikey.Service
	agents         *agent.Service
	agentHub       *agent.Hub
	schedCancel    context.CancelFunc
	mcp            *mcp.Server
	mcpEnabled     atomic.Bool
	sensitiveRules []traffic.SensitiveRule
	sessions       *scs.SessionManager
}

func Open(path string, secureCookies bool) (*Console, error) {
	db, err := openStore(path)
	if err != nil {
		return nil, err
	}
	notifier, err := notify.Open(context.Background(), db)
	if err != nil {
		db.Close()
		return nil, err
	}
	audit := auditLog{
		db: db,
		onRecord: func(ev auditEvent) {
			notifier.DispatchAsync(notify.Message{
				Event:     ev.Action,
				Label:     ev.ActionLabel,
				Title:     ev.ActionLabel,
				Actor:     ev.Actor,
				Target:    ev.Target,
				Detail:    ev.Detail,
				IP:        ev.IP,
				UA:        ev.UA,
				RequestID: ev.RequestID,
			})
		},
	}
	members, err := newMemberDirectory(db, audit)
	if err != nil {
		db.Close()
		return nil, err
	}
	sys, err := system.Open(context.Background(), db, !secureCookies)
	if err != nil {
		db.Close()
		return nil, err
	}
	if st, err := sys.Status(context.Background()); err == nil {
		notifier.SetAdminOrigin(st.AdminOrigin)
	}
	exePath, _ := os.Executable()
	upd := updater.New(updater.Config{
		CurrentVersion: buildinfo.Version,
		RuntimeMode:    system.DetectRuntime().Mode,
		BinaryPath:     exePath,
		DBPath:         path,
	})
	sessions := scs.New()
	sessions.Store = sqliteSessionStore{db}
	sessions.Lifetime = 14 * 24 * time.Hour
	sessions.Cookie.Name = "moshiro_session"
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	sessions.Cookie.Secure = secureCookies
	sessions.Cookie.Persist = false
	agentSvc := agent.New(db)
	c := &Console{
		installBudget:  rate.NewLimiter(rate.Every(2*time.Second), 30),
		installClients: httpx.NewRateLimiter(),
		db:             db, dbPath: path, members: members, audit: audit, system: sys, updater: upd,
		notify: notifier, apikeys: apikey.New(db), agents: agentSvc, sessions: sessions,
	}
	c.agentHub = agent.NewHub(agentSvc, func() bool {
		return c.updater != nil && c.updater.Status().AgentsPaused
	})
	c.agentHub.SetMirrorSource(func() string { return c.updater.AgentGitHubMirror() })
	schedCtx, schedCancel := context.WithCancel(context.Background())
	c.schedCancel = schedCancel
	if os.Getenv("MOSHIRO_DISABLE_ASN") != "1" {
		asnDB := asn.New(filepath.Dir(path), "", slog.Default())
		asnDB.StartBackgroundRefresh(schedCtx, asn.DefaultRefresh)
		c.agentHub.SetASNDB(asnDB)
	}
	go c.agentHub.StartScheduler(schedCtx)
	c.mcpEnabled.Store(true)
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS feature_flags (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	var rawEnabled string
	if err := db.QueryRow(`SELECT value FROM feature_flags WHERE key = 'mcp_enabled'`).Scan(&rawEnabled); err == nil {
		c.mcpEnabled.Store(rawEnabled == "1")
	}
	c.mcp = c.buildMCPServer()
	return c, nil
}

func (c *Console) Close() error {
	if c.schedCancel != nil {
		c.schedCancel()
	}
	if c.agentHub != nil {
		if db := c.agentHub.ASNDB(); db != nil {
			db.Wait()
			db.Close()
		}
	}
	if c.updater != nil {
		c.updater.Close()
	}
	return c.db.Close()
}

func (c *Console) ClaimCode() string { return c.system.ClaimCode() }

func (c *Console) SystemState() string { return c.system.State() }

func (c *Console) OriginGuard(next http.Handler) http.Handler { return c.system.OriginGuard(next) }

func (c *Console) SetTraffic(store *traffic.Store) {
	c.traffic = store
	if store != nil {
		if len(c.sensitiveRules) > 0 {
			store.SetSensitiveRules(c.sensitiveRules)
		}
		store.SetBanObserver(func(ev traffic.IPBan) {
			_ = c.audit.Record(context.Background(), nil, auditEvent{
				Action: "traffic_ip_auto_banned",
				Actor:  "system",
				Target: ev.IP,
				Detail: ev.Reason,
				IP:     ev.IP,
			})
		})
	}
	c.wireTrafficAccounting()
}

func (c *Console) SetMetrics(store *metrics.Store) {
	c.agents.SetMetrics(store)
	if store != nil {
		c.agents.BackfillMetrics(context.Background())
	}
	c.wireTrafficAccounting()
}

func (c *Console) wireTrafficAccounting() {
	if c.traffic == nil || c.agents == nil {
		return
	}
	ms := c.agents.Metrics()
	if ms == nil {
		return
	}
	c.traffic.SetByteObserver(func(ts, reqBytes, respBytes int64) {
		if reqBytes == 0 && respBytes == 0 {
			return
		}
		ms.BufferTraffic(metrics.TrafficDelta{
			NodeID: 0,
			TS:     ts,
			HTTPRx: reqBytes,
			HTTPTx: respBytes,
		})
	})
}

func (c *Console) ConfigureUpdater(webDir, adminWebDir string, onRestart func()) {
	if c.updater != nil {
		c.updater.Close()
	}
	exePath, _ := os.Executable()
	c.updater = updater.New(updater.Config{
		CurrentVersion:  buildinfo.Version,
		RuntimeMode:     system.DetectRuntime().Mode,
		BinaryPath:      exePath,
		WebDir:          webDir,
		AdminWebDir:     adminWebDir,
		DBPath:          c.dbPath,
		OnRestart:       onRestart,
		AutoUpdate:      os.Getenv("MOSHIRO_AUTO_UPDATE") == "1",
		OnStableRelease: c.agentHub.SetStableRelease,
	})
}

// ActiveWebDirs resolves effective display and admin static directories,
// preferring hot-updated overlay assets over bundled directories.
func (c *Console) ActiveWebDirs(fallbackDisplay, fallbackAdmin string) (string, string) {
	if c.updater == nil {
		return fallbackDisplay, fallbackAdmin
	}
	return c.updater.ActiveWebDirs(fallbackDisplay, fallbackAdmin)
}

// Authenticate implements httpx.Authenticator using SCS sessions backed by members lookup.
func (c *Console) Authenticate(r *http.Request) (httpx.Principal, bool, error) {
	id := c.sessions.GetInt64(r.Context(), sessionMember)
	if id == 0 {
		return httpx.Principal{}, false, nil
	}
	m, err := c.members.Get(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return httpx.Principal{}, false, nil
	}
	if err != nil {
		return httpx.Principal{}, false, err
	}
	// Session wrapper runs via Router when Auth/Role/StepUp/Session is declared.
	return httpx.Principal{ID: m.ID, Username: m.Username, Role: m.Role}, true, nil
}

// requireAdminActor re-verifies the caller's identity and admin role against SQLite
// at execution time so privileged operations cannot rely solely on entrance middleware.
func (c *Console) requireAdminActor(ctx context.Context) (member, error) {
	p, ok := httpx.PrincipalFrom(ctx)
	if !ok {
		return member{}, httpx.ErrUnauthorized
	}
	m, err := c.members.Get(ctx, p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return member{}, httpx.ErrUnauthorized
	}
	if err != nil {
		return member{}, err
	}
	if m.Role != adminRole {
		return member{}, httpx.ErrForbidden
	}
	return m, nil
}

// Mount registers all auth and admin routes with declarative bottom-layer policies.
func (c *Console) Mount(api *http.ServeMux) {
	c.mount(api, false)
}

// MountGuest keeps initialization independent of the administrator session.
func (c *Console) MountGuest(api *http.ServeMux) {
	c.mount(api, true)
}

func (c *Console) mount(api *http.ServeMux, guest bool) {
	setupRate := httpx.RateAuthStrict
	if guest {
		setupRate = httpx.RateSetup
	}
	router := httpx.NewRouter(api, httpx.Config{
		SessionWrap: c.sessions.LoadAndSave,
		Auth:        c,
		OnSensitive: func(r *http.Request, ep httpx.Endpoint, status int, err error) {
			if err == nil && status < http.StatusBadRequest {
				return
			}
			actor := ""
			if p, ok := httpx.PrincipalFrom(r.Context()); ok {
				actor = p.Username
			}
			detail := fmt.Sprintf("%s (%d)", ep.Policy.Sensitive.Label, status)
			_ = c.audit.Record(r.Context(), nil, auditEvent{
				Action: "sensitive_request_blocked",
				Actor:  actor,
				Target: ep.Method + " " + ep.Path,
				Detail: detail,
			})
		},
	})
	router.RegisterAll(
		// Public auth & initialization endpoints
		httpx.Endpoint{Method: "GET", Path: "/api/v1/auth/status", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateRead}, Handler: c.systemStatus},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/initialize", Policy: httpx.Policy{Session: !guest, RateLimit: setupRate, Captcha: true, Sensitive: &httpx.Sensitive{Label: "初始化", Tone: "warning"}}, Handler: func(r *http.Request) (httpx.Result, error) { return c.initialize(r, guest) }},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/register", Policy: httpx.Policy{RateLimit: httpx.RateAuthStrict, Captcha: true, Sensitive: &httpx.Sensitive{Label: "注册", Tone: "info"}}, Handler: c.register},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/login", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateAuthStrict, Captcha: true, Sensitive: &httpx.Sensitive{Label: "登录", Tone: "warning"}}, Handler: c.login},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/logout", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateWrite}, Handler: c.logout},

		// Authenticated member self-service endpoints
		httpx.Endpoint{Method: "GET", Path: "/api/v1/auth/me", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateRead}, Handler: c.me},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/auth/profile", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateWrite}, Handler: c.updateProfile},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/auth/password", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateAuthStrict, StepUp: true, Sensitive: &httpx.Sensitive{Label: "改密", Tone: "warning"}}, Handler: c.changePassword},

		// Administrator read endpoints (protected by admin session role; no tight rate limit during page navigation)
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/healthz", Policy: httpx.Policy{Role: adminRole}, Handler: c.adminHealth},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/overview", Policy: httpx.Policy{Role: adminRole}, Handler: c.overview},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/audit", Policy: httpx.Policy{Role: adminRole}, Handler: c.auditEvents},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/members", Policy: httpx.Policy{Role: adminRole}, Handler: c.listMembers},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/members", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "成员变更", Tone: "warning"}}, Handler: c.createMember},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/members/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "成员变更", Tone: "warning"}}, Handler: c.updateMember},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/members/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "成员删除", Tone: "danger"}}, Handler: c.deleteMember},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/update", Policy: httpx.Policy{Role: adminRole}, Handler: c.updateStatus},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/update/logs", Policy: httpx.Policy{Role: adminRole}, Handler: c.updateLogs},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/check", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.checkUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/download", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.downloadUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/apply", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "更新安装", Tone: "danger"}}, Handler: c.applyUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/pause", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.pauseUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/resume", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.downloadUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/cancel", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.cancelUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/agents-pause", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.setAgentsPaused},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/container-policy", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.setContainerPolicy},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/update/rollback", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "版本回滚", Tone: "danger"}}, Handler: c.rollbackUpdate},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/summary", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficSummary},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/paths", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficPaths},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/clients", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficClients},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/logs", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficLogs},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/days", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficDays},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/traffic/days/{day}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "删除流量日志", Tone: "warning"}}, Handler: c.trafficDeleteDay},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/traffic/delete", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "清理流量记录", Tone: "warning"}}, Handler: c.trafficDelete},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/traffic/bans", Policy: httpx.Policy{Role: adminRole}, Handler: c.trafficBansList},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/traffic/bans", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "封禁 IP", Tone: "danger"}}, Handler: c.trafficBansAdd},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/traffic/bans", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "解封 IP", Tone: "info"}}, Handler: c.trafficBansRemove},
		httpx.Endpoint{Method: "PUT", Path: "/api/v1/admin/traffic/bans/policy", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, Sensitive: &httpx.Sensitive{Label: "更新封禁规则", Tone: "warning"}}, Handler: c.trafficBansSetPolicy},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/metrics/days", Policy: httpx.Policy{Role: adminRole}, Handler: c.listMetricDays},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/metrics/days/{day}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "清空指标数据", Tone: "danger"}}, Handler: c.deleteMetricDay},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/storage/overview", Policy: httpx.Policy{Role: adminRole}, Handler: c.getStorageOverview},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/storage/migrate/inspect", Policy: httpx.Policy{Role: adminRole}, Handler: c.inspectStorageMigration},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/storage/prune", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "清理过期存储", Tone: "warning"}}, Handler: c.pruneStorage},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/storage/compact", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "压缩回收数据库", Tone: "warning"}}, Handler: c.compactStorage},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/storage/asn/refresh", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "刷新 IP/ASN 缓存", Tone: "info"}}, Handler: c.refreshASNCache},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/storage/file", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "删除数据文件", Tone: "danger"}}, Handler: c.deleteStorageFile},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/storage/legacy/clean", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "清理遗留文件", Tone: "warning"}}, Handler: c.cleanStorageLegacy},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/notify", Policy: httpx.Policy{Role: adminRole}, Handler: c.getNotify},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/notify", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "通知配置", Tone: "warning"}}, Handler: c.saveNotify},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/notify/test", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true}, Handler: c.testNotify},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/notify/clear", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true}, Handler: c.clearNotifyPending},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/apikeys", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAPIKeys},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/apikeys", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "创建密钥", Tone: "warning"}}, Handler: c.createAPIKey},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/apikeys/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "更新密钥", Tone: "warning"}}, Handler: c.updateAPIKey},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/apikeys/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "吊销密钥", Tone: "danger"}}, Handler: c.revokeAPIKey},
		// Public display endpoints (strictly sanitized, no IPs/ports/credentials)
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/agents", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.listDisplayAgents},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/agents/{name}/history", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.getDisplayAgentHistory},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/tasks", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.listDisplayTasks},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/tasks/{id}", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.getDisplayTaskDetail},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/tasks/{id}/history", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.getDisplayTaskHistory},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/diag-tasks", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.listDisplayDiagTasks},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/display/diag-tasks/{id}/history", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.getDisplayDiagTaskHistory},
		// Agent enrollment & admin management
		httpx.Endpoint{Method: "POST", Path: "/api/v1/agent/enroll", Policy: httpx.Policy{RateLimit: httpx.RateAuthStrict, Sensitive: &httpx.Sensitive{Label: "节点认领", Tone: "warning"}}, Handler: c.enrollAgent},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agents", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAgents},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agents/display-config", Policy: httpx.Policy{Role: adminRole}, Handler: c.getAgentDisplayConfig},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/agents/display-config", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "访客展示配置", Tone: "info"}}, Handler: c.saveAgentDisplayConfig},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agents", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "创建节点", Tone: "warning"}}, Handler: c.createAgent},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agents/{id}/processes", Policy: httpx.Policy{Role: adminRole}, Handler: c.liveProcesses},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/agents/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "更新节点", Tone: "warning"}}, Handler: c.updateAgent},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agents/{id}/token", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "签发节点令牌", Tone: "warning"}}, Handler: c.rotateAgentToken},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agents/{id}/update", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "触发节点更新", Tone: "warning"}}, Handler: c.triggerAgentUpdate},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agents/update-all", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "批量触发节点更新", Tone: "warning"}}, Handler: c.triggerAllAgentUpdates},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agents/{id}/uninstall", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "卸载节点", Tone: "danger"}}, Handler: c.uninstallAgent},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/agents/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "删除节点", Tone: "danger"}}, Handler: c.deleteAgent},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agent-tasks", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAgentTasks},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agent-tasks", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "创建互测任务", Tone: "info"}}, Handler: c.createAgentTask},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/agent-tasks/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "更新互测任务", Tone: "info"}}, Handler: c.updateAgentTask},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agent-tasks/{id}/run", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true}, Handler: c.runAgentTask},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/agent-tasks/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "删除互测任务", Tone: "warning"}}, Handler: c.deleteAgentTask},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agent-results", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAgentResults},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agent-results/compare", Policy: httpx.Policy{Role: adminRole}, Handler: c.compareAgentResults},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agent-diag/run", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.runAgentDiag},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agent-diag-tasks", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAgentDiagTasks},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agent-diag-tasks", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "创建单测任务", Tone: "info"}}, Handler: c.createAgentDiagTask},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/agent-diag-tasks/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "更新单测任务", Tone: "info"}}, Handler: c.updateAgentDiagTask},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/agent-diag-tasks/{id}/run", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.runAgentDiagTask},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/agent-diag-tasks/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "删除单测任务", Tone: "warning"}}, Handler: c.deleteAgentDiagTask},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/agent-diag-results", Policy: httpx.Policy{Role: adminRole}, Handler: c.listAgentDiagResults},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/mcp/info", Policy: httpx.Policy{Role: adminRole}, Handler: c.mcpInfo},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/mcp/config", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true, Sensitive: &httpx.Sensitive{Label: "MCP 开关", Tone: "warning"}}, Handler: c.setMCPConfig},
	)
	api.HandleFunc("GET /api/v1/display/stream", c.streamDisplayAgents)
	api.Handle("POST /api/v1/admin/agent-diag/stream", c.sessions.LoadAndSave(http.HandlerFunc(c.streamAgentDiag)))
	api.HandleFunc("GET /api/v1/agent/install/{token}", c.agentInstallScript)
	api.HandleFunc("POST /api/v1/agent/install/{token}/status", c.agentInstallStatus)
	api.HandleFunc("GET /api/v1/agent/connect", c.agentHub.HandleConnect)
	api.Handle("/api/v1/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.mcpEnabled.Load() {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32000,"message":"MCP service is disabled"}}`))
			return
		}
		c.mcp.ServeHTTP(w, r.WithContext(withRequestOrigin(r.Context(), c.agentOrigin(r))))
	}))
	var rules []traffic.SensitiveRule
	for _, ep := range router.SensitiveEndpoints() {
		rules = append(rules, traffic.SensitiveRule{
			Method: ep.Method,
			Path:   ep.Path,
			Label:  ep.Policy.Sensitive.Label,
			Tone:   ep.Policy.Sensitive.Tone,
		})
	}
	c.sensitiveRules = rules
	if c.traffic != nil {
		c.traffic.SetSensitiveRules(rules)
	}
}
