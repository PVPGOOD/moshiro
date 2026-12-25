package console

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/traffic"
)

func (c *Console) trafficSummary(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.SummaryResponse{
			Ranges:   traffic.RangeOptions(),
			Kinds:    traffic.KindOptions(),
			Statuses: []traffic.StatusBucket{},
			Trend:    []traffic.TrendPoint{},
		}), nil
	}
	q := r.URL.Query()
	resp, err := c.traffic.Summary(r.Context(), q.Get("range"), q.Get("kind"))
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficPaths(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.PathsResponse{Items: []traffic.PathStat{}}), nil
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	resp, err := c.traffic.Paths(r.Context(), q.Get("range"), q.Get("kind"), limit)
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficClients(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.ClientsResponse{IPs: []traffic.IPStat{}, UAs: []traffic.UAStat{}}), nil
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	resp, err := c.traffic.Clients(r.Context(), q.Get("range"), q.Get("kind"), limit)
	if err != nil {
		return httpx.Result{}, err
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
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, _ := strconv.Atoi(q.Get("page"))
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	resp, err := c.traffic.Logs(r.Context(), traffic.LogFilter{
		Range:         q.Get("range"),
		Kind:          q.Get("kind"),
		Day:           q.Get("day"),
		Path:          q.Get("path"),
		IP:            q.Get("ip"),
		Status:        q.Get("status"),
		SensitiveOnly: q.Get("sensitive") == "1",
		Page:          page,
		PerPage:       perPage,
		Limit:         limit,
	})
	if err != nil {
		if strings.Contains(err.Error(), "invalid day format") {
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_day")
		}
		return httpx.Result{}, err
	}
	return httpx.OK(resp), nil
}

func (c *Console) trafficDays(r *http.Request) (httpx.Result, error) {
	if c.traffic == nil {
		return httpx.OK(traffic.DaysResponse{Items: []traffic.DayStat{}}), nil
	}
	resp, err := c.traffic.Days(r.Context(), r.URL.Query().Get("kind"))
	if err != nil {
		return httpx.Result{}, err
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
	deleted, err := c.traffic.DeleteDay(r.Context(), day)
	if err != nil {
		if strings.Contains(err.Error(), "invalid day format") {
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_day")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action:    "traffic_day_deleted",
		Actor:     actor.Username,
		Target:    day,
		Detail:    fmt.Sprintf("已删除 %d 条流量记录", deleted),
		RequestID: logging.RequestID(r.Context()),
	})
	return httpx.OK(traffic.DeleteDayResponse{Day: day, Deleted: deleted}), nil
}
