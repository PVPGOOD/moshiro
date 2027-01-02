package metrics

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

type ProbeSample struct {
	AttemptID      string
	TaskID         int64
	Protocol       string
	IPFamily       string
	Direction      string
	Success        bool
	HTTPStatus     int
	ErrorKind      string
	ConnectMS      float64
	TLSMS          float64
	TTFBMS         float64
	RTTP50MS       float64
	RTTP95MS       float64
	RTTP99MS       float64
	RTTMaxMS       float64
	RTTJitterMS    float64
	TailRatio      float64
	ThroughputMbps float64
	LossRate       float64
	Retransmits    int64
	TS             int64
}

type ProbeBucket struct {
	TS             int64   `json:"ts"`
	Protocol       string  `json:"protocol"`
	IPFamily       string  `json:"ip_family"`
	Direction      string  `json:"direction"`
	Runs           int     `json:"runs"`
	SuccessRuns    int     `json:"success_runs"`
	SuccessRate    float64 `json:"success_rate"`
	ConnectMS      float64 `json:"connect_ms"`
	TTFBMS         float64 `json:"ttfb_ms"`
	RTTP50MS       float64 `json:"rtt_p50_ms"`
	RTTP95MS       float64 `json:"rtt_p95_ms"`
	RTTP99MS       float64 `json:"rtt_p99_ms"`
	RTTMaxMS       float64 `json:"rtt_max_ms"`
	RTTJitterMS    float64 `json:"rtt_jitter_ms"`
	TailRatio      float64 `json:"tail_ratio"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	LossRate       float64 `json:"loss_rate"`
	Retransmits    int64   `json:"retransmits"`
}

type ProbeScatter struct {
	TS             int64   `json:"ts"`
	Protocol       string  `json:"protocol"`
	IPFamily       string  `json:"ip_family"`
	Direction      string  `json:"direction"`
	Success        bool    `json:"success"`
	ErrorKind      string  `json:"error_kind,omitempty"`
	RTTP50MS       float64 `json:"rtt_p50_ms"`
	RTTP95MS       float64 `json:"rtt_p95_ms"`
	RTTP99MS       float64 `json:"rtt_p99_ms"`
	RTTMaxMS       float64 `json:"rtt_max_ms"`
	RTTJitterMS    float64 `json:"rtt_jitter_ms"`
	TailRatio      float64 `json:"tail_ratio"`
	ThroughputMbps float64 `json:"throughput_mbps"`
}

// ActiveProbeDays returns distinct UTC dates (YYYY-MM-DD) within the 90-day window that have probe records.
func (s *Store) ActiveProbeDays(ctx context.Context, taskID int64) ([]string, error) {
	if s == nil {
		return []string{}, nil
	}
	cutoff := time.Now().UTC().Unix() - MaxWindowSec
	rows, err := s.db.QueryContext(ctx, `
		SELECT d FROM (
			SELECT DISTINCT strftime('%Y-%m-%d', ts, 'unixepoch') AS d FROM probe_history WHERE task_id = ? AND ts >= ?
			UNION
			SELECT DISTINCT strftime('%Y-%m-%d', bucket_ts, 'unixepoch') AS d FROM probe_light_hourly WHERE task_id = ? AND bucket_ts >= ?
		) ORDER BY d ASC
	`, taskID, cutoff, taskID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil && d != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) RecordProbe(ctx context.Context, sample ProbeSample) error {
	if s == nil || strings.TrimSpace(sample.AttemptID) == "" {
		return nil
	}
	ts := sample.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	okInt := 0
	if sample.Success {
		okInt = 1
	}
	ipFamily := strings.TrimSpace(sample.IPFamily)
	if ipFamily == "" {
		ipFamily = "ipv4"
	}
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
		INSERT INTO probe_history (
			attempt_id, task_id, protocol, ip_family, direction,
			success, http_status, error_kind,
			connect_ms, tls_ms, ttfb_ms,
			rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms, rtt_jitter_ms, tail_ratio,
			throughput_mbps, loss_rate, retransmits, ts
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(attempt_id, protocol, ip_family, direction) DO UPDATE SET
			rtt_jitter_ms = CASE WHEN excluded.rtt_jitter_ms > 0 THEN excluded.rtt_jitter_ms ELSE probe_history.rtt_jitter_ms END
	`, sample.AttemptID, sample.TaskID, sample.Protocol, ipFamily, sample.Direction,
			okInt, sample.HTTPStatus, sample.ErrorKind,
			sample.ConnectMS, sample.TLSMS, sample.TTFBMS,
			sample.RTTP50MS, sample.RTTP95MS, sample.RTTP99MS, sample.RTTMaxMS, sample.RTTJitterMS, sample.TailRatio,
			sample.ThroughputMbps, sample.LossRate, sample.Retransmits, ts)
		return err
	})
}

func (s *Store) QueryProbeSeries(ctx context.Context, taskID, fromTS, toTS int64, direction, ipFamily string) ([]ProbeBucket, []ProbeScatter, error) {
	series, scatter, _, err := s.queryProbeSeriesStep(ctx, taskID, fromTS, toTS, direction, ipFamily, HourSeconds)
	return series, scatter, err
}

func (s *Store) QueryProbeSeriesAdaptive(ctx context.Context, taskID, fromTS, toTS int64, direction, ipFamily string) ([]ProbeBucket, []ProbeScatter, int, error) {
	step := ProbeStepForSpan(toTS - fromTS)
	return s.queryProbeSeriesStep(ctx, taskID, fromTS, toTS, direction, ipFamily, step)
}

