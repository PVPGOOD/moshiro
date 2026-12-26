package traffic

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"
)

const rollupSchema = `
CREATE TABLE IF NOT EXISTS traffic_rollup_minutely (
	bucket_ts INTEGER NOT NULL,
	method TEXT NOT NULL,
	path TEXT NOT NULL,
	kind TEXT NOT NULL,
	status_class TEXT NOT NULL,
	ip TEXT NOT NULL,
	country TEXT NOT NULL DEFAULT '',
	req_count INTEGER NOT NULL DEFAULT 0,
	err_count INTEGER NOT NULL DEFAULT 0,
	bytes_sum INTEGER NOT NULL DEFAULT 0,
	req_bytes_sum INTEGER NOT NULL DEFAULT 0,
	latency_sum INTEGER NOT NULL DEFAULT 0,
	latency_max INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (bucket_ts, method, path, kind, status_class, ip)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_traffic_rollup_ts ON traffic_rollup_minutely(bucket_ts);
CREATE INDEX IF NOT EXISTS idx_traffic_rollup_ip_ts ON traffic_rollup_minutely(ip, bucket_ts);
`

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}

// isLowSignalNoise reports whether an event is pure routine noise that should be aggregated
// in traffic_rollup_minutely without bloating the raw traffic_events table.
func isLowSignalNoise(ev Event) bool {
	if ev.Status >= 400 {
		return false
	}
	if ev.Kind == KindAsset {
		return true
	}
	if ev.Path == "/api/healthz" || ev.Path == "/api/v1/display/healthz" || ev.Path == "/api/v1/admin/healthz" {
		return true
	}
	return false
}

type rollupKey struct {
	bucket      int64
	method      string
	path        string
	kind        string
	statusClass string
	ip          string
}

type rollupAcc struct {
	country     string
	reqCount    int64
	errCount    int64
	bytesSum    int64
	reqBytesSum int64
	latencySum  int64
	latencyMax  int64
}

