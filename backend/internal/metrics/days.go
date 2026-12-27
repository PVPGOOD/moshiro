package metrics

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DaySummary reports stored row counts for one UTC calendar day across all metrics tables.
type DaySummary struct {
	Day            string `json:"day"`
	TelemetryCount int64  `json:"telemetry_count"`
	HealthCount    int64  `json:"health_count"`
	AnomalyCount   int64  `json:"anomaly_count"`
	ProcCount      int64  `json:"proc_count"`
	ProbeCount     int64  `json:"probe_count"`
	DiagCount      int64  `json:"diag_count"`
	Total          int64  `json:"total"`
}

// DeleteDayResult reports deleted row counts per table for one UTC calendar day.
type DeleteDayResult struct {
	Day            string `json:"day"`
	TelemetryCount int64  `json:"telemetry_count"`
	HealthCount    int64  `json:"health_count"`
	AnomalyCount   int64  `json:"anomaly_count"`
	ProcCount      int64  `json:"proc_count"`
	ProbeCount     int64  `json:"probe_count"`
	DiagCount      int64  `json:"diag_count"`
	Total          int64  `json:"total"`
}

// ParseDayWindow converts a YYYY-MM-DD calendar date into an inclusive [fromTS, toTS] Unix range.
// tzOffsetMin shifts the calendar day boundary (e.g., 480 for UTC+8).
func ParseDayWindow(day string, tzOffsetMin int) (fromTS, toTS int64, ok bool) {
	startUTC, endUTC, valid := parseDayUTC(day)
	if !valid {
		return 0, 0, false
	}
	shift := int64(tzOffsetMin) * 60
	return startUTC - shift, endUTC - shift - 1, true
}

func parseDayUTC(day string) (startUnix, endUnix int64, ok bool) {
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

// ListDays summarizes stored telemetry, mutual probe, and diagnostic counts grouped by UTC day.
func (s *Store) ListDays(ctx context.Context) ([]DaySummary, error) {
	if s == nil {
		return []DaySummary{}, nil
	}
	byDay := make(map[string]*DaySummary)
	get := func(d string) *DaySummary {
		if cur, ok := byDay[d]; ok {
			return cur
		}
		cur := &DaySummary{Day: d}
		byDay[d] = cur
		return cur
	}
	scanCounts := func(query string, apply func(*DaySummary, int64)) error {
		rows, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var day string
			var cnt int64
			if err := rows.Scan(&day, &cnt); err == nil && day != "" {
				apply(get(day), cnt)
			}
		}
		return rows.Err()
	}
	if err := scanCounts(`SELECT date(bucket_ts, 'unixepoch') AS d, COUNT(*) FROM node_telemetry_hourly GROUP BY d`, func(s *DaySummary, n int64) { s.TelemetryCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(ts, 'unixepoch') AS d, COUNT(*) FROM node_health_samples GROUP BY d`, func(s *DaySummary, n int64) { s.HealthCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(ts, 'unixepoch') AS d, COUNT(*) FROM node_anomaly_events GROUP BY d`, func(s *DaySummary, n int64) { s.AnomalyCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(ts, 'unixepoch') AS d, COUNT(*) FROM proc_snapshot_hot GROUP BY d`, func(s *DaySummary, n int64) { s.ProcCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(chunk_ts, 'unixepoch') AS d, SUM(count) FROM proc_snapshot_chunks GROUP BY d`, func(s *DaySummary, n int64) { s.ProcCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(ts, 'unixepoch') AS d, COUNT(*) FROM probe_history GROUP BY d`, func(s *DaySummary, n int64) { s.ProbeCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(bucket_ts, 'unixepoch') AS d, COUNT(*) FROM probe_light_hourly GROUP BY d`, func(s *DaySummary, n int64) { s.ProbeCount += n }); err != nil {
		return nil, err
	}
	if err := scanCounts(`SELECT date(ts, 'unixepoch') AS d, COUNT(*) FROM diag_history GROUP BY d`, func(s *DaySummary, n int64) { s.DiagCount += n }); err != nil {
		return nil, err
	}
	out := make([]DaySummary, 0, len(byDay))
	for _, item := range byDay {
		item.Total = item.TelemetryCount + item.HealthCount + item.AnomalyCount + item.ProcCount + item.ProbeCount + item.DiagCount
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day > out[j].Day })
	return out, nil
}

// DeleteDay removes all telemetry, mutual probe, and diagnostic history rows within a UTC day.
func (s *Store) DeleteDay(ctx context.Context, day string) (DeleteDayResult, error) {
	startUnix, endUnix, ok := parseDayUTC(day)
	if !ok {
		return DeleteDayResult{}, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
	}
	if s == nil {
		return DeleteDayResult{Day: strings.TrimSpace(day)}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DeleteDayResult{}, err
	}
	execCount := func(query string) (int64, error) {
		res, err := tx.ExecContext(ctx, query, startUnix, endUnix)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_telemetry_raw WHERE ts >= ? AND ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_telemetry_minutely WHERE bucket_ts >= ? AND bucket_ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM telemetry_minutely_chunks WHERE chunk_ts >= ? AND chunk_ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	procHotN, err := execCount(`DELETE FROM proc_snapshot_hot WHERE ts >= ? AND ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	procChunkN, err := execCount(`DELETE FROM proc_snapshot_chunks WHERE chunk_ts >= ? AND chunk_ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	procN := procHotN + procChunkN
	healthN, err := execCount(`DELETE FROM node_health_samples WHERE ts >= ? AND ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	anomalyN, err := execCount(`DELETE FROM node_anomaly_events WHERE ts >= ? AND ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_traffic_minutely WHERE bucket_ts >= ? AND bucket_ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	telN, err := execCount(`DELETE FROM node_telemetry_hourly WHERE bucket_ts >= ? AND bucket_ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_light_raw WHERE ts >= ? AND ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_light_minutely WHERE bucket_ts >= ? AND bucket_ts < ?`, startUnix, endUnix); err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	lightN, err := execCount(`DELETE FROM probe_light_hourly WHERE bucket_ts >= ? AND bucket_ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	probeN, err := execCount(`DELETE FROM probe_history WHERE ts >= ? AND ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	probeN += lightN
	diagN, err := execCount(`DELETE FROM diag_history WHERE ts >= ? AND ts < ?`)
	if err != nil {
		_ = tx.Rollback()
		return DeleteDayResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return DeleteDayResult{}, err
	}
	return DeleteDayResult{
		Day:            strings.TrimSpace(day),
		TelemetryCount: telN,
		HealthCount:    healthN,
		AnomalyCount:   anomalyN,
		ProcCount:      procN,
		ProbeCount:     probeN,
		DiagCount:      diagN,
		Total:          telN + healthN + anomalyN + procN + probeN + diagN,
	}, nil
}
