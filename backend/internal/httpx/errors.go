package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"moshiro/backend/internal/logging"
)

// AppError represents a structured HTTP error returned to API clients.
type AppError struct {
	Status int
	Code   string
}

func (e *AppError) Error() string { return e.Code }

func NewError(status int, code string) *AppError {
	return &AppError{Status: status, Code: code}
}

var (
	ErrBadRequest       = NewError(http.StatusBadRequest, "invalid_request")
	ErrUnauthorized     = NewError(http.StatusUnauthorized, "authentication_required")
	ErrForbidden        = NewError(http.StatusForbidden, "administrator_required")
	ErrNotFound         = NewError(http.StatusNotFound, "not_found")
	ErrUnsupportedMedia = NewError(http.StatusUnsupportedMediaType, "json_required")
	ErrTooManyRequests  = NewError(http.StatusTooManyRequests, "try_again")
	ErrStepUpRequired   = NewError(http.StatusForbidden, "step_up_required")
	ErrCaptchaRequired  = NewError(http.StatusForbidden, "captcha_required")
	ErrServerError      = NewError(http.StatusInternalServerError, "server_error")
)

// Result lets handlers return an explicit HTTP status and JSON payload.
type Result struct {
	Status int
	Body   any
}

func OK(body any) Result {
	return Result{Status: http.StatusOK, Body: body}
}

func Created(body any) Result {
	return Result{Status: http.StatusCreated, Body: body}
}

func StatusOK(code string) Result {
	return Result{Status: http.StatusOK, Body: map[string]string{"status": code}}
}

func WriteJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func WriteStatus(w http.ResponseWriter, code int, status string) {
	WriteJSON(w, code, map[string]string{"status": status})
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var appErr *AppError
	if errors.As(err, &appErr) {
		WriteStatus(w, appErr.Status, appErr.Code)
		return
	}
	logging.ReportError(r.Context(), err)
	WriteStatus(w, ErrServerError.Status, ErrServerError.Code)
}

// DecodeJSON enforces JSON content-type, strict field matching, and payload limits.
func DecodeJSON(r *http.Request, dst any, maxBytes int64) error {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		return ErrUnsupportedMedia
	}
	if maxBytes <= 0 {
		maxBytes = 4096
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return ErrBadRequest
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return ErrBadRequest
	}
	return nil
}