func upsertRollups(ctx context.Context, tx *sql.Tx, batch []Event) error {
	agg := make(map[rollupKey]*rollupAcc, len(batch)/2+1)
	for _, ev := range batch {
		bTS := ev.Ts - (ev.Ts % 60)
		k := rollupKey{
			bucket:      bTS,
			method:      ev.Method,
			path:        ev.Path,
			kind:        ev.Kind,
			statusClass: statusClass(ev.Status),
			ip:          ev.IP,
		}
		a := agg[k]
		if a == nil {
			a = &rollupAcc{country: ev.Country}
			agg[k] = a
		}
		if a.country == "" && ev.Country != "" {
			a.country = ev.Country
		}
		a.reqCount++
		if ev.Status >= 400 {
			a.errCount++
		}
		a.bytesSum += ev.Bytes
		a.reqBytesSum += ev.ReqBytes
		a.latencySum += ev.LatencyMs
		if ev.LatencyMs > a.latencyMax {
			a.latencyMax = ev.LatencyMs
		}
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO traffic_rollup_minutely (
			bucket_ts, method, path, kind, status_class, ip, country,
			req_count, err_count, bytes_sum, req_bytes_sum, latency_sum, latency_max
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket_ts, method, path, kind, status_class, ip) DO UPDATE SET
			country       = CASE WHEN excluded.country <> '' THEN excluded.country ELSE country END,
			req_count     = req_count + excluded.req_count,
			err_count     = err_count + excluded.err_count,
			bytes_sum     = bytes_sum + excluded.bytes_sum,
			req_bytes_sum = req_bytes_sum + excluded.req_bytes_sum,
			latency_sum   = latency_sum + excluded.latency_sum,
			latency_max   = MAX(latency_max, excluded.latency_max)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, a := range agg {
		if _, err := stmt.ExecContext(ctx,
			k.bucket, k.method, k.path, k.kind, k.statusClass, k.ip, a.country,
			a.reqCount, a.errCount, a.bytesSum, a.reqBytesSum, a.latencySum, a.latencyMax,
		); err != nil {
			return err
		}
	}
	return nil
}

// RollupPoint is one bucket in a multi-granularity traffic series.
type RollupPoint struct {
	TS            int64   `json:"ts"`
	Requests      int64   `json:"requests"`
	Errors        int64   `json:"errors"`
	SensitiveHits int64   `json:"sensitive_hits"`
	BytesOut      int64   `json:"bytes_out"`
	BytesIn       int64   `json:"bytes_in"`
	AvgLatencyMS  float64 `json:"avg_latency_ms"`
	MaxLatencyMS  int64   `json:"max_latency_ms"`
}

// RollupFilter configures multi-granularity queries against traffic_rollup_minutely.
type RollupFilter struct {
	FromTS       int64
	ToTS         int64
	StepSec      int64
	Kind         string
	IP           string
	PathContains string
	IncludeNoise bool
}

// QueryRollupSeries returns exact aggregated traffic buckets across any step (60/300/900/3600/86400s).
func (s *Store) QueryRollupSeries(ctx context.Context, f RollupFilter) ([]RollupPoint, error) {
	if s == nil {
		return []RollupPoint{}, nil
	}
	step := f.StepSec
	if step < 60 {
		step = 60
	}
	where := `WHERE bucket_ts >= ? AND bucket_ts <= ?`
	args := []any{f.FromTS, f.ToTS}
	if k := strings.TrimSpace(f.Kind); k != "" {
		where += ` AND kind = ?`
		args = append(args, k)
	}
	if ip := strings.TrimSpace(f.IP); ip != "" {
		where += ` AND ip = ?`
		args = append(args, ip)
	}
	if pf := strings.TrimSpace(f.PathContains); pf != "" {
		where += ` AND path LIKE ?`
		args = append(args, "%"+pf+"%")
	}
	if !f.IncludeNoise {
		where += ` AND NOT (status_class = '2xx' AND (kind = 'asset' OR path IN ('/api/healthz', '/api/v1/display/healthz', '/api/v1/admin/healthz')))`
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, method, path, req_count, err_count, bytes_sum, req_bytes_sum, latency_sum, latency_max
		FROM traffic_rollup_minutely `+where+` ORDER BY bucket_ts ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byTS := make(map[int64]*RollupPoint)
	latSum := make(map[int64]int64)
	for rows.Next() {
		var bTS, cnt, errs, bOut, bIn, lSum, lMax int64
		var method, path string
		if err := rows.Scan(&bTS, &method, &path, &cnt, &errs, &bOut, &bIn, &lSum, &lMax); err != nil {
			return nil, err
		}
		bk := bTS - (bTS % step)
		pt := byTS[bk]
		if pt == nil {
			pt = &RollupPoint{TS: bk}
			byTS[bk] = pt
		}
		pt.Requests += cnt
		pt.Errors += errs
		if ok, _, _ := s.classifySensitive(method, path); ok {
			pt.SensitiveHits += cnt
		}
		pt.BytesOut += bOut
		pt.BytesIn += bIn
		latSum[bk] += lSum
		if lMax > pt.MaxLatencyMS {
			pt.MaxLatencyMS = lMax
		}
	}
	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]RollupPoint, 0, len(keys))
	for _, k := range keys {
		pt := byTS[k]
		if pt.Requests > 0 {
			pt.AvgLatencyMS = math.Round(float64(latSum[k])*10/float64(pt.Requests)) / 10
		}
		out = append(out, *pt)
	}
	return out, rows.Err()
}

// SuspiciousIP describes an IP flagged by historical traffic rollup analysis.
type SuspiciousIP struct {
	IP            string   `json:"ip"`
	Country       string   `json:"country,omitempty"`
	Requests      int64    `json:"requests"`
	Errors        int64    `json:"errors"`
	ErrorRate     float64  `json:"error_rate"`
	SensitiveHits int64    `json:"sensitive_hits"`
	ServerErrors  int64    `json:"server_errors"`
	Paths         []string `json:"paths"`
	FirstSeen     string   `json:"first_seen"`
	LastSeen      string   `json:"last_seen"`
	Reasons       []string `json:"reasons"`
}

