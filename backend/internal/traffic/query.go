package traffic

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

func percentile(vals []int64, p float64) int64 {
	if len(vals) == 0 {
		return 0
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	idx := int(math.Ceil(p*float64(len(vals)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(vals) {
		idx = len(vals) - 1
	}
	return vals[idx]
}

func (s *Store) Summary(ctx context.Context, rangeCode, kind string) (SummaryResponse, error) {
	rng := resolveRange(rangeCode)
	since := time.Now().Unix() - rng.Seconds
	args := []any{since}
	where := "WHERE ts >= ?"
	if kind != "" {
		where += " AND kind = ?"
		args = append(args, kind)
	}

	var resp SummaryResponse
	resp.Range = rng.Code
	resp.Ranges = RangeOptions()
	resp.Kinds = KindOptions()
	resp.SensitiveHint = s.sensitiveHint()

	var s2, s3, s4, s5 int64
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(latency_ms), 0),
			COUNT(DISTINCT ip),
			COALESCE(SUM(bytes), 0),
			COALESCE(SUM(CASE WHEN status >= 200 AND status < 300 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status >= 300 AND status < 400 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status >= 500 THEN 1 ELSE 0 END), 0)
		FROM traffic_events `+where, args...).Scan(
		&resp.TotalRequests,
		&resp.ErrorCount,
		&resp.AvgLatencyMs,
		&resp.UniqueIPs,
		&resp.TotalBytes,
		&s2, &s3, &s4, &s5,
	)
	if err != nil {
		return resp, err
	}
	// Compute sensitive request count from canonical rules.
	sRows, err := s.db.QueryContext(ctx, `SELECT method, path, COUNT(*) FROM traffic_events `+where+` GROUP BY method, path`, args...)
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var m, p string
			var cnt int64
			if sRows.Scan(&m, &p, &cnt) == nil {
				if ok, _, _ := s.classifySensitive(m, p); ok {
					resp.SensitiveCount += cnt
				}
			}
		}
	}
	minutes := float64(rng.Seconds) / 60.0
	if minutes > 0 {
		resp.RPM = math.Round((float64(resp.TotalRequests)/minutes)*100) / 100
	}
	if resp.TotalRequests > 0 {
		resp.ErrorRate = math.Round((float64(resp.ErrorCount)*100/float64(resp.TotalRequests))*100) / 100
	}
	resp.AvgLatencyMs = math.Round(resp.AvgLatencyMs*10) / 10
	resp.Statuses = []StatusBucket{
		{Code: "2xx", Label: "正常", Tone: "success", Count: s2},
		{Code: "3xx", Label: "重定向", Tone: "info", Count: s3},
		{Code: "4xx", Label: "客户端错误", Tone: "warning", Count: s4},
		{Code: "5xx", Label: "服务端错误", Tone: "danger", Count: s5},
	}

	// Sample up to 2000 recent latencies for P95.
	latRows, err := s.db.QueryContext(ctx, `SELECT latency_ms FROM traffic_events `+where+` ORDER BY ts DESC LIMIT 2000`, args...)
	if err == nil {
		defer latRows.Close()
		var lats []int64
		for latRows.Next() {
			var v int64
			if latRows.Scan(&v) == nil {
				lats = append(lats, v)
			}
		}
		resp.P95LatencyMs = percentile(lats, 0.95)
	}

	// Time-series buckets (24 points for 1h/24h, 28 points for 7d, 30 points for 30d).
	bucketSec := rng.Seconds / 24
	if rng.Code == "7d" {
		bucketSec = rng.Seconds / 28
	} else if rng.Code == "30d" {
		bucketSec = 86400
	}
	if bucketSec < 60 {
		bucketSec = 60
	}
	tArgs := append([]any{bucketSec, bucketSec}, args...)
	rows, err := s.db.QueryContext(ctx, `
		SELECT (ts / ?) * ? AS bucket, COUNT(*), COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0)
		FROM traffic_events `+where+`
		GROUP BY bucket
		ORDER BY bucket ASC
	`, tArgs...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var pt TrendPoint
			if rows.Scan(&pt.Ts, &pt.Count, &pt.Errors) == nil {
				resp.Trend = append(resp.Trend, pt)
			}
		}
	}
	if resp.Trend == nil {
		resp.Trend = []TrendPoint{}
	}

	// Detect high-frequency or failing sensitive endpoint calls per (ip, method, path).
	alertRows, err := s.db.QueryContext(ctx, `
		SELECT ip, MAX(country), method, path, COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errs,
			MAX(ts)
		FROM traffic_events
		WHERE ts >= ?
		GROUP BY ip, method, path
		ORDER BY errs DESC, cnt DESC
		LIMIT 100
	`, since)
	if err == nil {
		defer alertRows.Close()
		for alertRows.Next() {
			var ip, country, m, p string
			var cnt, errs, lastTs int64
			if alertRows.Scan(&ip, &country, &m, &p, &cnt, &errs, &lastTs) != nil {
				continue
			}
			ok, label, _ := s.classifySensitive(m, p)
			if !ok || (cnt < 5 && errs < 3) {
				continue
			}
			tone := "warning"
			if errs >= 3 || cnt >= 15 {
				tone = "danger"
			}
			resp.Alerts = append(resp.Alerts, AlertItem{
				IP:             ip,
				Country:        country,
				Method:         m,
				Path:           p,
				SensitiveLabel: label,
				Tone:           tone,
				Count:          cnt,
				Errors:         errs,
				LastSeen:       time.Unix(lastTs, 0).UTC().Format(time.RFC3339),
			})
			if len(resp.Alerts) >= 10 {
				break
			}
		}
	}
	if resp.Alerts == nil {
		resp.Alerts = []AlertItem{}
	}
	return resp, nil
}

func (s *Store) Paths(ctx context.Context, rangeCode, kind string, limit int) (PathsResponse, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rng := resolveRange(rangeCode)
	since := time.Now().Unix() - rng.Seconds
	args := []any{since}
	where := "WHERE ts >= ?"
	if kind != "" {
		where += " AND kind = ?"
		args = append(args, kind)
	}
	var resp PathsResponse
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+where, args...).Scan(&resp.Total)
	qArgs := append(append([]any{}, args...), limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT method, path, kind, COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errs,
			COALESCE(AVG(latency_ms), 0) AS avg_ms,
			COALESCE(MAX(latency_ms), 0) AS max_ms
		FROM traffic_events `+where+`
		GROUP BY method, path, kind
		ORDER BY cnt DESC
		LIMIT ?
	`, qArgs...)
	if err != nil {
		return resp, err
	}
	defer rows.Close()
	for rows.Next() {
		var item PathStat
		var maxMs int64
		if err := rows.Scan(&item.Method, &item.Path, &item.Kind, &item.Count, &item.Errors, &item.AvgMs, &maxMs); err != nil {
			continue
		}
		item.KindLabel = KindLabel(item.Kind)
		if ok, label, tone := s.classifySensitive(item.Method, item.Path); ok {
			item.Sensitive = true
			item.SensitiveLabel = label
			item.SensitiveTone = tone
		}
		item.AvgMs = math.Round(item.AvgMs*10) / 10
		item.P95Ms = maxMs
		if item.Count > 0 {
			item.ErrorRate = math.Round((float64(item.Errors)*100/float64(item.Count))*100) / 100
		}
		if resp.Total > 0 {
			item.Share = math.Round((float64(item.Count)*100/float64(resp.Total))*100) / 100
		}
		resp.Items = append(resp.Items, item)
	}
	if resp.Items == nil {
		resp.Items = []PathStat{}
	}
	return resp, nil
}

func (s *Store) Clients(ctx context.Context, rangeCode, kind string, limit int) (ClientsResponse, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rng := resolveRange(rangeCode)
	since := time.Now().Unix() - rng.Seconds
	args := []any{since}
	where := "WHERE ts >= ?"
	if kind != "" {
		where += " AND kind = ?"
		args = append(args, kind)
	}
	var resp ClientsResponse
	var total int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+where, args...).Scan(&total)

	ipArgs := append(append([]any{}, args...), limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT ip, MAX(country), COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0),
			MAX(ts)
		FROM traffic_events `+where+`
		GROUP BY ip
		ORDER BY cnt DESC
		LIMIT ?
	`, ipArgs...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it IPStat
			var lastTs int64
			if rows.Scan(&it.IP, &it.Country, &it.Count, &it.Errors, &lastTs) == nil {
				it.LastSeen = time.Unix(lastTs, 0).UTC().Format(time.RFC3339)
				resp.IPs = append(resp.IPs, it)
			}
		}
	}

	uaArgs := append(append([]any{}, args...), limit)
	uaRows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(ua, ''), '(empty)') AS ua_val, COUNT(*) AS cnt
		FROM traffic_events `+where+`
		GROUP BY ua_val
		ORDER BY cnt DESC
		LIMIT ?
	`, uaArgs...)
	if err == nil {
		defer uaRows.Close()
		for uaRows.Next() {
			var it UAStat
			if uaRows.Scan(&it.UA, &it.Count) == nil {
				if total > 0 {
					it.Share = math.Round((float64(it.Count)*100/float64(total))*100) / 100
				}
				resp.UAs = append(resp.UAs, it)
			}
		}
	}
	if resp.IPs == nil {
		resp.IPs = []IPStat{}
	}
	if resp.UAs == nil {
		resp.UAs = []UAStat{}
	}
	return resp, nil
}

