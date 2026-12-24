package console

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/system"
)

func (c *Console) listMembers(r *http.Request) (httpx.Result, error) {
	members, err := c.members.List(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(members), nil
}

func (c *Console) createMember(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	m, err := c.members.Create(r.Context(), p.ID, input.Username, input.Email, input.Password, input.Role)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	return httpx.Created(m), nil
}

func (c *Console) updateMember(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	var input struct {
		Role string `json:"role"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return httpx.Result{}, httpx.NewError(http.StatusNotFound, "member_not_found")
	}
	m, err := c.members.SetRole(r.Context(), p.ID, id, input.Role)
	if err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	return httpx.OK(m), nil
}

func (c *Console) deleteMember(r *http.Request) (httpx.Result, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok {
		return httpx.Result{}, httpx.ErrUnauthorized
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return httpx.Result{}, httpx.NewError(http.StatusNotFound, "member_not_found")
	}
	if err := c.members.Delete(r.Context(), p.ID, id); err != nil {
		return httpx.Result{}, mapMemberError(err)
	}
	return httpx.StatusOK("deleted"), nil
}

func mapMemberError(err error) error {
	switch {
	case errors.Is(err, errInvalidInput):
		return httpx.NewError(http.StatusBadRequest, "invalid_credentials_format")
	case errors.Is(err, errInvalidEmail):
		return httpx.NewError(http.StatusBadRequest, "invalid_email")
	case errors.Is(err, system.ErrInvalidOrigin):
		return httpx.NewError(http.StatusBadRequest, "invalid_origin")
	case errors.Is(err, system.ErrInvalidClaim):
		return httpx.NewError(http.StatusForbidden, "invalid_claim_code")
	case errors.Is(err, system.ErrAlreadyInitialized):
		return httpx.NewError(http.StatusConflict, "already_initialized")
	case errors.Is(err, errLogin):
		return httpx.NewError(http.StatusUnauthorized, "invalid_credentials")
	case errors.Is(err, errCurrentPassword):
		return httpx.NewError(http.StatusUnauthorized, "invalid_current_password")
	case errors.Is(err, errUsernameUsed):
		return httpx.NewError(http.StatusConflict, "username_taken")
	case errors.Is(err, errEmailUsed):
		return httpx.NewError(http.StatusConflict, "email_taken")
	case errors.Is(err, errBusy):
		return httpx.ErrTooManyRequests
	case errors.Is(err, errInvalidRole):
		return httpx.NewError(http.StatusBadRequest, "invalid_role")
	case errors.Is(err, errForbidden):
		return httpx.ErrForbidden
	case errors.Is(err, errLastAdmin):
		return httpx.NewError(http.StatusConflict, "last_administrator")
	case errors.Is(err, errSelfAction):
		return httpx.NewError(http.StatusConflict, "cannot_delete_self")
	case errors.Is(err, sql.ErrNoRows):
		return httpx.NewError(http.StatusNotFound, "member_not_found")
	default:
		return err
	}
}
