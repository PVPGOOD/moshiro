package metrics

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"
)

// ProbeLightSample is a single high-frequency small-packet probe observation.
type ProbeLightSample struct {
	TaskID       int64
	Protocol     string
	IPFamily     string
	Direction    string
	TS           int64
	Seq          uint32
	OK           bool
	RTTMS        float64
	ConnectMS    float64
	RetransDelta int64
}

// LightStepForSpan selects an appropriate bucket step (seconds) for high-frequency light probe queries.
func LightStepForSpan(span int64) int64 {
	switch {
	case span <= 900:
		return 1
	case span <= 2*HourSeconds:
		return 5
	case span <= 12*HourSeconds:
		return 60
	case span <= 48*HourSeconds:
		return 300
	default:
		return HourSeconds
	}
}

// RecordProbeLightBatch persists a batch of high-frequency light probe samples across
// raw (2h), minutely (50h), and hourly (90d) rollups in a single SQLite transaction.
func (s *Store) RecordProbeLightBatch(ctx context.Context, samples []ProbeLightSample) error {
	if s == nil || len(samples) == 0 {
		return nil
	}
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rawStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO probe_light_raw (
			task_id, protocol, ip_family, direction, ts, seq, ok, rtt_ms, connect_ms, retrans
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, protocol, ip_family, direction, ts, seq) DO UPDATE SET
			ok = excluded.ok, rtt_ms = excluded.rtt_ms, connect_ms = excluded.connect_ms, retrans = excluded.retrans
	`)
		if err != nil {
			return err
		}
		defer rawStmt.Close()

		type aggKey struct {
			taskID   int64
			proto    string
			fam      string
			dir      string
			bucketTS int64
		}
		type aggAcc struct {
			total      int
			ok         int
			rtts       []float64
			rttSum     float64
			jitterSum  float64
			connectSum float64
			retransSum int64
		}
		minAgg := make(map[aggKey]*aggAcc)
		hourAgg := make(map[aggKey]*aggAcc)
		type streamKey struct {
			taskID int64
			proto  string
			fam    string
			dir    string
		}
		lastRTT := make(map[streamKey]float64)

		addTo := func(m map[aggKey]*aggAcc, k aggKey, ok bool, rtt, jitter, connMS float64, retrans int64) {
			a := m[k]
			if a == nil {
				a = &aggAcc{}
				m[k] = a
			}
			a.total++
			if ok {
				a.ok++
				a.rtts = append(a.rtts, rtt)
				a.rttSum += rtt
				a.jitterSum += jitter
			}
			if connMS > 0 {
				a.connectSum += connMS
			}
			a.retransSum += retrans
		}

		nowUnix := time.Now().UTC().Unix()
		for _, sm := range samples {
			if sm.TaskID <= 0 {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(sm.Protocol))
			if proto != "tcp" && proto != "tls" && proto != "quic" {
				continue
			}
			fam := strings.ToLower(strings.TrimSpace(sm.IPFamily))
			if fam != "ipv4" && fam != "ipv6" {
				fam = "ipv4"
			}
			dir := strings.TrimSpace(sm.Direction)
			if dir == "" {
				dir = "a_to_b"
			}
			ts := sm.TS
			if ts <= 0 {
				ts = nowUnix
			}
			okInt := 0
			var jitter float64
			if sm.OK {
				okInt = 1
				sk := streamKey{sm.TaskID, proto, fam, dir}
				if prev, exists := lastRTT[sk]; exists && prev > 0 {
					jitter = math.Abs(sm.RTTMS - prev)
				}
				lastRTT[sk] = sm.RTTMS
			}
			if _, err := rawStmt.ExecContext(ctx, sm.TaskID, proto, fam, dir, ts, sm.Seq, okInt, sm.RTTMS, sm.ConnectMS, sm.RetransDelta); err != nil {
				return err
			}
			mk := aggKey{sm.TaskID, proto, fam, dir, truncateMinute(ts)}
			hk := aggKey{sm.TaskID, proto, fam, dir, truncateHour(ts)}
			addTo(minAgg, mk, sm.OK, sm.RTTMS, jitter, sm.ConnectMS, sm.RetransDelta)
			addTo(hourAgg, hk, sm.OK, sm.RTTMS, jitter, sm.ConnectMS, sm.RetransDelta)
		}

		upsertRollup := func(table string, data map[aggKey]*aggAcc) error {
			stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO `+table+` (
				task_id, protocol, ip_family, direction, bucket_ts,
				total_count, ok_count, rtt_sum, rtt_min, rtt_max, rtt_p95, rtt_p99,
				jitter_sum, connect_sum, retrans_sum
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(task_id, protocol, ip_family, direction, bucket_ts) DO UPDATE SET
				total_count = `+table+`.total_count + excluded.total_count,
				ok_count    = `+table+`.ok_count + excluded.ok_count,
				rtt_sum     = `+table+`.rtt_sum + excluded.rtt_sum,
				rtt_min     = CASE WHEN `+table+`.ok_count = 0 THEN excluded.rtt_min WHEN excluded.ok_count = 0 THEN `+table+`.rtt_min ELSE MIN(`+table+`.rtt_min, excluded.rtt_min) END,
				rtt_max     = MAX(`+table+`.rtt_max, excluded.rtt_max),
				rtt_p95     = MAX(`+table+`.rtt_p95, excluded.rtt_p95),
				rtt_p99     = MAX(`+table+`.rtt_p99, excluded.rtt_p99),
				jitter_sum  = `+table+`.jitter_sum + excluded.jitter_sum,
				connect_sum = `+table+`.connect_sum + excluded.connect_sum,
				retrans_sum = `+table+`.retrans_sum + excluded.retrans_sum
		`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for k, a := range data {
				var rMin, rMax, rP95, rP99 float64
				if len(a.rtts) > 0 {
					sort.Float64s(a.rtts)
					rMin = a.rtts[0]
					rMax = a.rtts[len(a.rtts)-1]
					rP95 = percentileFloat(a.rtts, 95)
					rP99 = percentileFloat(a.rtts, 99)
				}
				if _, err := stmt.ExecContext(ctx,
					k.taskID, k.proto, k.fam, k.dir, k.bucketTS,
					a.total, a.ok, a.rttSum, rMin, rMax, rP95, rP99,
					a.jitterSum, a.connectSum, a.retransSum,
				); err != nil {
					return err
				}
			}
			return nil
		}

		if err := upsertRollup("probe_light_minutely", minAgg); err != nil {
			return err
		}
		if err := upsertRollup("probe_light_hourly", hourAgg); err != nil {
			return err
		}
		return nil
	})
}