type LogFilter struct {
	Range         string
	Kind          string
	Day           string
	Path          string
	IP            string
	Status        string
	SensitiveOnly bool
	Page          int
	PerPage       int
	Limit         int
}

func parseDayBounds(day string) (startUnix, endUnix int64, ok bool) {
	trimmed := strings.TrimSpace(day)
	if len(trimmed) != len("2006-01-02") {
		return 0, 0, false
	}
	t, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return 0, 0, false
	}
	utc := t.UTC()
	return utc.Unix(), utc.Add(24 * time.Hour).Unix(), true
}

func (s *Store) Days(ctx context.Context, kind string) (DaysResponse, error) {
	var args []any
	where := ""
	if kind != "" {
		where = "WHERE kind = ?"
		args = append(args, kind)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT date(ts, 'unixepoch') AS day,
			COUNT(*) AS total,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errors,
			COUNT(DISTINCT ip) AS unique_ips,
			COALESCE(SUM(bytes), 0) AS total_bytes
		FROM traffic_events `+where+`
		GROUP BY day
		ORDER BY day DESC
	`, args...)
	if err != nil {
		return DaysResponse{Items: []DayStat{}}, err
	}
	defer rows.Close()
	var items []DayStat
	for rows.Next() {
		var it DayStat
		if err := rows.Scan(&it.Day, &it.Total, &it.Errors, &it.UniqueIPs, &it.TotalBytes); err == nil {
			items = append(items, it)
		}
	}
	if items == nil {
		items = []DayStat{}
	}
	return DaysResponse{Items: items}, nil
}

func (s *Store) DeleteDay(ctx context.Context, day string) (int64, error) {
	startUnix, endUnix, ok := parseDayBounds(day)
	if !ok {
		return 0, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM traffic_events WHERE ts >= ? AND ts < ?`, startUnix, endUnix)
	if err != nil {
		return 0, err
	}
	deleted, _ := res.RowsAffected()
	return deleted, nil
}

