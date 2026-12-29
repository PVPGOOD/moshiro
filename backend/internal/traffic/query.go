package traffic

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Filter holds unified criteria shared by summary, paths, clients, days, logs, and deletion APIs.
type Filter struct {
	Range         string
	Kind          string
	Day           string
	Method        string
	Path          string
	PathExact     bool
	IP            string
	IPExact       bool
	UA            string
	RequestID     string
	Status        string
	SensitiveOnly bool
	Query         string
	Sort          string
	Order         string
	Page          int
	PerPage       int
	Limit         int
}

// LogFilter keeps backwards-compatible field names for internal and MCP callers.
type LogFilter struct {
	Range         string
	Kind          string
	Day           string
	Method        string
	Path          string
	PathExact     bool
	IP            string
	IPExact       bool
	UA            string
	RequestID     string
	Status        string
	SensitiveOnly bool
	Page          int
	PerPage       int
	Limit         int
}

func (f LogFilter) toFilter() Filter {
	return Filter{
		Range:         f.Range,
		Kind:          f.Kind,
		Day:           f.Day,
		Method:        f.Method,
		Path:          f.Path,
		PathExact:     f.PathExact,
		IP:            f.IP,
		IPExact:       f.IPExact,
		UA:            f.UA,
		RequestID:     f.RequestID,
		Status:        f.Status,
		SensitiveOnly: f.SensitiveOnly,
		Page:          f.Page,
		PerPage:       f.PerPage,
		Limit:         f.Limit,
	}
}

// DeleteFilter defines scoped deletion criteria for traffic logs and optional minutely rollups.
type DeleteFilter struct {
	Filter
	IDs           []int64
	IncludeRollup *bool
	DryRun        bool
}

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

func parseStatusFilter(raw string) (class string, exact int, hasExact bool, err error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return "", 0, false, nil
	case "2xx", "3xx", "4xx", "5xx":
		return s, 0, false, nil
	default:
		code, convErr := strconv.Atoi(s)
		if convErr != nil || code < 100 || code > 599 {
			return "", 0, false, fmt.Errorf("invalid status format")
		}
		return "", code, true, nil
	}
}

