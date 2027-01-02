package console

import (
	"net/http"
	"strings"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/system"
)

func (c *Console) systemStatus(r *http.Request) (httpx.Result, error) {
	state := c.system.State()
	principal, _, err := c.Authenticate(r)
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(map[string]string{
		"role":        principal.Role,
		"state":       state,
		"state_label": system.StateLabel(state),
	}), nil
}

func (c *Console) initialize(r *http.Request, guest bool) (httpx.Result, error) {
	if c.system.State() != system.StateInitializing {
		return httpx.Result{}, mapMemberError(system.ErrAlreadyInitialized)
	}
	var input struct {
		ClaimCode     string `json:"claim_code"`
		Username      string `json:"username"`
		Email         string `json:"email"`
		Password      string `json:"password"`
		AdminOrigin   string `json:"admin_origin"`
		DisplayOrigin string `json:"display_origin"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	username := normalizeUsername(input.Username)
	if !validCredentials(username, input.Password) {
		return httpx.Result{}, mapMemberError(errInvalidInput)
	}
	email := normalizeEmail(input.Email)
	if !validEmail(email) {
		return httpx.Result{}, mapMemberError(errInvalidEmail)
	}
	if guest && (input.AdminOrigin != "" || input.DisplayOrigin != "") {
		return httpx.Result{}, httpx.ErrBadRequest
	}
	adminOrigin, err := system.NormalizeOrigin(input.AdminOrigin)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	displayOrigin, err := system.NormalizeOrigin(input.DisplayOrigin)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	if !c.members.acquireHashSlot() {
		return httpx.Result{}, mapMemberError(errBusy)
	}
	defer func() { <-c.members.hashing }()
	if !c.system.VerifyClaim(input.ClaimCode) {
		return httpx.Result{}, mapMemberError(system.ErrInvalidClaim)
	}
	hash, err := c.members.hashPassword(input.Password)
	if err != nil {
		return httpx.Result{}, err
	}
	ctx := r.Context()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return httpx.Result{}, err
	}
	defer tx.Rollback()
	if err := c.system.CompleteInitialization(ctx, tx, adminOrigin, displayOrigin); err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	m, err := insertMember(ctx, tx, username, email, hash, adminRole)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	if err := c.audit.Record(ctx, tx, auditEvent{Action: "system_initialized", Actor: m.Username, Detail: email}); err != nil {
		return httpx.Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return httpx.Result{}, err
	}
	if err := c.system.ApplyInitialized(adminOrigin, displayOrigin); err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	c.notify.SetAdminOrigin(adminOrigin)
	logging.SetActor(ctx, m.Username)
	if guest {
		return httpx.Created(map[string]string{"status": "ok"}), nil
	}
	if err := c.sessions.RenewToken(ctx); err != nil {
		return httpx.Result{}, err
	}
	c.sessions.Put(ctx, sessionMember, m.ID)
	return httpx.Created(m), nil
}

func (c *Console) register(r *http.Request) (httpx.Result, error) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	ctx := r.Context()
	m, err := c.members.Register(ctx, input.Username, input.Password)
	if err != nil {
		target := strings.TrimSpace(input.Username)
		if len(target) > 32 {
			target = target[:32]
		}
		mapped := mapMemberError(err)
		_ = c.audit.Record(ctx, nil, auditEvent{
			Action: "register_failed",
			Actor:  "匿名",
			Target: target,
			Detail: mapped.Error(),
		})
		return httpx.Result{}, mapped
	}
	logging.SetActor(ctx, m.Username)
	return httpx.Created(m), nil
}

func (c *Console) login(r *http.Request) (httpx.Result, error) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	ctx := r.Context()
	m, err := c.members.Authenticate(ctx, input.Username, input.Password)
	if err != nil {
		target := strings.TrimSpace(input.Username)
		if len(target) > 32 {
			target = target[:32]
		}
		_ = c.audit.Record(ctx, nil, auditEvent{
			Action: "login_failed",
			Actor:  "匿名",
			Target: target,
			Detail: "账号或密码错误",
		})
		return httpx.Result{}, mapMemberError(err)
	}
	logging.SetActor(ctx, m.Username)
	if err := c.sessions.RenewToken(ctx); err != nil {
		return httpx.Result{}, err
	}
	c.sessions.RememberMe(ctx, input.Remember)
	c.sessions.Put(ctx, sessionMember, m.ID)
	return httpx.OK(m), nil
}

func (c *Console) logout(r *http.Request) (httpx.Result, error) {
	if err := c.sessions.Destroy(r.Context()); err != nil {
		return httpx.Result{}, err
	}
	return httpx.StatusOK("ok"), nil
}

func (c *Console) me(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	m, err := c.members.Get(r.Context(), p.ID)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	return httpx.OK(m), nil
}

func (c *Console) updateProfile(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	updated, err := c.members.UpdateProfile(r.Context(), p.ID, input.Username, input.Email)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	logging.SetActor(r.Context(), updated.Username)
	return httpx.OK(updated), nil
}

func (c *Console) changePassword(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	ctx := r.Context()
	if _, err := c.members.ChangePassword(ctx, p.ID, input.CurrentPassword, input.NewPassword); err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	if err := c.sessions.RenewToken(ctx); err != nil {
		return httpx.Result{}, err
	}
	return httpx.StatusOK("ok"), nil
}
