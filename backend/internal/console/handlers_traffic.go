package console

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/traffic"
)

func parseTrafficFilter(q url.Values) traffic.Filter {
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, _ := strconv.Atoi(q.Get("page"))
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	return traffic.Filter{
		Range:         q.Get("range"),
		Kind:          q.Get("kind"),
		Day:           q.Get("day"),
		Method:        q.Get("method"),
		Path:          q.Get("path"),
		PathExact:     q.Get("path_exact") == "1",
		IP:            q.Get("ip"),
		IPExact:       q.Get("ip_exact") == "1",
		UA:            q.Get("ua"),
		RequestID:     q.Get("request_id"),
		Status:        q.Get("status"),
		SensitiveOnly: q.Get("sensitive") == "1",
		Query:         q.Get("q"),
		Sort:          q.Get("sort"),
		Order:         q.Get("order"),
		Page:          page,
		PerPage:       perPage,
		Limit:         limit,
	}
}

func mapTrafficError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "invalid day format"):
		return httpx.NewError(http.StatusBadRequest, "invalid_day")
	case strings.Contains(msg, "invalid status format"):
		return httpx.NewError(http.StatusBadRequest, "invalid_status")
	case strings.Contains(msg, "empty delete scope"):
		return httpx.NewError(http.StatusBadRequest, "empty_delete_scope")
	case strings.Contains(msg, "too many ids"):
		return httpx.NewError(http.StatusBadRequest, "too_many_ids")
	case strings.Contains(msg, "invalid ip"):
		return httpx.NewError(http.StatusBadRequest, "invalid_ip")
	case strings.Contains(msg, "invalid cidr"):
		return httpx.NewError(http.StatusBadRequest, "invalid_cidr")
	case strings.Contains(msg, "invalid ban policy"):
		return httpx.NewError(http.StatusBadRequest, "invalid_ban_policy")
	case strings.Contains(msg, "ip whitelisted"):
		return httpx.NewError(http.StatusConflict, "ip_whitelisted")
	default:
		return err
	}
}

func (c *Console) trafficSummary(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.SummaryResponse{
			Ranges:   traffic.RangeOptions(),
			Kinds:    traffic.KindOptions(),
			Methods:  traffic.MethodOptions(),
			Statuses: []traffic.StatusBucket{},
			Trend:    []traffic.TrendPoint{},
			Alerts:   []traffic.AlertItem{},
		}), nil
	}
	resp, err := c.traffic.SummaryFiltered(r.Context(), parseTrafficFilter(r.URL.Query()))
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficPaths(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.PathsResponse{Items: []traffic.PathStat{}, Page: 1, PerPage: 50}), nil
	}
	resp, err := c.traffic.PathsFiltered(r.Context(), parseTrafficFilter(r.URL.Query()))
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficClients(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.ClientsResponse{IPs: []traffic.IPStat{}, UAs: []traffic.UAStat{}, Page: 1, PerPage: 30}), nil
	}
	resp, err := c.traffic.ClientsFiltered(r.Context(), parseTrafficFilter(r.URL.Query()))
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

func (c *Console) buildTrafficLogFilter(args map[string]any) traffic.LogFilter {
	str := func(k, def string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return def
	}
	limit := 50
	if v, ok := args["limit"].(float64); ok && int(v) > 0 {
		limit = int(v)
	}
	sens, _ := args["sensitive_only"].(bool)
	return traffic.LogFilter{
		Range:         str("range", "24h"),
		IP:            str("ip", ""),
		Path:          str("path", ""),
		Status:        str("status", ""),
		SensitiveOnly: sens,
		Limit:         limit,
	}
}

