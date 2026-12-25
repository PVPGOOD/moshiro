package metrics

import (
	"context"
	"sort"
	"time"
)

type DiagSample struct {
	TaskID     int64
	Kind       string
	IPFamily   string
	Success    bool
	ErrorKind  string
	LatencyMS  float64
	TotalMS    float64
	PMTUBytes  int
	QUIC1200OK bool
	LossRate   float64
	Hops       int
	Reached    bool
	TS         int64
}

type DiagBucket struct {
	TS          int64   `json:"ts"`
	Runs        int     `json:"runs"`
	SuccessRuns int     `json:"success_runs"`
	SuccessRate float64 `json:"success_rate"`
	LatencyMS   float64 `json:"latency_ms"`
	TotalMS     float64 `json:"total_ms"`
	PMTUBytes   int     `json:"pmtu_bytes,omitempty"`
	LossRate    float64 `json:"loss_rate,omitempty"`
	Hops        int     `json:"hops,omitempty"`
}

type DiagScatter struct {
	TS         int64   `json:"ts"`
	Success    bool    `json:"success"`
	ErrorKind  string  `json:"error_kind,omitempty"`
	LatencyMS  float64 `json:"latency_ms"`
	PMTUBytes  int     `json:"pmtu_bytes,omitempty"`
	QUIC1200OK bool    `json:"quic_1200_ok,omitempty"`
	LossRate   float64 `json:"loss_rate,omitempty"`
	Hops       int     `json:"hops,omitempty"`
}

func (s *Store) RecordDiag(ctx context.Context, sample DiagSample) error {
	if s == nil || sample.TaskID <= 0 {
		return nil
	}
	ts := sample.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	okInt, q1200Int, reachInt := 0, 0, 0
	if sample.Success {
		okInt = 1
	}
	if sample.QUIC1200OK {
		q1200Int = 1
	}
	if sample.Reached {
		reachInt = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO diag_history (
			task_id, kind, ip_family, success, error_kind,
			latency_ms, total_ms, pmtu_bytes, quic_1200_ok,
			loss_rate, hops, reached, ts
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sample.TaskID, sample.Kind, sample.IPFamily, okInt, sample.ErrorKind,
		sample.LatencyMS, sample.TotalMS, sample.PMTUBytes, q1200Int,
		sample.LossRate, sample.Hops, reachInt, ts)
	return err
}

func (s *Store) QueryDiagActiveDays(ctx context.Context, taskID int64) ([]string, error) {
	if s == nil || taskID <= 0 {
		return nil, nil
	}
	cutoff := time.Now().UTC().Unix() - MaxWindowSec
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT ts - (ts % 86400) AS day_ts
		FROM diag_history
		WHERE task_id = ? AND ts >= ?
		ORDER BY day_ts ASC
	`, taskID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []string
	for rows.Next() {
		var dayTS int64
		if err := rows.Scan(&dayTS); err != nil {
			return nil, err
		}
		days = append(days, time.Unix(dayTS, 0).UTC().Format("2006-01-02"))
	}
	return days, rows.Err()
}

func (s *Store) QueryDiagHistory(ctx context.Context, taskID int64, fromTS, toTS int64) ([]DiagBucket, []DiagScatter, error) {
	series, scatter, _, err := s.queryDiagHistoryStep(ctx, taskID, fromTS, toTS, HourSeconds)
	return series, scatter, err
}

func (s *Store) QueryDiagHistoryAdaptive(ctx context.Context, taskID int64, fromTS, toTS int64) ([]DiagBucket, []DiagScatter, int, error) {
	step := ProbeStepForSpan(toTS - fromTS)
	return s.queryDiagHistoryStep(ctx, taskID, fromTS, toTS, step)
}

func (s *Store) queryDiagHistoryStep(ctx context.Context, taskID int64, fromTS, toTS, step int64) ([]DiagBucket, []DiagScatter, int, error) {
	if s == nil || taskID <= 0 {
		return nil, nil, int(step), nil
	}
	if step <= 0 {
		step = HourSeconds
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT success, error_kind, latency_ms, total_ms, pmtu_bytes, quic_1200_ok, loss_rate, hops, ts
		FROM diag_history
		WHERE task_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, taskID, fromTS, toTS)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	type acc struct {
		runs     int
		ok       int
		latSum   float64
		totalSum float64
		pmtuMin  int
		lossSum  float64
		hopsSum  int
	}
	bmap := make(map[int64]*acc)
	var scatter []DiagScatter

	for rows.Next() {
		var okInt, pmtu, q1200, hops int
		var errKind string
		var lat, tot, loss float64
		var ts int64
		if err := rows.Scan(&okInt, &errKind, &lat, &tot, &pmtu, &q1200, &loss, &hops, &ts); err != nil {
			return nil, nil, 0, err
		}
		ok := okInt != 0
		bk := ts - (ts % step)
		a := bmap[bk]
		if a == nil {
			a = &acc{}
			bmap[bk] = a
		}
		a.runs++
		a.lossSum += loss
		if ok {
			a.ok++
			a.latSum += lat
			a.totalSum += tot
			a.hopsSum += hops
			if pmtu > 0 && (a.pmtuMin == 0 || pmtu < a.pmtuMin) {
				a.pmtuMin = pmtu
			}
		}
		scatter = append(scatter, DiagScatter{
			TS:         ts,
			Success:    ok,
			ErrorKind:  errKind,
			LatencyMS:  round2(lat),
			PMTUBytes:  pmtu,
			QUIC1200OK: q1200 != 0,
			LossRate:   round4(loss),
			Hops:       hops,
		})
	}

	keys := make([]int64, 0, len(bmap))
	for k := range bmap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	series := make([]DiagBucket, 0, len(keys))
	for _, k := range keys {
		a := bmap[k]
		sr := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
		}
		denom := float64(a.ok)
		if denom == 0 {
			denom = 1
		}
		series = append(series, DiagBucket{
			TS:          k,
			Runs:        a.runs,
			SuccessRuns: a.ok,
			SuccessRate: sr,
			LatencyMS:   round2(a.latSum / denom),
			TotalMS:     round2(a.totalSum / denom),
			PMTUBytes:   a.pmtuMin,
			LossRate:    round4(a.lossSum / float64(a.runs)),
			Hops:        int(float64(a.hopsSum)/denom + 0.5),
		})
	}
	if len(scatter) > 480 {
		stride := len(scatter) / 480
		if stride < 1 {
			stride = 1
		}
		trimmed := make([]DiagScatter, 0, 480)
		for i, pt := range scatter {
			if !pt.Success || i%stride == 0 || i == len(scatter)-1 {
				trimmed = append(trimmed, pt)
			}
		}
		scatter = trimmed
	}
	return series, scatter, int(step), nil
}
