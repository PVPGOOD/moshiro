package metrics

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
)

const (
	OversellPlenty     = "plenty"
	OversellNormal     = "normal"
	OversellContention = "contention"
	OversellOversold   = "oversold"
)

// OversellAssessment is the single source of truth for host oversell/contention status & Chinese label.
type OversellAssessment struct {
	Score   int      `json:"oversell_score"`
	Level   string   `json:"oversell_level"`
	Label   string   `json:"oversell_label"`
	Tone    string   `json:"oversell_tone"`
	Reasons []string `json:"oversell_reasons,omitempty"`
}

// HealthSample stores a single point-in-time host oversell / latency / I/O sample.
type HealthSample struct {
	NodeID          int64   `json:"-"`
	TS              int64   `json:"ts"`
	CPUStealPct     float64 `json:"cpu_steal_pct,omitempty"`
	CPUIOWaitPct    float64 `json:"cpu_iowait_pct,omitempty"`
	CPUSchedJitter  float64 `json:"cpu_sched_jitter_us,omitempty"`
	CPUSchedP99     float64 `json:"cpu_sched_p99_us,omitempty"`
	PSICPUSome10    float64 `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10    float64 `json:"psi_mem_some10,omitempty"`
	PSIMemFull10    float64 `json:"psi_mem_full10,omitempty"`
	PSIIOSome10     float64 `json:"psi_io_some10,omitempty"`
	PSIIOFull10     float64 `json:"psi_io_full10,omitempty"`
	MemLatNS        float64 `json:"mem_lat_ns,omitempty"`
	MemSwapPct      float64 `json:"mem_swap_pct,omitempty"`
	MemPgMajFaultPS float64 `json:"mem_pgmajfault_ps,omitempty"`
	MemSwapInPS     float64 `json:"mem_swap_in_ps,omitempty"`
	MemSwapOutPS    float64 `json:"mem_swap_out_ps,omitempty"`
	DiskReadBps     uint64  `json:"disk_read_bps,omitempty"`
	DiskWriteBps    uint64  `json:"disk_write_bps,omitempty"`
	DiskReadIOPS    float64 `json:"disk_read_iops,omitempty"`
	DiskWriteIOPS   float64 `json:"disk_write_iops,omitempty"`
	DiskAwaitMS     float64 `json:"disk_await_ms,omitempty"`
	DiskUtilPct     float64 `json:"disk_util_pct,omitempty"`
	DiskReadLatMS   float64 `json:"disk_read_lat_ms,omitempty"`
	DiskWriteLatMS  float64 `json:"disk_write_lat_ms,omitempty"`
	DiskFsyncMS     float64 `json:"disk_fsync_ms,omitempty"`
	OversellScore   int     `json:"oversell_score"`
	OversellLevel   string  `json:"oversell_level"`
}

// HealthPoint is an aggregated time-series bucket returned to display/admin/MCP callers.
type HealthPoint struct {
	TS                int64   `json:"ts"`
	Samples           int     `json:"samples"`
	CPUStealAvg       float64 `json:"cpu_steal_avg"`
	CPUStealMax       float64 `json:"cpu_steal_max"`
	CPUIOWaitAvg      float64 `json:"cpu_iowait_avg"`
	CPUSchedP99Avg    float64 `json:"cpu_sched_p99_us_avg,omitempty"`
	CPUSchedP99Max    float64 `json:"cpu_sched_p99_us_max,omitempty"`
	PSICPUSomeAvg     float64 `json:"psi_cpu_some10_avg"`
	PSIMemSomeAvg     float64 `json:"psi_mem_some10_avg"`
	PSIIOSomeAvg      float64 `json:"psi_io_some10_avg"`
	MemLatNSAvg       float64 `json:"mem_lat_ns_avg,omitempty"`
	MemLatNSMax       float64 `json:"mem_lat_ns_max,omitempty"`
	DiskReadBpsAvg    float64 `json:"disk_read_bps_avg"`
	DiskWriteBpsAvg   float64 `json:"disk_write_bps_avg"`
	DiskReadIOPSAvg   float64 `json:"disk_read_iops_avg"`
	DiskWriteIOPSAvg  float64 `json:"disk_write_iops_avg"`
	DiskAwaitMSAvg    float64 `json:"disk_await_ms_avg"`
	DiskAwaitMSMax    float64 `json:"disk_await_ms_max"`
	DiskUtilAvg       float64 `json:"disk_util_pct_avg"`
	DiskReadLatMSAvg  float64 `json:"disk_read_lat_ms_avg,omitempty"`
	DiskWriteLatMSAvg float64 `json:"disk_write_lat_ms_avg,omitempty"`
	DiskFsyncMSAvg    float64 `json:"disk_fsync_ms_avg,omitempty"`
	DiskFsyncMSMax    float64 `json:"disk_fsync_ms_max,omitempty"`
	OversellScoreAvg  float64 `json:"oversell_score_avg"`
	OversellScoreMax  int     `json:"oversell_score_max"`
}

// OversellMeta maps an oversell level code to its canonical Chinese label and semantic tone.
func OversellMeta(level string) (label, tone string) {
	switch level {
	case OversellPlenty:
		return "充裕", "success"
	case OversellContention:
		return "轻微争抢", "warning"
	case OversellOversold:
		return "明显超售", "danger"
	default:
		return "正常", "neutral"
	}
}

// EvaluateOversell computes an explainable 0..100 contention/oversell score from host signals.
// Higher scores mean stronger evidence of noisy-neighbor or hypervisor overselling.
func EvaluateOversell(s HealthSample) OversellAssessment {
	score := 0.0
	var reasons []string
	add := func(pts float64, reason string) {
		if pts <= 0 {
			return
		}
		score += pts
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}

	// CPU steal% is the strongest direct hypervisor oversell indicator.
	switch {
	case s.CPUStealPct >= 15:
		add(40, fmt.Sprintf("CPU Steal %.1f%%", s.CPUStealPct))
	case s.CPUStealPct >= 8:
		add(28, fmt.Sprintf("CPU Steal %.1f%%", s.CPUStealPct))
	case s.CPUStealPct >= 3:
		add(16, fmt.Sprintf("CPU Steal %.1f%%", s.CPUStealPct))
	case s.CPUStealPct >= 1:
		add(8, fmt.Sprintf("CPU Steal %.1f%%", s.CPUStealPct))
	}

	// CPU PSI pressure.
	if s.PSICPUSome10 >= 15 {
		add(20, fmt.Sprintf("CPU 压力 %.1f%%", s.PSICPUSome10))
	} else if s.PSICPUSome10 >= 5 {
		add(10, fmt.Sprintf("CPU 压力 %.1f%%", s.PSICPUSome10))
	}

	// Sleep wake-up P99 jitter (in microseconds; typical Linux VM idle < 1500us).
	if s.CPUSchedP99 >= 15000 {
		add(22, fmt.Sprintf("调度 P99 %.1fms", s.CPUSchedP99/1000))
	} else if s.CPUSchedP99 >= 6000 {
		add(12, fmt.Sprintf("调度 P99 %.1fms", s.CPUSchedP99/1000))
	} else if s.CPUSchedP99 >= 3000 {
		add(5, "")
	}

	// Memory PSI & latency (typical DRAM 50-100ns; >180ns often indicates heavy host NUMA/balloon/contention).
	if s.PSIMemFull10 >= 5 {
		add(20, fmt.Sprintf("内存阻塞 %.1f%%", s.PSIMemFull10))
	} else if s.PSIMemSome10 >= 5 {
		add(10, fmt.Sprintf("内存压力 %.1f%%", s.PSIMemSome10))
	}
	if s.MemLatNS >= 220 {
		add(15, fmt.Sprintf("内存延迟 %.0fns", s.MemLatNS))
	} else if s.MemLatNS >= 140 {
		add(7, fmt.Sprintf("内存延迟 %.0fns", s.MemLatNS))
	}
	if s.MemSwapInPS >= 50 || s.MemSwapOutPS >= 50 {
		add(8, "Swap 换入换出偏高")
	}

	// Disk PSI, await, and fsync latency.
	if s.PSIIOFull10 >= 10 {
		add(18, fmt.Sprintf("磁盘 IO 阻塞 %.1f%%", s.PSIIOFull10))
	} else if s.PSIIOSome10 >= 10 {
		add(10, fmt.Sprintf("磁盘 IO 压力 %.1f%%", s.PSIIOSome10))
	}
	if s.DiskAwaitMS >= 25 {
		add(18, fmt.Sprintf("磁盘 await %.1fms", s.DiskAwaitMS))
	} else if s.DiskAwaitMS >= 10 {
		add(10, fmt.Sprintf("磁盘 await %.1fms", s.DiskAwaitMS))
	}
	if s.DiskFsyncMS >= 30 {
		add(16, fmt.Sprintf("fsync %.1fms", s.DiskFsyncMS))
	} else if s.DiskFsyncMS >= 12 {
		add(8, fmt.Sprintf("fsync %.1fms", s.DiskFsyncMS))
	}

	finalScore := int(math.Round(score))
	if finalScore > 100 {
		finalScore = 100
	}
	level := OversellNormal
	switch {
	case finalScore >= 50:
		level = OversellOversold
	case finalScore >= 20:
		level = OversellContention
	case finalScore <= 5 && (s.MemLatNS > 0 || s.CPUSchedP99 > 0 || s.DiskFsyncMS > 0):
		level = OversellPlenty
	}
	label, tone := OversellMeta(level)
	return OversellAssessment{
		Score:   finalScore,
		Level:   level,
		Label:   label,
		Tone:    tone,
		Reasons: reasons,
	}
}

// RecordHealthSample persists one minute-bucketed host health/oversell sample (latest sample per minute wins).
func (s *Store) RecordHealthSample(ctx context.Context, sample HealthSample) error {
	if s == nil || sample.NodeID <= 0 {
		return nil
	}
	bucketTS := truncateMinute(sample.TS)
	if sample.OversellLevel == "" {
		ev := EvaluateOversell(sample)
		sample.OversellScore = ev.Score
		sample.OversellLevel = ev.Level
	}
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
		INSERT INTO node_health_samples (
			node_id, ts,
			cpu_steal_pct, cpu_iowait_pct, cpu_sched_jitter_us, cpu_sched_p99_us,
			psi_cpu_some10, psi_mem_some10, psi_mem_full10, psi_io_some10, psi_io_full10,
			mem_lat_ns, mem_swap_pct, mem_pgmajfault_ps,
			disk_read_bps, disk_write_bps, disk_read_iops, disk_write_iops,
			disk_await_ms, disk_util_pct, disk_read_lat_ms, disk_write_lat_ms, disk_fsync_ms,
			oversell_score, oversell_level
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, ts) DO UPDATE SET
			cpu_steal_pct = excluded.cpu_steal_pct,
			cpu_iowait_pct = excluded.cpu_iowait_pct,
			cpu_sched_jitter_us = CASE WHEN excluded.cpu_sched_jitter_us > 0 THEN excluded.cpu_sched_jitter_us ELSE cpu_sched_jitter_us END,
			cpu_sched_p99_us = CASE WHEN excluded.cpu_sched_p99_us > 0 THEN excluded.cpu_sched_p99_us ELSE cpu_sched_p99_us END,
			psi_cpu_some10 = excluded.psi_cpu_some10,
			psi_mem_some10 = excluded.psi_mem_some10,
			psi_mem_full10 = excluded.psi_mem_full10,
			psi_io_some10 = excluded.psi_io_some10,
			psi_io_full10 = excluded.psi_io_full10,
			mem_lat_ns = CASE WHEN excluded.mem_lat_ns > 0 THEN excluded.mem_lat_ns ELSE mem_lat_ns END,
			mem_swap_pct = excluded.mem_swap_pct,
			mem_pgmajfault_ps = excluded.mem_pgmajfault_ps,
			disk_read_bps = excluded.disk_read_bps,
			disk_write_bps = excluded.disk_write_bps,
			disk_read_iops = excluded.disk_read_iops,
			disk_write_iops = excluded.disk_write_iops,
			disk_await_ms = excluded.disk_await_ms,
			disk_util_pct = excluded.disk_util_pct,
			disk_read_lat_ms = CASE WHEN excluded.disk_read_lat_ms > 0 THEN excluded.disk_read_lat_ms ELSE disk_read_lat_ms END,
			disk_write_lat_ms = CASE WHEN excluded.disk_write_lat_ms > 0 THEN excluded.disk_write_lat_ms ELSE disk_write_lat_ms END,
			disk_fsync_ms = CASE WHEN excluded.disk_fsync_ms > 0 THEN excluded.disk_fsync_ms ELSE disk_fsync_ms END,
			oversell_score = excluded.oversell_score,
			oversell_level = excluded.oversell_level
	`,
			sample.NodeID, bucketTS,
			sample.CPUStealPct, sample.CPUIOWaitPct, sample.CPUSchedJitter, sample.CPUSchedP99,
			sample.PSICPUSome10, sample.PSIMemSome10, sample.PSIMemFull10, sample.PSIIOSome10, sample.PSIIOFull10,
			sample.MemLatNS, sample.MemSwapPct, sample.MemPgMajFaultPS,
			sample.DiskReadBps, sample.DiskWriteBps, sample.DiskReadIOPS, sample.DiskWriteIOPS,
			sample.DiskAwaitMS, sample.DiskUtilPct, sample.DiskReadLatMS, sample.DiskWriteLatMS, sample.DiskFsyncMS,
			sample.OversellScore, sample.OversellLevel,
		)
		return err
	})
}