// QuerySuspiciousHistory scans traffic_rollup_minutely across long windows without being blinded by routine noise.
func (s *Store) QuerySuspiciousHistory(ctx context.Context, fromTS, toTS, minHits, minErrors int64, limit int) ([]SuspiciousIP, error) {
	if s == nil {
		return []SuspiciousIP{}, nil
	}
	if minHits <= 0 {
		minHits = 10
	}
	if minErrors <= 0 {
		minErrors = 3
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ip, country, method, path, status_class, bucket_ts, req_count, err_count
		FROM traffic_rollup_minutely
		WHERE bucket_ts >= ? AND bucket_ts <= ?
	`, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type acc struct {
		country  string
		reqs     int64
		errs     int64
		sens     int64
		s5xx     int64
		firstTS  int64
		lastTS   int64
		pathHits map[string]int64
	}
	byIP := make(map[string]*acc)
	for rows.Next() {
		var ip, country, method, path, sc string
		var bTS, cnt, errs int64
		if err := rows.Scan(&ip, &country, &method, &path, &sc, &bTS, &cnt, &errs); err != nil {
			return nil, err
		}
		if ip == "" {
			continue
		}
		a := byIP[ip]
		if a == nil {
			a = &acc{country: country, firstTS: bTS, lastTS: bTS, pathHits: make(map[string]int64)}
			byIP[ip] = a
		}
		if a.country == "" && country != "" {
			a.country = country
		}
		a.reqs += cnt
		a.errs += errs
		if sc == "5xx" {
			a.s5xx += cnt
		}
		if ok, _, _ := s.classifySensitive(method, path); ok {
			a.sens += cnt
		}
		if bTS < a.firstTS {
			a.firstTS = bTS
		}
		if bTS > a.lastTS {
			a.lastTS = bTS
		}
		a.pathHits[method+" "+path] += cnt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]SuspiciousIP, 0)
	for ip, a := range byIP {
		var reasons []string
		errRate := 0.0
		if a.reqs > 0 {
			errRate = math.Round(float64(a.errs)*10000/float64(a.reqs)) / 100
		}
		if a.sens >= 5 && a.errs >= minErrors {
			reasons = append(reasons, "sensitive_burst")
		}
		if a.errs >= minErrors && errRate >= 30 {
			reasons = append(reasons, "high_error_scan")
		}
		if a.s5xx >= 3 {
			reasons = append(reasons, "server_error_spike")
		}
		if a.reqs >= minHits*10 && a.errs >= 1 {
			reasons = append(reasons, "high_frequency")
		}
		if len(reasons) == 0 {
			continue
		}
		type pk struct {
			p string
			c int64
		}
		plist := make([]pk, 0, len(a.pathHits))
		for p, c := range a.pathHits {
			plist = append(plist, pk{p, c})
		}
		sort.Slice(plist, func(i, j int) bool { return plist[i].c > plist[j].c })
		topPaths := make([]string, 0, 5)
		for i := 0; i < len(plist) && i < 5; i++ {
			topPaths = append(topPaths, plist[i].p)
		}
		out = append(out, SuspiciousIP{
			IP:            ip,
			Country:       a.country,
			Requests:      a.reqs,
			Errors:        a.errs,
			ErrorRate:     errRate,
			SensitiveHits: a.sens,
			ServerErrors:  a.s5xx,
			Paths:         topPaths,
			FirstSeen:     time.Unix(a.firstTS, 0).UTC().Format(time.RFC3339),
			LastSeen:      time.Unix(a.lastTS, 0).UTC().Format(time.RFC3339),
			Reasons:       reasons,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SensitiveHits != out[j].SensitiveHits {
			return out[i].SensitiveHits > out[j].SensitiveHits
		}
		if out[i].Errors != out[j].Errors {
			return out[i].Errors > out[j].Errors
		}
		return out[i].Requests > out[j].Requests
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
