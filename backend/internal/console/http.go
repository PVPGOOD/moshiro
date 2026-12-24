package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/alexedwards/scs/v2"
	"moshiro/backend/internal/logging"
)

const sessionMember = "member_id"

type Console struct {
	db       *sql.DB
	members  memberDirectory
	audit    auditLog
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
	sessions := scs.New()
	sessions.Lifetime = 12 * time.Hour
	sessions.IdleTimeout = time.Hour
	sessions.Cookie.Name = "moshiro_session"
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	sessions.Cookie.Secure = secureCookies
	sessions.Cookie.Persist = false
	return &Console{db: db, members: members, audit: audit, sessions: sessions}, nil
}

func (c *Console) Close() error { return c.db.Close() }

func (c *Console) Mount(api *http.ServeMux) {
	auth := http.NewServeMux()
	auth.HandleFunc("POST /api/v1/auth/register", c.passwordEndpoint(c.members.Register, http.StatusCreated))
	auth.HandleFunc("POST /api/v1/auth/login", c.passwordEndpoint(c.members.Authenticate, http.StatusOK))
	auth.HandleFunc("POST /api/v1/auth/logout", c.logout)
	auth.HandleFunc("GET /api/v1/auth/me", c.me)
	api.Handle("/api/v1/auth/", c.sessions.LoadAndSave(auth))

	admin := http.NewServeMux()
	admin.HandleFunc("GET /api/v1/admin/healthz", func(w http.ResponseWriter, _ *http.Request) {
		Status(w, http.StatusOK, "ok")
	})
	admin.HandleFunc("GET /api/v1/admin/overview", c.overview)
	admin.HandleFunc("GET /api/v1/admin/audit", c.auditEvents)
	admin.HandleFunc("GET /api/v1/admin/members", c.listMembers)
	admin.HandleFunc("PATCH /api/v1/admin/members/{id}", c.updateMember)
	api.Handle("/api/v1/admin/", c.sessions.LoadAndSave(c.requireAdmin(admin)))
}

func (c *Console) passwordEndpoint(action func(context.Context, string, string) (member, error), status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		ctx := r.Context()
		m, err := action(ctx, input.Username, input.Password)
		if err != nil {
			memberError(w, r, err)
			return
		}
		logging.SetActor(ctx, m.Username)
		if status == http.StatusOK {
			if err := c.sessions.RenewToken(ctx); err != nil {
				internalError(w, r, err)
				return
			}
			c.sessions.Put(ctx, sessionMember, m.ID)
		}
		writeJSON(w, status, m)
	}
}

func (c *Console) logout(w http.ResponseWriter, r *http.Request) {
	if err := c.sessions.Destroy(r.Context()); err != nil {
		internalError(w, r, err)
		return
	}
	Status(w, http.StatusOK, "ok")
}

func (c *Console) currentMember(w http.ResponseWriter, r *http.Request) (member, bool) {
	id := c.sessions.GetInt64(r.Context(), sessionMember)
	if id == 0 {
		Status(w, http.StatusUnauthorized, "authentication_required")
		return member{}, false
	}
	m, err := c.members.Get(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		Status(w, http.StatusUnauthorized, "authentication_required")
		return member{}, false
	}
	if err != nil {
		internalError(w, r, err)
		return member{}, false
	}
	logging.SetActor(r.Context(), m.Username)
	return m, true
}

func (c *Console) me(w http.ResponseWriter, r *http.Request) {
	if m, ok := c.currentMember(w, r); ok {
		writeJSON(w, http.StatusOK, m)
	}
}

func (c *Console) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m, ok := c.currentMember(w, r)
		if !ok {
			return
		}
		if m.Role != adminRole {
			Status(w, http.StatusForbidden, "administrator_required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c *Console) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := c.members.Counts(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	events, err := c.audit.Count(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		memberCounts
		Events int `json:"events"`
	}{users, events})
}

func (c *Console) listMembers(w http.ResponseWriter, r *http.Request) {
	members, err := c.members.List(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (c *Console) updateMember(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Role string `json:"role"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		Status(w, http.StatusNotFound, "member_not_found")
		return
	}
	m, err := c.members.SetRole(r.Context(), c.sessions.GetInt64(r.Context(), sessionMember), id, input.Role)
	if err != nil {
		memberError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (c *Console) auditEvents(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var before int64
	if cursor := query.Get("before"); cursor != "" {
		id, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || id < 1 {
			Status(w, http.StatusBadRequest, "invalid_request")
			return
		}
		before = id
	}
	events, err := c.audit.List(r.Context(), before)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func memberError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errInvalidInput):
		Status(w, http.StatusBadRequest, "invalid_credentials_format")
	case errors.Is(err, errLogin):
		Status(w, http.StatusUnauthorized, "invalid_credentials")
	case errors.Is(err, errUsernameUsed):
		Status(w, http.StatusConflict, "username_taken")
	case errors.Is(err, errBusy):
		Status(w, http.StatusTooManyRequests, "try_again")
	case errors.Is(err, errInvalidRole):
		Status(w, http.StatusBadRequest, "invalid_role")
	case errors.Is(err, errForbidden):
		Status(w, http.StatusForbidden, "administrator_required")
	case errors.Is(err, errLastAdmin):
		Status(w, http.StatusConflict, "last_administrator")
	case errors.Is(err, sql.ErrNoRows):
		Status(w, http.StatusNotFound, "member_not_found")
	default:
		internalError(w, r, err)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		Status(w, http.StatusUnsupportedMediaType, "json_required")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || decoder.Decode(new(any)) != io.EOF {
		Status(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func Status(w http.ResponseWriter, code int, status string) {
	writeJSON(w, code, map[string]string{"status": status})
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func internalError(w http.ResponseWriter, r *http.Request, err error) {
	logging.ReportError(r.Context(), err)
	Status(w, http.StatusInternalServerError, "server_error")
}