// QueryProbeLightAdaptive queries high-frequency small-packet RTT / jitter / loss / tail series
// automatically selecting raw (<=2h), minutely (<=48h), or hourly (<=90d) resolution.
func (s *Store) QueryProbeLightAdaptive(ctx context.Context, taskID, fromTS, toTS int64, direction, ipFamily string) ([]ProbeBucket, []ProbeScatter, int, error) {
	if s == nil {
		return []ProbeBucket{}, []ProbeScatter{}, 1, nil
	}
	span := toTS - fromTS
	now := time.Now().UTC().Unix()
	step := LightStepForSpan(span)

	if span <= RawRetentionSec && fromTS >= now-RawRetentionSec-60 {
		return s.queryProbeLightRaw(ctx, taskID, fromTS, toTS, direction, ipFamily, step)
	}
	if span <= 48*HourSeconds && fromTS >= now-MinutelyRetentionSec-60 {
		return s.queryProbeLightRollup(ctx, "probe_light_minutely", taskID, fromTS, toTS, direction, ipFamily, step)
	}
	return s.queryProbeLightRollup(ctx, "probe_light_hourly", taskID, fromTS, toTS, direction, ipFamily, HourSeconds)
}

func (s *Store) queryProbeLightRaw(ctx context.Context, taskID, fromTS, toTS int64, direction, ipFamily string, step int64) ([]ProbeBucket, []ProbeScatter, int, error) {
	query := `
		SELECT protocol, ip_family, direction, ts, ok, rtt_ms, connect_ms, retrans
		FROM probe_light_raw
		WHERE task_id = ? AND ts >= ? AND ts <= ?`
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
		fam    string
		dir    string
	}
	type acc struct {
		runs       int
		ok         int
		rtts       []float64
		jitterSum  float64
		jitterCnt  int
		connSum    float64
		connCnt    int
		retransSum int64
	}
	type streamKey struct {
		proto, fam, dir string
	}
	buckets := make(map[key]*acc)
	prevRTT := make(map[streamKey]float64)
	var failures []ProbeScatter

	for rows.Next() {
		var proto, fam, dir string
		var ts, retrans int64
		var okInt int
		var rtt, connMS float64
		if err := rows.Scan(&proto, &fam, &dir, &ts, &okInt, &rtt, &connMS, &retrans); err != nil {
			return nil, nil, 0, err
		}
		ok := okInt != 0
		k := key{bucket: ts - (ts % step), proto: proto, fam: fam, dir: dir}
		a := buckets[k]
		if a == nil {
			a = &acc{}
			buckets[k] = a
		}
		a.runs++
		if ok {
			a.ok++
			a.rtts = append(a.rtts, rtt)
			sk := streamKey{proto, fam, dir}
			if prev, exists := prevRTT[sk]; exists && prev > 0 {
				a.jitterSum += math.Abs(rtt - prev)
				a.jitterCnt++
			}
			prevRTT[sk] = rtt
		} else {
			failures = append(failures, ProbeScatter{
				TS:        ts,
				Protocol:  proto,
				IPFamily:  fam,
				Direction: dir,
				Success:   false,
				ErrorKind: "loss",
			})
		}
		if connMS > 0 {
			a.connSum += connMS
			a.connCnt++
		}
		a.retransSum += retrans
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
		if keys[i].fam != keys[j].fam {
			return keys[i].fam < keys[j].fam
		}
		return keys[i].dir < keys[j].dir
	})

	series := make([]ProbeBucket, 0, len(keys))
	for _, k := range keys {
		a := buckets[k]
		sr := 0.0
		loss := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
			loss = round4(float64(a.runs-a.ok) / float64(a.runs))
		}
		var p50, p95, p99, maxR, jitter, tail, connAvg float64
		if len(a.rtts) > 0 {
			sort.Float64s(a.rtts)
			p50 = round2(percentileFloat(a.rtts, 50))
			p95 = round2(percentileFloat(a.rtts, 95))
			p99 = round2(percentileFloat(a.rtts, 99))
			maxR = round2(a.rtts[len(a.rtts)-1])
			if p50 > 0 && p99 > 0 {
				tail = round2(p99 / p50)
			}
		}
		if a.jitterCnt > 0 {
			jitter = round2(a.jitterSum / float64(a.jitterCnt))
		}
		if a.connCnt > 0 {
			connAvg = round2(a.connSum / float64(a.connCnt))
		}
		series = append(series, ProbeBucket{
			TS:          k.bucket,
			Protocol:    k.proto,
			IPFamily:    k.fam,
			Direction:   k.dir,
			Runs:        a.runs,
			SuccessRuns: a.ok,
			SuccessRate: sr,
			ConnectMS:   connAvg,
			RTTP50MS:    p50,
			RTTP95MS:    p95,
			RTTP99MS:    p99,
			RTTMaxMS:    maxR,
			RTTJitterMS: jitter,
			TailRatio:   tail,
			LossRate:    loss,
			Retransmits: a.retransSum,
		})
	}
	if len(failures) > 300 {
		failures = failures[len(failures)-300:]
	}
	return series, failures, int(step), nil
}

