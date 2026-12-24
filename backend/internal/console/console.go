package console

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/alexedwards/scs/v2"
	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/system"
)

const sessionMember = "member_id"

type Console struct {
	db       *sql.DB
	members  memberDirectory
	audit    auditLog
	system   *system.Service
	sessions *scs.SessionManager
}

func Open(path string, secureCookies bool) (*Console, error) {
	db, err := openStore(path)
	if err != nil {
		return nil, err
	}
	audit := auditLog{db}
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
	sessions := scs.New()
	sessions.Store = sqliteSessionStore{db}
	sessions.Lifetime = 14 * 24 * time.Hour
	sessions.Cookie.Name = "moshiro_session"
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	sessions.Cookie.Secure = secureCookies
	sessions.Cookie.Persist = false
	return &Console{db: db, members: members, audit: audit, system: sys, sessions: sessions}, nil
}

func (c *Console) Close() error { return c.db.Close() }

func (c *Console) ClaimCode() string { return c.system.ClaimCode() }

func (c *Console) SystemState() string { return c.system.State() }

func (c *Console) OriginGuard(next http.Handler) http.Handler { return c.system.OriginGuard(next) }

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
	return httpx.Principal{ID: m.ID, Username: m.Username, Role: m.Role}, true, nil
}

// Mount registers all auth and admin routes with declarative bottom-layer policies.
func (c *Console) Mount(api *http.ServeMux) {
	router := httpx.NewRouter(api, httpx.Config{
		SessionWrap: c.sessions.LoadAndSave,
		Auth:        c,
	})
	router.RegisterAll(
		// Public auth & initialization endpoints
		httpx.Endpoint{Method: "GET", Path: "/api/v1/auth/status", Policy: httpx.Policy{RateLimit: httpx.RateRead}, Handler: c.systemStatus},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/initialize", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateAuthStrict, Captcha: true}, Handler: c.initialize},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/register", Policy: httpx.Policy{RateLimit: httpx.RateAuthStrict, Captcha: true}, Handler: c.register},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/login", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateAuthStrict, Captcha: true}, Handler: c.login},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/auth/logout", Policy: httpx.Policy{Session: true, RateLimit: httpx.RateWrite}, Handler: c.logout},

		// Authenticated member self-service endpoints
		httpx.Endpoint{Method: "GET", Path: "/api/v1/auth/me", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateRead}, Handler: c.me},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/auth/profile", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateWrite}, Handler: c.updateProfile},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/auth/password", Policy: httpx.Policy{Auth: true, RateLimit: httpx.RateAuthStrict, StepUp: true}, Handler: c.changePassword},

		// Administrator endpoints
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/healthz", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateRead}, Handler: c.adminHealth},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/overview", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateRead}, Handler: c.overview},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/audit", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateRead}, Handler: c.auditEvents},
		httpx.Endpoint{Method: "GET", Path: "/api/v1/admin/members", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateRead}, Handler: c.listMembers},
		httpx.Endpoint{Method: "POST", Path: "/api/v1/admin/members", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite}, Handler: c.createMember},
		httpx.Endpoint{Method: "PATCH", Path: "/api/v1/admin/members/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true}, Handler: c.updateMember},
		httpx.Endpoint{Method: "DELETE", Path: "/api/v1/admin/members/{id}", Policy: httpx.Policy{Role: adminRole, RateLimit: httpx.RateWrite, StepUp: true}, Handler: c.deleteMember},
	)
}