func (c *Console) trafficLogs(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.LogsResponse{Items: []traffic.EventLog{}, Page: 1, PerPage: 50}), nil
	}
	resp, err := c.traffic.LogsFiltered(r.Context(), parseTrafficFilter(r.URL.Query()))
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficDays(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.DaysResponse{Items: []traffic.DayStat{}}), nil
	}
	resp, err := c.traffic.DaysFiltered(r.Context(), parseTrafficFilter(r.URL.Query()))
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficDeleteDay(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "traffic_disabled")
	}
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	day := strings.TrimSpace(r.PathValue("day"))
	deleted, rollupDeleted, err := c.traffic.DeleteDayDetailed(r.Context(), day)
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	detail := fmt.Sprintf("已删除 %d 条流量记录", deleted)
	if rollupDeleted > 0 {
		detail += fmt.Sprintf("，清理 %d 条分钟汇总", rollupDeleted)
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action:    "traffic_day_deleted",
		Actor:     actor.Username,
		Target:    day,
		Detail:    detail,
		RequestID: logging.RequestID(r.Context()),
	})
	return httpx.OK(traffic.DeleteDayResponse{Day: day, Deleted: deleted, RollupDeleted: rollupDeleted}), nil
}

type trafficDeleteRequest struct {
	IDs           []int64 `json:"ids"`
	Range         string  `json:"range"`
	Day           string  `json:"day"`
	Kind          string  `json:"kind"`
	Method        string  `json:"method"`
	Path          string  `json:"path"`
	PathExact     bool    `json:"path_exact"`
	IP            string  `json:"ip"`
	IPExact       bool    `json:"ip_exact"`
	UA            string  `json:"ua"`
	RequestID     string  `json:"request_id"`
	Status        string  `json:"status"`
	SensitiveOnly bool    `json:"sensitive"`
	IncludeRollup *bool   `json:"include_rollup"`
	DryRun        bool    `json:"dry_run"`
}

func describeTrafficDeleteTarget(req trafficDeleteRequest) string {
	if len(req.IDs) > 0 {
		return fmt.Sprintf("ids(%d)", len(req.IDs))
	}
	var parts []string
	if d := strings.TrimSpace(req.Day); d != "" {
		parts = append(parts, "day="+d)
	} else if r := strings.TrimSpace(req.Range); r != "" {
		parts = append(parts, "range="+r)
	}
	if ip := strings.TrimSpace(req.IP); ip != "" {
		parts = append(parts, "ip="+ip)
	}
	if m := strings.ToUpper(strings.TrimSpace(req.Method)); m != "" {
		parts = append(parts, "method="+m)
	}
	if p := strings.TrimSpace(req.Path); p != "" {
		parts = append(parts, "path="+p)
	}
	if k := strings.TrimSpace(req.Kind); k != "" {
		parts = append(parts, "kind="+k)
	}
	if s := strings.TrimSpace(req.Status); s != "" {
		parts = append(parts, "status="+s)
	}
	if req.SensitiveOnly {
		parts = append(parts, "sensitive=1")
	}
	if rid := strings.TrimSpace(req.RequestID); rid != "" {
		parts = append(parts, "request_id="+rid)
	}
	if ua := strings.TrimSpace(req.UA); ua != "" {
		parts = append(parts, "ua="+ua)
	}
	if len(parts) == 0 {
		return "traffic"
	}
	return strings.Join(parts, " ")
}

func (c *Console) trafficDelete(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "traffic_disabled")
	}
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var req trafficDeleteRequest
	if err := httpx.DecodeJSON(r, &req, 64<<10); err != nil {
		return httpx.Result{}, err
	}
	res, err := c.traffic.DeleteByFilter(r.Context(), traffic.DeleteFilter{
		Filter: traffic.Filter{
			Range:         req.Range,
			Day:           req.Day,
			Kind:          req.Kind,
			Method:        req.Method,
			Path:          req.Path,
			PathExact:     req.PathExact,
			IP:            req.IP,
			IPExact:       req.IPExact,
			UA:            req.UA,
			RequestID:     req.RequestID,
			Status:        req.Status,
			SensitiveOnly: req.SensitiveOnly,
		},
		IDs:           req.IDs,
		IncludeRollup: req.IncludeRollup,
		DryRun:        req.DryRun,
	})
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	if !req.DryRun {
		detail := fmt.Sprintf("已清理 %d 条流量记录", res.EventsDeleted)
		if res.RollupDeleted > 0 {
			detail += fmt.Sprintf("，清理 %d 条分钟汇总", res.RollupDeleted)
		}
		_ = c.audit.Record(r.Context(), nil, auditEvent{
			Action:    "traffic_logs_deleted",
			Actor:     actor.Username,
			Target:    describeTrafficDeleteTarget(req),
			Detail:    detail,
			RequestID: logging.RequestID(r.Context()),
		})
	}
	return httpx.OK(res), nil
}