func (s *Store) queryProbeLightRollup(ctx context.Context, table string, taskID, fromTS, toTS int64, direction, ipFamily string, step int64) ([]ProbeBucket, []ProbeScatter, int, error) {
	if step < MinuteSeconds {
		step = MinuteSeconds
	}
	query := `
		SELECT protocol, ip_family, direction, bucket_ts,
		       total_count, ok_count, rtt_sum, rtt_min, rtt_max, rtt_p95, rtt_p99,
		       jitter_sum, connect_sum, retrans_sum
		FROM ` + table + `
		WHERE task_id = ? AND bucket_ts >= ? AND bucket_ts <= ?`
	args := []any{taskID, fromTS - step, toTS}
	if d := strings.TrimSpace(direction); d != "" {
		query += ` AND direction = ?`
		args = append(args, d)
	}
	if fam := strings.ToLower(strings.TrimSpace(ipFamily)); fam == "ipv4" || fam == "ipv6" {
		query += ` AND ip_family = ?`
		args = append(args, fam)
	}
	query += ` ORDER BY bucket_ts ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	type key struct {
		bucket int64
		proto  string
		fam    string
		dir    string
	}
	type acc struct {
		total      int
		ok         int
		rttSum     float64
		rttMax     float64
		rttP95     float64
		rttP99     float64
		jitterSum  float64
		connectSum float64
		retransSum int64
	}
	buckets := make(map[key]*acc)
	for rows.Next() {
		var proto, fam, dir string
		var bts, retrans int64
		var total, ok int
		var rttSum, rttMin, rttMax, rttP95, rttP99, jitterSum, connSum float64
		if err := rows.Scan(&proto, &fam, &dir, &bts, &total, &ok, &rttSum, &rttMin, &rttMax, &rttP95, &rttP99, &jitterSum, &connSum, &retrans); err != nil {
			return nil, nil, 0, err
		}
		_ = rttMin
		k := key{bucket: bts - (bts % step), proto: proto, fam: fam, dir: dir}
		a := buckets[k]
		if a == nil {
			a = &acc{}
			buckets[k] = a
		}
		a.total += total
		a.ok += ok
		a.rttSum += rttSum
		if rttMax > a.rttMax {
			a.rttMax = rttMax
		}
		if rttP95 > a.rttP95 {
			a.rttP95 = rttP95
		}
		if rttP99 > a.rttP99 {
			a.rttP99 = rttP99
		}
		a.jitterSum += jitterSum
		a.connectSum += connSum
		a.retransSum += retrans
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
		if keys[i].fam != keys[j].fam {
			return keys[i].fam < keys[j].fam
		}
		return keys[i].dir < keys[j].dir
	})

	series := make([]ProbeBucket, 0, len(keys))
	for _, k := range keys {
		a := buckets[k]
		sr := 0.0
		loss := 0.0
		if a.total > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.total))
			loss = round4(float64(a.total-a.ok) / float64(a.total))
		}
		denom := float64(a.ok)
		if denom == 0 {
			denom = 1
		}
		avgRTT := round2(a.rttSum / denom)
		tail := 0.0
		if avgRTT > 0 && a.rttP99 > 0 {
			tail = round2(a.rttP99 / avgRTT)
		}
		series = append(series, ProbeBucket{
			TS:          k.bucket,
			Protocol:    k.proto,
			IPFamily:    k.fam,
			Direction:   k.dir,
			Runs:        a.total,
			SuccessRuns: a.ok,
			SuccessRate: sr,
			ConnectMS:   round2(a.connectSum / denom),
			RTTP50MS:    avgRTT,
			RTTP95MS:    round2(a.rttP95),
			RTTP99MS:    round2(a.rttP99),
			RTTMaxMS:    round2(a.rttMax),
			RTTJitterMS: round2(a.jitterSum / denom),
			TailRatio:   tail,
			LossRate:    loss,
			Retransmits: a.retransSum,
		})
	}
	return series, []ProbeScatter{}, int(step), nil
}

func percentileFloat(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}