// RecordHealthRawBatch persists per-second host health samples into node_health_raw (short retention, zero minute truncation).
func (s *Store) RecordHealthRawBatch(ctx context.Context, samples []HealthSample) error {
	if s == nil || len(samples) == 0 {
		return nil
	}
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO node_health_raw (
			node_id, ts,
			cpu_steal_pct, cpu_iowait_pct, cpu_sched_jitter_us, cpu_sched_p99_us,
			psi_cpu_some10, psi_mem_some10, psi_mem_full10, psi_io_some10, psi_io_full10,
			mem_lat_ns, mem_swap_pct, mem_pgmajfault_ps,
			disk_read_bps, disk_write_bps, disk_read_iops, disk_write_iops,
			disk_await_ms, disk_util_pct, disk_read_lat_ms, disk_write_lat_ms, disk_fsync_ms,
			oversell_score, oversell_level
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, ts) DO UPDATE SET
			cpu_steal_pct = excluded.cpu_steal_pct,
			cpu_iowait_pct = excluded.cpu_iowait_pct,
			cpu_sched_jitter_us = CASE WHEN excluded.cpu_sched_jitter_us > 0 THEN excluded.cpu_sched_jitter_us ELSE cpu_sched_jitter_us END,
			cpu_sched_p99_us = CASE WHEN excluded.cpu_sched_p99_us > 0 THEN excluded.cpu_sched_p99_us ELSE cpu_sched_p99_us END,
			psi_cpu_some10 = excluded.psi_cpu_some10,
			psi_mem_some10 = excluded.psi_mem_some10,
			psi_mem_full10 = excluded.psi_mem_full10,
			psi_io_some10 = excluded.psi_io_some10,
			psi_io_full10 = excluded.psi_io_full10,
			mem_lat_ns = CASE WHEN excluded.mem_lat_ns > 0 THEN excluded.mem_lat_ns ELSE mem_lat_ns END,
			mem_swap_pct = excluded.mem_swap_pct,
			mem_pgmajfault_ps = excluded.mem_pgmajfault_ps,
			disk_read_bps = excluded.disk_read_bps,
			disk_write_bps = excluded.disk_write_bps,
			disk_read_iops = excluded.disk_read_iops,
			disk_write_iops = excluded.disk_write_iops,
			disk_await_ms = excluded.disk_await_ms,
			disk_util_pct = excluded.disk_util_pct,
			disk_read_lat_ms = CASE WHEN excluded.disk_read_lat_ms > 0 THEN excluded.disk_read_lat_ms ELSE disk_read_lat_ms END,
			disk_write_lat_ms = CASE WHEN excluded.disk_write_lat_ms > 0 THEN excluded.disk_write_lat_ms ELSE disk_write_lat_ms END,
			disk_fsync_ms = CASE WHEN excluded.disk_fsync_ms > 0 THEN excluded.disk_fsync_ms ELSE disk_fsync_ms END,
			oversell_score = excluded.oversell_score,
			oversell_level = excluded.oversell_level
	`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, sample := range samples {
			if sample.NodeID <= 0 || sample.TS <= 0 {
				continue
			}
			if sample.OversellLevel == "" {
				ev := EvaluateOversell(sample)
				sample.OversellScore = ev.Score
				sample.OversellLevel = ev.Level
			}
			if _, err := stmt.ExecContext(ctx,
				sample.NodeID, sample.TS,
				sample.CPUStealPct, sample.CPUIOWaitPct, sample.CPUSchedJitter, sample.CPUSchedP99,
				sample.PSICPUSome10, sample.PSIMemSome10, sample.PSIMemFull10, sample.PSIIOSome10, sample.PSIIOFull10,
				sample.MemLatNS, sample.MemSwapPct, sample.MemPgMajFaultPS,
				sample.DiskReadBps, sample.DiskWriteBps, sample.DiskReadIOPS, sample.DiskWriteIOPS,
				sample.DiskAwaitMS, sample.DiskUtilPct, sample.DiskReadLatMS, sample.DiskWriteLatMS, sample.DiskFsyncMS,
				sample.OversellScore, sample.OversellLevel,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// QueryHealthHistoryAdaptive returns 1s/3s raw health points when stepSec < 60 and node_health_raw
// contains rows in the window; otherwise it seamlessly falls back to minute-bucketed node_health_samples.
func (s *Store) QueryHealthHistoryAdaptive(ctx context.Context, nodeID, fromTS, toTS, stepSec int64) ([]HealthPoint, int64, error) {
	if s == nil || nodeID <= 0 {
		return []HealthPoint{}, MinuteSeconds, nil
	}
	if stepSec <= 0 {
		stepSec = MinuteSeconds
	}
	if stepSec < MinuteSeconds {
		pts, err := s.queryHealthTable(ctx, "node_health_raw", nodeID, fromTS, toTS, stepSec)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, stepSec, nil
		}
		fallback, err := s.queryHealthTable(ctx, "node_health_samples", nodeID, truncateMinute(fromTS), toTS, MinuteSeconds)
		return fallback, MinuteSeconds, err
	}
	pts, err := s.queryHealthTable(ctx, "node_health_samples", nodeID, truncateMinute(fromTS), toTS, stepSec)
	return pts, stepSec, err
}

// QueryHealthHistory aggregates node_health_samples into buckets of stepSec seconds.
func (s *Store) QueryHealthHistory(ctx context.Context, nodeID, fromTS, toTS, stepSec int64) ([]HealthPoint, error) {
	if s == nil || nodeID <= 0 {
		return []HealthPoint{}, nil
	}
	if stepSec < MinuteSeconds {
		stepSec = MinuteSeconds
	}
	return s.queryHealthTable(ctx, "node_health_samples", nodeID, truncateMinute(fromTS), toTS, stepSec)
}

func (s *Store) queryHealthTable(ctx context.Context, table string, nodeID, fromTS, toTS, stepSec int64) ([]HealthPoint, error) {
	if stepSec <= 0 {
		stepSec = 1
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT ts,
		       cpu_steal_pct, cpu_iowait_pct, cpu_sched_p99_us,
		       psi_cpu_some10, psi_mem_some10, psi_io_some10,
		       mem_lat_ns,
		       disk_read_bps, disk_write_bps, disk_read_iops, disk_write_iops,
		       disk_await_ms, disk_util_pct, disk_read_lat_ms, disk_write_lat_ms, disk_fsync_ms,
		       oversell_score
		FROM %s
		WHERE node_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, table), nodeID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type acc struct {
		ts                                   int64
		n                                    int
		stealSum, stealMax, iowaitSum        float64
		schedSum, schedMax                   float64
		psiCPUSum, psiMemSum, psiIOSum       float64
		memSum, memMax                       float64
		memN                                 int
		readBpsSum, writeBpsSum              float64
		readIOPSSum, writeIOPSSum            float64
		awaitSum, awaitMax, utilSum          float64
		rLatSum, wLatSum, fsyncSum, fsyncMax float64
		diskLatN                             int
		scoreSum                             float64
		scoreMax                             int
	}
	byTS := make(map[int64]*acc)
	for rows.Next() {
		var ts, rBps, wBps int64
		var score int
		var steal, iowait, schedP99, psiCPU, psiMem, psiIO, memLat float64
		var rIOPS, wIOPS, awaitMS, utilPct, rLat, wLat, fsyncMS float64
		if err := rows.Scan(&ts,
			&steal, &iowait, &schedP99,
			&psiCPU, &psiMem, &psiIO,
			&memLat,
			&rBps, &wBps, &rIOPS, &wIOPS,
			&awaitMS, &utilPct, &rLat, &wLat, &fsyncMS,
			&score,
		); err != nil {
			return nil, err
		}
		k := ts - (ts % stepSec)
		a := byTS[k]
		if a == nil {
			a = &acc{ts: k}
			byTS[k] = a
		}
		a.n++
		a.stealSum += steal
		if steal > a.stealMax {
			a.stealMax = steal
		}
		a.iowaitSum += iowait
		a.schedSum += schedP99
		if schedP99 > a.schedMax {
			a.schedMax = schedP99
		}
		a.psiCPUSum += psiCPU
		a.psiMemSum += psiMem
		a.psiIOSum += psiIO
		if memLat > 0 {
			a.memSum += memLat
			a.memN++
			if memLat > a.memMax {
				a.memMax = memLat
			}
		}
		a.readBpsSum += float64(rBps)
		a.writeBpsSum += float64(wBps)
		a.readIOPSSum += rIOPS
		a.writeIOPSSum += wIOPS
		a.awaitSum += awaitMS
		if awaitMS > a.awaitMax {
			a.awaitMax = awaitMS
		}
		a.utilSum += utilPct
		if rLat > 0 || wLat > 0 || fsyncMS > 0 {
			a.rLatSum += rLat
			a.wLatSum += wLat
			a.fsyncSum += fsyncMS
			a.diskLatN++
			if fsyncMS > a.fsyncMax {
				a.fsyncMax = fsyncMS
			}
		}
		a.scoreSum += float64(score)
		if score > a.scoreMax {
			a.scoreMax = score
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	out := make([]HealthPoint, 0, len(keys))
	for _, k := range keys {
		a := byTS[k]
		fn := float64(a.n)
		pt := HealthPoint{
			TS:               a.ts,
			Samples:          a.n,
			CPUStealAvg:      round2(a.stealSum / fn),
			CPUStealMax:      round2(a.stealMax),
			CPUIOWaitAvg:     round2(a.iowaitSum / fn),
			CPUSchedP99Avg:   round1(a.schedSum / fn),
			CPUSchedP99Max:   round1(a.schedMax),
			PSICPUSomeAvg:    round2(a.psiCPUSum / fn),
			PSIMemSomeAvg:    round2(a.psiMemSum / fn),
			PSIIOSomeAvg:     round2(a.psiIOSum / fn),
			DiskReadBpsAvg:   math.Round(a.readBpsSum / fn),
			DiskWriteBpsAvg:  math.Round(a.writeBpsSum / fn),
			DiskReadIOPSAvg:  round1(a.readIOPSSum / fn),
			DiskWriteIOPSAvg: round1(a.writeIOPSSum / fn),
			DiskAwaitMSAvg:   round2(a.awaitSum / fn),
			DiskAwaitMSMax:   round2(a.awaitMax),
			DiskUtilAvg:      round1(a.utilSum / fn),
			OversellScoreAvg: round1(a.scoreSum / fn),
			OversellScoreMax: a.scoreMax,
		}
		if a.memN > 0 {
			pt.MemLatNSAvg = round1(a.memSum / float64(a.memN))
			pt.MemLatNSMax = round1(a.memMax)
		}
		if a.diskLatN > 0 {
			dn := float64(a.diskLatN)
			pt.DiskReadLatMSAvg = round2(a.rLatSum / dn)
			pt.DiskWriteLatMSAvg = round2(a.wLatSum / dn)
			pt.DiskFsyncMSAvg = round2(a.fsyncSum / dn)
			pt.DiskFsyncMSMax = round2(a.fsyncMax)
		}
		out = append(out, pt)
	}
	return out, nil
}

// PruneHealthBefore deletes node_health_samples older than cutoffTS.
func (s *Store) PruneHealthBefore(ctx context.Context, cutoffTS int64) (int64, error) {
	if s == nil {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM node_health_samples WHERE ts < ?`, cutoffTS)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
