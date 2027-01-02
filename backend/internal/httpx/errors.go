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

var errorMessages = map[string]string{
	"process_denied":             "未允许查看进程或配置尚未同步。",
	"agent_offline":              "节点不在线。",
	"process_unavailable":        "获取进程列表超时，请稍后重试。",
	"authentication_required":    "会话已结束，请重新登录。",
	"administrator_required":     "此账号没有管理权限。",
	"invalid_credentials":        "用户名或密码有误。",
	"invalid_current_password":   "当前密码有误。",
	"invalid_credentials_format": "用户名需为 3–32 位字母、数字或下划线，密码至少 8 位且包含字母和数字。",
	"invalid_email":              "请输入有效的邮箱地址。",
	"email_taken":                "邮箱已被使用。",
	"invalid_origin":             "域名需为完整 http(s)://host[:port]，不能包含路径或通配符。",
	"invalid_claim_code":         "认领码无效，请核对后端运行日志。",
	"already_initialized":        "系统已完成初始化，请直接登录。",
	"username_taken":             "用户名已被使用。",
	"last_administrator":         "至少需要保留一名管理员。",
	"cannot_delete_self":         "不能删除当前登录账号。",
	"container_update_manual":    "容器运行请拉取新版本镜像并重建容器。",
	"no_update_available":        "当前已是最新版本。",
	"no_backup_available":        "没有可回滚的上一版本备份。",
	"try_again":                  "请求过于频繁，请稍后重试。",
	"cross_origin_request":       "跨站请求被拒绝，请检查受信任域名配置。",
	"invalid_day":                "日期格式无效，请使用 YYYY-MM-DD。",
	"invalid_status":             "状态码筛选格式无效。",
	"empty_delete_scope":         "请至少指定一项清理条件。",
	"too_many_ids":               "单次最多删除 500 条记录。",
	"invalid_ip":                 "IP 地址格式无效。",
	"invalid_cidr":               "白名单需为有效的 IP 或 CIDR 网段。",
	"invalid_ban_policy":         "封禁规则参数超出允许范围。",
	"ip_whitelisted":             "该 IP 位于白名单中，请先从白名单移除后再封禁。",
	"ip_banned":                  "来源 IP 已被限制访问。",
	"traffic_disabled":           "流量统计未启用。",
}

func WriteStatus(w http.ResponseWriter, code int, status string) {
	payload := map[string]string{"status": status}
	if msg, ok := errorMessages[status]; ok {
		payload["message"] = msg
	}
	WriteJSON(w, code, payload)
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