func (s *Store) Logs(ctx context.Context, f LogFilter) (LogsResponse, error) {
	perPage := f.PerPage
	if perPage <= 0 {
		perPage = f.Limit
	}
	if perPage <= 0 || perPage > 200 {
		perPage = 50
	}
	page := f.Page
	if page <= 0 {
		page = 1
	}

	var clauses []string
	var args []any
	if day := strings.TrimSpace(f.Day); day != "" {
		startUnix, endUnix, ok := parseDayBounds(day)
		if !ok {
			return LogsResponse{Items: []EventLog{}, Page: page, PerPage: perPage}, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
		}
		clauses = append(clauses, "ts >= ? AND ts < ?")
		args = append(args, startUnix, endUnix)
	} else {
		rng := resolveRange(f.Range)
		since := time.Now().Unix() - rng.Seconds
		clauses = append(clauses, "ts >= ?")
		args = append(args, since)
	}

	if f.Kind != "" {
		clauses = append(clauses, "kind = ?")
		args = append(args, f.Kind)
	}
	if p := strings.TrimSpace(f.Path); p != "" {
		clauses = append(clauses, "path LIKE ?")
		args = append(args, "%"+p+"%")
	}
	if ip := strings.TrimSpace(f.IP); ip != "" {
		clauses = append(clauses, "ip LIKE ?")
		args = append(args, "%"+ip+"%")
	}
	switch strings.TrimSpace(f.Status) {
	case "2xx":
		clauses = append(clauses, "status >= 200 AND status < 300")
	case "3xx":
		clauses = append(clauses, "status >= 300 AND status < 400")
	case "4xx":
		clauses = append(clauses, "status >= 400 AND status < 500")
	case "5xx":
		clauses = append(clauses, "status >= 500")
	}
	if f.SensitiveOnly {
		s.mu.RLock()
		rules := append([]SensitiveRule(nil), s.rules...)
		s.mu.RUnlock()
		if len(rules) == 0 {
			return LogsResponse{Items: []EventLog{}, Page: page, PerPage: perPage}, nil
		}
		var sensParts []string
		for _, rule := range rules {
			if rule.Method != "" {
				sensParts = append(sensParts, "(method = ? AND path = ?)")
				args = append(args, rule.Method, rule.Path)
			} else {
				sensParts = append(sensParts, "path = ?")
				args = append(args, rule.Path)
			}
		}
		clauses = append(clauses, "("+strings.Join(sensParts, " OR ")+")")
	}

	where := strings.Join(clauses, " AND ")
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events WHERE `+where, args...).Scan(&total); err != nil {
		return LogsResponse{Items: []EventLog{}, Page: page, PerPage: perPage}, err
	}

	offset := (page - 1) * perPage
	qArgs := append(append([]any{}, args...), perPage, offset)
	query := `SELECT id, ts, method, path, kind, status, latency_ms, bytes, ip, country, ua, request_id
		FROM traffic_events
		WHERE ` + where + `
		ORDER BY id DESC
		LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, query, qArgs...)
	if err != nil {
		return LogsResponse{Items: []EventLog{}, Total: total, Page: page, PerPage: perPage}, err
	}
	defer rows.Close()
	var items []EventLog
	for rows.Next() {
		var it EventLog
		var ts int64
		if err := rows.Scan(&it.ID, &ts, &it.Method, &it.Path, &it.Kind, &it.Status, &it.LatencyMs, &it.Bytes, &it.IP, &it.Country, &it.UA, &it.RequestID); err != nil {
			continue
		}
		it.Time = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		it.KindLabel = KindLabel(it.Kind)
		it.StatusTone = StatusTone(it.Status)
		if ok, label, tone := s.classifySensitive(it.Method, it.Path); ok {
			it.Sensitive = true
			it.SensitiveLabel = label
			it.SensitiveTone = tone
		}
		items = append(items, it)
	}
	if items == nil {
		items = []EventLog{}
	}
	return LogsResponse{
		Items:   items,
		Total:   total,
		Page:    page,
		PerPage: perPage,
		HasPrev: page > 1,
		HasNext: int64(offset+len(items)) < total,
	}, nil
}