func (c *Console) trafficBansList(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.IPBansResponse{Policy: traffic.DefaultBanPolicy(), Items: []traffic.IPBan{}}), nil
	}
	q := r.URL.Query()
	activeOnly := q.Get("active_only") == "1"
	resp, err := c.traffic.ListIPBans(r.Context(), q.Get("q"), activeOnly)
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	return httpx.OK(resp), nil
}

type trafficBanAddRequest struct {
	IP         string `json:"ip"`
	Reason     string `json:"reason"`
	BanMinutes int    `json:"ban_minutes"`
}

func (c *Console) trafficBansAdd(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "traffic_disabled")
	}
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var req trafficBanAddRequest
	if err := httpx.DecodeJSON(r, &req, 16<<10); err != nil {
		return httpx.Result{}, err
	}
	item, err := c.traffic.AddIPBan(r.Context(), traffic.AddBanInput{
		IP:         req.IP,
		Reason:     req.Reason,
		BanMinutes: req.BanMinutes,
	})
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	detail := item.Reason
	if item.ExpiresAt == "" {
		detail += "（永久）"
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action:    "traffic_ip_banned",
		Actor:     actor.Username,
		Target:    item.IP,
		Detail:    detail,
		RequestID: logging.RequestID(r.Context()),
	})
	return httpx.Created(item), nil
}

func (c *Console) trafficBansRemove(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "traffic_disabled")
	}
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	removed, err := c.traffic.RemoveIPBan(r.Context(), ip)
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	if removed {
		_ = c.audit.Record(r.Context(), nil, auditEvent{
			Action:    "traffic_ip_unbanned",
			Actor:     actor.Username,
			Target:    ip,
			Detail:    "管理员解除封禁",
			RequestID: logging.RequestID(r.Context()),
		})
	}
	return httpx.OK(map[string]any{"ip": ip, "removed": removed}), nil
}

func (c *Console) trafficBansSetPolicy(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "traffic_disabled")
	}
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var req traffic.BanPolicy
	if err := httpx.DecodeJSON(r, &req, 32<<10); err != nil {
		return httpx.Result{}, err
	}
	updated, err := c.traffic.SetBanPolicy(r.Context(), req)
	if err != nil {
		return httpx.Result{}, mapTrafficError(err)
	}
	var parts []string
	if updated.Enabled {
		parts = append(parts, fmt.Sprintf("404:%d/%ds", updated.Max404, updated.WindowSec))
	} else {
		parts = append(parts, "404:关")
	}
	if updated.AuthBanEnabled {
		parts = append(parts, fmt.Sprintf("登录:%d/%ds", updated.MaxAuthFail, updated.AuthWindowSec))
	} else {
		parts = append(parts, "登录:关")
	}
	if updated.ScanBanEnabled {
		parts = append(parts, fmt.Sprintf("扫描:%d次(%d条)", updated.ScanMaxHits, len(updated.ScanPatterns)))
	} else {
		parts = append(parts, "扫描:关")
	}
	parts = append(parts, fmt.Sprintf("封禁%d分钟", updated.BanMinutes))
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action:    "traffic_ban_policy_updated",
		Actor:     actor.Username,
		Target:    "traffic_ban_policy",
		Detail:    strings.Join(parts, " · "),
		RequestID: logging.RequestID(r.Context()),
	})
	return httpx.OK(updated), nil
}