func (s *Store) sensitiveClause(args *[]any) string {
	s.mu.RLock()
	rules := append([]SensitiveRule(nil), s.rules...)
	s.mu.RUnlock()
	if len(rules) == 0 {
		return "1 = 0"
	}
	parts := make([]string, 0, len(rules))
	for _, rule := range rules {
		if rule.Method != "" {
			parts = append(parts, "(method = ? AND path = ?)")
			*args = append(*args, rule.Method, rule.Path)
		} else {
			parts = append(parts, "path = ?")
			*args = append(*args, rule.Path)
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func (s *Store) buildEventWhere(f Filter, includeTime bool, defaultRange bool) (where string, args []any, rng RangeOption, day string, err error) {
	var clauses []string
	rng = resolveRange(f.Range)
	day = strings.TrimSpace(f.Day)

	if includeTime {
		if day != "" {
			startUnix, endUnix, ok := parseDayBounds(day)
			if !ok {
				return "", nil, rng, day, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
			}
			clauses = append(clauses, "ts >= ? AND ts < ?")
			args = append(args, startUnix, endUnix)
		} else if defaultRange || strings.TrimSpace(f.Range) != "" {
			since := time.Now().Unix() - rng.Seconds
			clauses = append(clauses, "ts >= ?")
			args = append(args, since)
		}
	}

	if k := strings.TrimSpace(f.Kind); k != "" {
		clauses = append(clauses, "kind = ?")
		args = append(args, k)
	}
	if m := strings.ToUpper(strings.TrimSpace(f.Method)); m != "" {
		clauses = append(clauses, "method = ?")
		args = append(args, m)
	}
	if p := strings.TrimSpace(f.Path); p != "" {
		if f.PathExact {
			clauses = append(clauses, "path = ?")
			args = append(args, p)
		} else {
			clauses = append(clauses, "path LIKE ?")
			args = append(args, "%"+p+"%")
		}
	}
	if ip := strings.TrimSpace(f.IP); ip != "" {
		if f.IPExact {
			clauses = append(clauses, "ip = ?")
			args = append(args, ip)
		} else {
			clauses = append(clauses, "ip LIKE ?")
			args = append(args, "%"+ip+"%")
		}
	}
	if ua := strings.TrimSpace(f.UA); ua != "" {
		clauses = append(clauses, "ua LIKE ?")
		args = append(args, "%"+ua+"%")
	}
	if rid := strings.TrimSpace(f.RequestID); rid != "" {
		clauses = append(clauses, "request_id = ?")
		args = append(args, rid)
	}
	sc, exact, hasExact, sErr := parseStatusFilter(f.Status)
	if sErr != nil {
		return "", nil, rng, day, sErr
	}
	if hasExact {
		clauses = append(clauses, "status = ?")
		args = append(args, exact)
	} else {
		switch sc {
		case "2xx":
			clauses = append(clauses, "status >= 200 AND status < 300")
		case "3xx":
			clauses = append(clauses, "status >= 300 AND status < 400")
		case "4xx":
			clauses = append(clauses, "status >= 400 AND status < 500")
		case "5xx":
			clauses = append(clauses, "status >= 500")
		}
	}
	if f.SensitiveOnly {
		clauses = append(clauses, s.sensitiveClause(&args))
	}
	if len(clauses) == 0 {
		return "", args, rng, day, nil
	}
	return "WHERE " + strings.Join(clauses, " AND "), args, rng, day, nil
}

func (s *Store) buildRollupWhere(f Filter) (where string, args []any, applicable bool, err error) {
	if strings.TrimSpace(f.UA) != "" || strings.TrimSpace(f.RequestID) != "" {
		return "", nil, false, nil
	}
	sc, _, hasExact, sErr := parseStatusFilter(f.Status)
	if sErr != nil {
		return "", nil, false, sErr
	}
	if hasExact {
		return "", nil, false, nil
	}

	var clauses []string
	day := strings.TrimSpace(f.Day)
	if day != "" {
		startUnix, endUnix, ok := parseDayBounds(day)
		if !ok {
			return "", nil, false, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
		}
		clauses = append(clauses, "bucket_ts >= ? AND bucket_ts < ?")
		args = append(args, startUnix, endUnix)
	} else if strings.TrimSpace(f.Range) != "" {
		rng := resolveRange(f.Range)
		since := time.Now().Unix() - rng.Seconds
		clauses = append(clauses, "bucket_ts >= ?")
		args = append(args, since)
	}
	if k := strings.TrimSpace(f.Kind); k != "" {
		clauses = append(clauses, "kind = ?")
		args = append(args, k)
	}
	if m := strings.ToUpper(strings.TrimSpace(f.Method)); m != "" {
		clauses = append(clauses, "method = ?")
		args = append(args, m)
	}
	if p := strings.TrimSpace(f.Path); p != "" {
		if f.PathExact {
			clauses = append(clauses, "path = ?")
			args = append(args, p)
		} else {
			clauses = append(clauses, "path LIKE ?")
			args = append(args, "%"+p+"%")
		}
	}
	if ip := strings.TrimSpace(f.IP); ip != "" {
		if f.IPExact {
			clauses = append(clauses, "ip = ?")
			args = append(args, ip)
		} else {
			clauses = append(clauses, "ip LIKE ?")
			args = append(args, "%"+ip+"%")
		}
	}
	if sc != "" {
		clauses = append(clauses, "status_class = ?")
		args = append(args, sc)
	}
	if f.SensitiveOnly {
		clauses = append(clauses, s.sensitiveClause(&args))
	}
	if len(clauses) == 0 {
		return "", args, true, nil
	}
	return "WHERE " + strings.Join(clauses, " AND "), args, true, nil
}

func (s *Store) Summary(ctx context.Context, rangeCode, kind string) (SummaryResponse, error) {
	return s.SummaryFiltered(ctx, Filter{Range: rangeCode, Kind: kind})
}

func (s *Store) SummaryFiltered(ctx context.Context, f Filter) (SummaryResponse, error) {
	where, args, rng, day, err := s.buildEventWhere(f, true, true)
	if err != nil {
		return SummaryResponse{
			Range:    rng.Code,
			Day:      day,
			Ranges:   RangeOptions(),
			Kinds:    KindOptions(),
			Methods:  MethodOptions(),
			Statuses: []StatusBucket{},
			Trend:    []TrendPoint{},
			Alerts:   []AlertItem{},
		}, err
	}

	var resp SummaryResponse
	resp.Range = rng.Code
	resp.Day = day
	resp.Ranges = RangeOptions()
	resp.Kinds = KindOptions()
	resp.Methods = MethodOptions()
	resp.SensitiveHint = s.sensitiveHint()

	var s2, s3, s4, s5 int64
	err = s.db.QueryRowContext(ctx, `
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

	windowSec := rng.Seconds
	if day != "" {
		windowSec = 86400
	}
	minutes := float64(windowSec) / 60.0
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

	// Time-series buckets (24 points for 1h/24h/single day, 28 points for 7d, 30 points for 30d).
	bucketSec := windowSec / 24
	if day == "" {
		if rng.Code == "7d" {
			bucketSec = rng.Seconds / 28
		} else if rng.Code == "30d" {
			bucketSec = 86400
		}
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

	// Detect high-frequency or failing sensitive endpoint calls per (ip, method, path) within active filter scope.
	alertRows, err := s.db.QueryContext(ctx, `
		SELECT ip, MAX(country), method, path, COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errs,
			MAX(ts)
		FROM traffic_events `+where+`
		GROUP BY ip, method, path
		ORDER BY errs DESC, cnt DESC
		LIMIT 100
	`, args...)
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
	return s.PathsFiltered(ctx, Filter{Range: rangeCode, Kind: kind, Limit: limit})
}

func (s *Store) PathsFiltered(ctx context.Context, f Filter) (PathsResponse, error) {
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

	where, args, _, _, err := s.buildEventWhere(f, true, true)
	if err != nil {
		return PathsResponse{Items: []PathStat{}, Page: page, PerPage: perPage}, err
	}

	var resp PathsResponse
	resp.Page = page
	resp.PerPage = perPage
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+where, args...).Scan(&resp.Total)

	listWhere := where
	listArgs := append([]any{}, args...)
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		if listWhere == "" {
			listWhere = "WHERE (path LIKE ? OR method LIKE ?)"
		} else {
			listWhere += " AND (path LIKE ? OR method LIKE ?)"
		}
		listArgs = append(listArgs, like, strings.ToUpper(like))
	}

	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM traffic_events `+listWhere+` GROUP BY method, path, kind)`, listArgs...).Scan(&resp.GroupTotal)

	orderCol := "cnt"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "errors":
		orderCol = "errs"
	case "error_rate":
		orderCol = "err_rate"
	case "avg_ms":
		orderCol = "avg_ms"
	case "max_ms", "p95_ms":
		orderCol = "max_ms"
	}
	orderDir := "DESC"
	if strings.EqualFold(strings.TrimSpace(f.Order), "asc") {
		orderDir = "ASC"
	}

	offset := (page - 1) * perPage
	qArgs := append(append([]any{}, listArgs...), perPage, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT method, path, kind, COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errs,
			(CAST(COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS REAL) / COUNT(*)) AS err_rate,
			COALESCE(AVG(latency_ms), 0) AS avg_ms,
			COALESCE(MAX(latency_ms), 0) AS max_ms
		FROM traffic_events `+listWhere+`
		GROUP BY method, path, kind
		ORDER BY `+orderCol+` `+orderDir+`, cnt DESC
		LIMIT ? OFFSET ?
	`, qArgs...)
	if err != nil {
		return resp, err
	}
	defer rows.Close()
	for rows.Next() {
		var item PathStat
		var errRatio float64
		var maxMs int64
		if err := rows.Scan(&item.Method, &item.Path, &item.Kind, &item.Count, &item.Errors, &errRatio, &item.AvgMs, &maxMs); err != nil {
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
		item.ErrorRate = math.Round(errRatio*10000) / 100
		if resp.Total > 0 {
			item.Share = math.Round((float64(item.Count)*100/float64(resp.Total))*100) / 100
		}
		resp.Items = append(resp.Items, item)
	}
	if resp.Items == nil {
		resp.Items = []PathStat{}
	}
	resp.HasPrev = page > 1
	resp.HasNext = int64(offset+len(resp.Items)) < resp.GroupTotal
	return resp, nil
}

func (s *Store) Clients(ctx context.Context, rangeCode, kind string, limit int) (ClientsResponse, error) {
	return s.ClientsFiltered(ctx, Filter{Range: rangeCode, Kind: kind, Limit: limit})
}

func (s *Store) ClientsFiltered(ctx context.Context, f Filter) (ClientsResponse, error) {
	perPage := f.PerPage
	if perPage <= 0 {
		perPage = f.Limit
	}
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	page := f.Page
	if page <= 0 {
		page = 1
	}

	where, args, _, _, err := s.buildEventWhere(f, true, true)
	if err != nil {
		return ClientsResponse{IPs: []IPStat{}, UAs: []UAStat{}, Page: page, PerPage: perPage}, err
	}

	var resp ClientsResponse
	resp.Page = page
	resp.PerPage = perPage
	var total int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+where, args...).Scan(&total)

	q := strings.TrimSpace(f.Query)
	ipWhere := where
	ipArgsBase := append([]any{}, args...)
	if q != "" {
		like := "%" + q + "%"
		if ipWhere == "" {
			ipWhere = "WHERE (ip LIKE ? OR country LIKE ?)"
		} else {
			ipWhere += " AND (ip LIKE ? OR country LIKE ?)"
		}
		ipArgsBase = append(ipArgsBase, like, like)
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT ip) FROM traffic_events `+ipWhere, ipArgsBase...).Scan(&resp.IPTotal)

	orderCol := "cnt"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "errors":
		orderCol = "errs"
	case "last_seen":
		orderCol = "last_ts"
	}
	orderDir := "DESC"
	if strings.EqualFold(strings.TrimSpace(f.Order), "asc") {
		orderDir = "ASC"
	}

	offset := (page - 1) * perPage
	ipArgs := append(append([]any{}, ipArgsBase...), perPage, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT ip, MAX(country), COUNT(*) AS cnt,
			COALESCE(SUM(CASE WHEN status >= 400 THEN 1 ELSE 0 END), 0) AS errs,
			MAX(ts) AS last_ts
		FROM traffic_events `+ipWhere+`
		GROUP BY ip
		ORDER BY `+orderCol+` `+orderDir+`, cnt DESC
		LIMIT ? OFFSET ?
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

	uaWhere := where
	uaArgsBase := append([]any{}, args...)
	if q != "" {
		like := "%" + q + "%"
		if uaWhere == "" {
			uaWhere = "WHERE COALESCE(NULLIF(ua, ''), '(empty)') LIKE ?"
		} else {
			uaWhere += " AND COALESCE(NULLIF(ua, ''), '(empty)') LIKE ?"
		}
		uaArgsBase = append(uaArgsBase, like)
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT COALESCE(NULLIF(ua, ''), '(empty)')) FROM traffic_events `+uaWhere, uaArgsBase...).Scan(&resp.UATotal)

	uaArgs := append(append([]any{}, uaArgsBase...), perPage)
	uaRows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(ua, ''), '(empty)') AS ua_val, COUNT(*) AS cnt
		FROM traffic_events `+uaWhere+`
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
	resp.HasPrev = page > 1
	resp.HasNext = int64(offset+len(resp.IPs)) < resp.IPTotal
	return resp, nil
}

func (s *Store) Days(ctx context.Context, kind string) (DaysResponse, error) {
	return s.DaysFiltered(ctx, Filter{Kind: kind})
}

func (s *Store) DaysFiltered(ctx context.Context, f Filter) (DaysResponse, error) {
	where, args, _, _, err := s.buildEventWhere(f, false, false)
	if err != nil {
		return DaysResponse{Items: []DayStat{}}, err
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
	deleted, _, err := s.DeleteDayDetailed(ctx, day)
	return deleted, err
}

func (s *Store) DeleteDayDetailed(ctx context.Context, day string) (eventsDeleted, rollupDeleted int64, err error) {
	startUnix, endUnix, ok := parseDayBounds(day)
	if !ok {
		return 0, 0, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM traffic_events WHERE ts >= ? AND ts < ?`, startUnix, endUnix)
	if err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	eventsDeleted, _ = res.RowsAffected()

	rRes, err := tx.ExecContext(ctx, `DELETE FROM traffic_rollup_minutely WHERE bucket_ts >= ? AND bucket_ts < ?`, startUnix, endUnix)
	if err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	rollupDeleted, _ = rRes.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	if eventsDeleted > 0 || rollupDeleted > 0 {
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
	}
	return eventsDeleted, rollupDeleted, nil
}

func hasDeleteScope(f Filter) bool {
	return strings.TrimSpace(f.Day) != "" ||
		strings.TrimSpace(f.Range) != "" ||
		strings.TrimSpace(f.Kind) != "" ||
		strings.TrimSpace(f.Method) != "" ||
		strings.TrimSpace(f.Path) != "" ||
		strings.TrimSpace(f.IP) != "" ||
		strings.TrimSpace(f.UA) != "" ||
		strings.TrimSpace(f.RequestID) != "" ||
		strings.TrimSpace(f.Status) != "" ||
		f.SensitiveOnly
}

func (s *Store) DeleteByFilter(ctx context.Context, f DeleteFilter) (DeleteResult, error) {
	res := DeleteResult{DryRun: f.DryRun}

	// Explicit ID batch deletion (never alters aggregate minutely rollups).
	if len(f.IDs) > 0 {
		seen := make(map[int64]bool, len(f.IDs))
		ids := make([]int64, 0, len(f.IDs))
		for _, id := range f.IDs {
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			return res, fmt.Errorf("empty delete scope")
		}
		if len(ids) > 500 {
			return res, fmt.Errorf("too many ids")
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		if f.DryRun {
			_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events WHERE id IN (`+placeholders+`)`, args...).Scan(&res.EventsDeleted)
			return res, nil
		}
		execRes, err := s.db.ExecContext(ctx, `DELETE FROM traffic_events WHERE id IN (`+placeholders+`)`, args...)
		if err != nil {
			return res, err
		}
		res.EventsDeleted, _ = execRes.RowsAffected()
		if res.EventsDeleted > 0 {
			_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
		}
		return res, nil
	}

	if !hasDeleteScope(f.Filter) {
		return res, fmt.Errorf("empty delete scope")
	}

	evWhere, evArgs, _, _, err := s.buildEventWhere(f.Filter, true, false)
	if err != nil {
		return res, err
	}
	rollupWhere, rollupArgs, rollupApplicable, err := s.buildRollupWhere(f.Filter)
	if err != nil {
		return res, err
	}
	res.RollupApplicable = rollupApplicable
	includeRollup := rollupApplicable
	if f.IncludeRollup != nil {
		includeRollup = rollupApplicable && *f.IncludeRollup
	}

	if f.DryRun {
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+evWhere, evArgs...).Scan(&res.EventsDeleted); err != nil {
			return res, err
		}
		if includeRollup {
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_rollup_minutely `+rollupWhere, rollupArgs...).Scan(&res.RollupDeleted); err != nil {
				return res, err
			}
		}
		return res, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	execRes, err := tx.ExecContext(ctx, `DELETE FROM traffic_events `+evWhere, evArgs...)
	if err != nil {
		_ = tx.Rollback()
		return res, err
	}
	res.EventsDeleted, _ = execRes.RowsAffected()

	if includeRollup {
		rRes, err := tx.ExecContext(ctx, `DELETE FROM traffic_rollup_minutely `+rollupWhere, rollupArgs...)
		if err != nil {
			_ = tx.Rollback()
			return res, err
		}
		res.RollupDeleted, _ = rRes.RowsAffected()
	}

	if err := tx.Commit(); err != nil {
		return res, err
	}
	if res.EventsDeleted > 0 || res.RollupDeleted > 0 {
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
	}
	return res, nil
}

func (s *Store) Logs(ctx context.Context, f LogFilter) (LogsResponse, error) {
	return s.LogsFiltered(ctx, f.toFilter())
}

func (s *Store) LogsFiltered(ctx context.Context, f Filter) (LogsResponse, error) {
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

	where, args, _, _, err := s.buildEventWhere(f, true, true)
	if err != nil {
		return LogsResponse{Items: []EventLog{}, Page: page, PerPage: perPage}, err
	}

	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events `+where, args...).Scan(&total); err != nil {
		return LogsResponse{Items: []EventLog{}, Page: page, PerPage: perPage}, err
	}

	offset := (page - 1) * perPage
	qArgs := append(append([]any{}, args...), perPage, offset)
	query := `SELECT id, ts, method, path, kind, status, latency_ms, bytes, ip, country, ua, request_id
		FROM traffic_events ` + where + `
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