func (s *Store) queryProbeSeriesStep(ctx context.Context, taskID, fromTS, toTS int64, direction, ipFamily string, step int64) ([]ProbeBucket, []ProbeScatter, int, error) {
	if s == nil {
		return []ProbeBucket{}, []ProbeScatter{}, int(step), nil
	}
	if step <= 0 {
		step = HourSeconds
	}
	query := `
		SELECT protocol, ip_family, direction, success, error_kind,
		       connect_ms, ttfb_ms, rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms, rtt_jitter_ms, tail_ratio,
		       throughput_mbps, loss_rate, retransmits, ts
		FROM probe_history
		WHERE task_id = ? AND ts >= ? AND ts <= ? AND protocol IN ('tcp', 'tls', 'quic')`
	args := []any{taskID, fromTS, toTS}
	if d := strings.TrimSpace(direction); d != "" {
		query += ` AND direction = ?`
		args = append(args, d)
	}
	if fam := strings.ToLower(strings.TrimSpace(ipFamily)); fam == "ipv4" || fam == "ipv6" {
		query += ` AND ip_family = ?`
		args = append(args, fam)
	}
	query += ` ORDER BY ts ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	type key struct {
		bucket int64
		proto  string
		family string
		dir    string
	}
	type acc struct {
		runs       int
		ok         int
		connSum    float64
		ttfbSum    float64
		p50Sum     float64
		p95Sum     float64
		p99Max     float64
		maxRTT     float64
		jitterSum  float64
		tpSum      float64
		lossSum    float64
		retransSum int64
	}
	buckets := make(map[key]*acc)
	var scatter []ProbeScatter

	for rows.Next() {
		var proto, fam, dir, errKind string
		var okInt int
		var connMS, ttfbMS, p50, p95, p99, maxR, jitter, tailRatio, tp, loss float64
		var retrans, ts int64
		if err := rows.Scan(&proto, &fam, &dir, &okInt, &errKind, &connMS, &ttfbMS, &p50, &p95, &p99, &maxR, &jitter, &tailRatio, &tp, &loss, &retrans, &ts); err != nil {
			return nil, nil, 0, err
		}
		if fam == "" {
			fam = "ipv4"
		}
		if jitter <= 0 && okInt != 0 {
			if p95 > p50 {
				jitter = round2(p95 - p50)
			} else if p99 > p50 {
				jitter = round2((p99 - p50) * 0.5)
			}
		}
		if tailRatio <= 0 && p50 > 0 && p99 > 0 {
			tailRatio = round2(p99 / p50)
		}
		ok := okInt != 0
		k := key{bucket: ts - (ts % step), proto: proto, family: fam, dir: dir}
		a := buckets[k]
		if a == nil {
			a = &acc{}
			buckets[k] = a
		}
		a.runs++
		if ok {
			a.ok++
			a.connSum += connMS
			a.ttfbSum += ttfbMS
			a.p50Sum += p50
			a.p95Sum += p95
			if p99 > a.p99Max {
				a.p99Max = p99
			}
			if maxR > a.maxRTT {
				a.maxRTT = maxR
			}
			a.jitterSum += jitter
			a.tpSum += tp
			a.lossSum += loss
			a.retransSum += retrans
		}
		scatter = append(scatter, ProbeScatter{
			TS:             ts,
			Protocol:       proto,
			IPFamily:       fam,
			Direction:      dir,
			Success:        ok,
			ErrorKind:      errKind,
			RTTP50MS:       round2(p50),
			RTTP95MS:       round2(p95),
			RTTP99MS:       round2(p99),
			RTTMaxMS:       round2(maxR),
			RTTJitterMS:    round2(jitter),
			TailRatio:      round2(tailRatio),
			ThroughputMbps: round2(tp),
		})
	}

	keys := make([]key, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].bucket != keys[j].bucket {
			return keys[i].bucket < keys[j].bucket
		}
		if keys[i].proto != keys[j].proto {
			return keys[i].proto < keys[j].proto
		}
		if keys[i].family != keys[j].family {
			return keys[i].family < keys[j].family
		}
		return keys[i].dir < keys[j].dir
	})

	series := make([]ProbeBucket, 0, len(keys))
	for _, k := range keys {
		a := buckets[k]
		sr := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
		}
		denom := float64(a.ok)
		if denom == 0 {
			denom = 1
		}
		p50Avg := round2(a.p50Sum / denom)
		tailRatio := 0.0
		if p50Avg > 0 && a.p99Max > 0 {
			tailRatio = round2(a.p99Max / p50Avg)
		}
		series = append(series, ProbeBucket{
			TS:             k.bucket,
			Protocol:       k.proto,
			IPFamily:       k.family,
			Direction:      k.dir,
			Runs:           a.runs,
			SuccessRuns:    a.ok,
			SuccessRate:    sr,
			ConnectMS:      round2(a.connSum / denom),
			TTFBMS:         round2(a.ttfbSum / denom),
			RTTP50MS:       p50Avg,
			RTTP95MS:       round2(a.p95Sum / denom),
			RTTP99MS:       round2(a.p99Max),
			RTTMaxMS:       round2(a.maxRTT),
			RTTJitterMS:    round2(a.jitterSum / denom),
			TailRatio:      tailRatio,
			ThroughputMbps: round2(a.tpSum / denom),
			LossRate:       round4(a.lossSum / denom),
			Retransmits:    a.retransSum,
		})
	}

	// Cap raw scatter points to keep payload lightweight while preserving tail spikes & errors.
	if len(scatter) > 480 {
		stride := len(scatter) / 480
		if stride < 1 {
			stride = 1
		}
		trimmed := make([]ProbeScatter, 0, 480)
		for i, pt := range scatter {
			if !pt.Success || i%stride == 0 || i == len(scatter)-1 {
				trimmed = append(trimmed, pt)
			}
		}
		scatter = trimmed
	}
	return series, scatter, int(step), nil
}
