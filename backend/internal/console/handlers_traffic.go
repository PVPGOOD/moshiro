package console

import (
	"net/http"
	"strconv"

	"moshiro/backend/internal/httpx"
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
		return httpx.OK(traffic.LogsResponse{Items: []traffic.EventLog{}}), nil
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	resp, err := c.traffic.Logs(r.Context(), traffic.LogFilter{
		Range:         q.Get("range"),
		Kind:          q.Get("kind"),
		Path:          q.Get("path"),
		IP:            q.Get("ip"),
		Status:        q.Get("status"),
		SensitiveOnly: q.Get("sensitive") == "1",
		Limit:         limit,
	})
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(resp), nil
}
