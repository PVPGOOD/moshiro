package metrics

import (
	"context"
	"fmt"
	"time"
)

type TelemetrySample struct {
	NodeID           int64
	TS               int64
	CPUPercent       float64
	CPUUserPct       float64
	CPUSysPct        float64
	CPUSoftIRQPct    float64
	CPUIOWaitPct     float64
	CPUStealPct      float64
	CPUFreqMHz       float64
	MemPercent       float64
	DiskPercent      float64
	ProcessCount     int
	NetRxBytesPerSec uint64
	NetTxBytesPerSec uint64
}

type TelemetryPoint struct {
	TS            int64    `json:"ts"`
	Samples       int      `json:"samples"`
	CPUAvg        *float64 `json:"cpu_avg,omitempty"`
	CPUMin        *float64 `json:"cpu_min,omitempty"`
	CPUMax        *float64 `json:"cpu_max,omitempty"`
	CPUUserAvg    *float64 `json:"cpu_user_avg,omitempty"`
	CPUSysAvg     *float64 `json:"cpu_sys_avg,omitempty"`
	CPUSoftIRQAvg *float64 `json:"cpu_softirq_avg,omitempty"`
	CPUIOWaitAvg  *float64 `json:"cpu_iowait_avg,omitempty"`
	CPUStealAvg   *float64 `json:"cpu_steal_avg,omitempty"`
	CPUFreqAvgMHz *float64 `json:"cpu_freq_avg_mhz,omitempty"`
	CPUFreqMinMHz *float64 `json:"cpu_freq_min_mhz,omitempty"`
	CPUFreqMaxMHz *float64 `json:"cpu_freq_max_mhz,omitempty"`
	MemAvg        *float64 `json:"mem_avg,omitempty"`
	MemMin        *float64 `json:"mem_min,omitempty"`
	MemMax        *float64 `json:"mem_max,omitempty"`
	DiskAvg       *float64 `json:"disk_avg,omitempty"`
	DiskMin       *float64 `json:"disk_min,omitempty"`
	DiskMax       *float64 `json:"disk_max,omitempty"`
	NetRxAvgBps   *float64 `json:"net_rx_avg_bps,omitempty"`
	NetRxMaxBps   *float64 `json:"net_rx_max_bps,omitempty"`
	NetTxAvgBps   *float64 `json:"net_tx_avg_bps,omitempty"`
	NetTxMaxBps   *float64 `json:"net_tx_max_bps,omitempty"`
	ProcessAvg    *float64 `json:"process_avg,omitempty"`
	ProcessMax    *int     `json:"process_max,omitempty"`
}

func (s *Store) RecordTelemetry(ctx context.Context, sample TelemetrySample) error {
	return s.RecordTelemetryBatch(ctx, []TelemetrySample{sample})
}

// RecordTelemetryBatch pre-aggregates minutely and hourly buckets in memory before writing,
// cutting WAL write amplification compared with per-sample upserts.
func (s *Store) RecordTelemetryBatch(ctx context.Context, samples []TelemetrySample) error {
	if s == nil || len(samples) == 0 {
		return nil
	}
	type aggKey struct {
		nodeID int64
		bucket int64
	}
	minAgg := make(map[aggKey]*telemetryAcc)
	hourAgg := make(map[aggKey]*telemetryAcc)
	validRaw := make([]TelemetrySample, 0, len(samples))
	nowUnix := time.Now().UTC().Unix()

	for _, sm := range samples {
		if sm.NodeID <= 0 {
			continue
		}
		if sm.TS <= 0 {
			sm.TS = nowUnix
		}
		validRaw = append(validRaw, sm)
		rx := float64(sm.NetRxBytesPerSec)
		tx := float64(sm.NetTxBytesPerSec)
		mk := aggKey{nodeID: sm.NodeID, bucket: truncateMinute(sm.TS)}
		if a := minAgg[mk]; a != nil {
			a.mergeFreq(1, sm.CPUPercent, sm.CPUPercent, sm.CPUPercent, sm.CPUFreqMHz, sm.CPUFreqMHz, sm.CPUFreqMHz,
				sm.MemPercent, sm.MemPercent, sm.MemPercent, sm.DiskPercent, sm.DiskPercent, sm.DiskPercent,
				sm.ProcessCount, sm.ProcessCount, rx, rx, tx, tx)
		} else {
			a := &telemetryAcc{ts: mk.bucket}
			a.mergeFreq(1, sm.CPUPercent, sm.CPUPercent, sm.CPUPercent, sm.CPUFreqMHz, sm.CPUFreqMHz, sm.CPUFreqMHz,
				sm.MemPercent, sm.MemPercent, sm.MemPercent, sm.DiskPercent, sm.DiskPercent, sm.DiskPercent,
				sm.ProcessCount, sm.ProcessCount, rx, rx, tx, tx)
			minAgg[mk] = a
		}
		hk := aggKey{nodeID: sm.NodeID, bucket: truncateHour(sm.TS)}
		if a := hourAgg[hk]; a != nil {
			a.mergeFreq(1, sm.CPUPercent, sm.CPUPercent, sm.CPUPercent, sm.CPUFreqMHz, sm.CPUFreqMHz, sm.CPUFreqMHz,
				sm.MemPercent, sm.MemPercent, sm.MemPercent, sm.DiskPercent, sm.DiskPercent, sm.DiskPercent,
				sm.ProcessCount, sm.ProcessCount, rx, rx, tx, tx)
		} else {
			a := &telemetryAcc{ts: hk.bucket}
			a.mergeFreq(1, sm.CPUPercent, sm.CPUPercent, sm.CPUPercent, sm.CPUFreqMHz, sm.CPUFreqMHz, sm.CPUFreqMHz,
				sm.MemPercent, sm.MemPercent, sm.MemPercent, sm.DiskPercent, sm.DiskPercent, sm.DiskPercent,
				sm.ProcessCount, sm.ProcessCount, rx, rx, tx, tx)
			hourAgg[hk] = a
		}
	}
	if len(validRaw) == 0 {
		return nil
	}

	txDB, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rawStmt, err := txDB.PrepareContext(ctx, `
		INSERT OR REPLACE INTO node_telemetry_raw (
			node_id, ts, cpu, cpu_user, cpu_sys, cpu_softirq, cpu_iowait, cpu_steal, cpu_freq, mem, disk, proc, net_rx, net_tx
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = txDB.Rollback()
		return err
	}
	defer rawStmt.Close()
	for _, sm := range validRaw {
		if _, err := rawStmt.ExecContext(ctx, sm.NodeID, sm.TS, sm.CPUPercent, sm.CPUUserPct, sm.CPUSysPct, sm.CPUSoftIRQPct, sm.CPUIOWaitPct, sm.CPUStealPct, sm.CPUFreqMHz, sm.MemPercent, sm.DiskPercent, sm.ProcessCount, float64(sm.NetRxBytesPerSec), float64(sm.NetTxBytesPerSec)); err != nil {
			_ = txDB.Rollback()
			return err
		}
	}

	const rollupSQL = `
		INSERT INTO %s (
			node_id, bucket_ts, sample_count,
			cpu_sum, cpu_min, cpu_max,
			cpu_freq_sum, cpu_freq_min, cpu_freq_max,
			mem_sum, mem_min, mem_max,
			disk_sum, disk_min, disk_max,
			proc_sum, proc_max,
			net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, bucket_ts) DO UPDATE SET
			sample_count = sample_count + excluded.sample_count,
			cpu_sum = cpu_sum + excluded.cpu_sum,
			cpu_min = MIN(cpu_min, excluded.cpu_min),
			cpu_max = MAX(cpu_max, excluded.cpu_max),
			cpu_freq_sum = cpu_freq_sum + excluded.cpu_freq_sum,
			cpu_freq_min = CASE WHEN cpu_freq_min <= 0 THEN excluded.cpu_freq_min WHEN excluded.cpu_freq_min <= 0 THEN cpu_freq_min ELSE MIN(cpu_freq_min, excluded.cpu_freq_min) END,
			cpu_freq_max = MAX(cpu_freq_max, excluded.cpu_freq_max),
			mem_sum = mem_sum + excluded.mem_sum,
			mem_min = MIN(mem_min, excluded.mem_min),
			mem_max = MAX(mem_max, excluded.mem_max),
			disk_sum = disk_sum + excluded.disk_sum,
			disk_min = MIN(disk_min, excluded.disk_min),
			disk_max = MAX(disk_max, excluded.disk_max),
			proc_sum = proc_sum + excluded.proc_sum,
			proc_max = MAX(proc_max, excluded.proc_max),
			net_rx_sum = net_rx_sum + excluded.net_rx_sum,
			net_rx_max = MAX(net_rx_max, excluded.net_rx_max),
			net_tx_sum = net_tx_sum + excluded.net_tx_sum,
			net_tx_max = MAX(net_tx_max, excluded.net_tx_max)
	`
	flushRollup := func(table string, data map[aggKey]*telemetryAcc) error {
		stmt, err := txDB.PrepareContext(ctx, fmt.Sprintf(rollupSQL, table))
		if err != nil {
			return err
		}
		defer stmt.Close()
		for k, a := range data {
			if _, err := stmt.ExecContext(ctx,
				k.nodeID, k.bucket, a.count,
				a.cpuSum, a.cpuMin, a.cpuMax,
				a.freqSum, a.freqMin, a.freqMax,
				a.memSum, a.memMin, a.memMax,
				a.diskSum, a.diskMin, a.diskMax,
				a.procSum, a.procMax,
				a.rxSum, a.rxMax, a.txSum, a.txMax,
			); err != nil {
				return err
			}
		}
		return nil
	}
	if err := flushRollup("node_telemetry_minutely", minAgg); err != nil {
		_ = txDB.Rollback()
		return err
	}
	if err := flushRollup("node_telemetry_hourly", hourAgg); err != nil {
		_ = txDB.Rollback()
		return err
	}
	return txDB.Commit()
}

type telemetryAcc struct {
	ts      int64
	count   int
	cpuSum  float64
	cpuMin  float64
	cpuMax  float64
	freqSum float64
	freqMin float64
	freqMax float64
	memSum  float64
	memMin  float64
	memMax  float64
	diskSum float64
	diskMin float64
	diskMax float64
	procSum int
	procMax int
	rxSum   float64
	rxMax   float64
	txSum   float64
	txMax   float64
}

func (a *telemetryAcc) mergeFreq(count int, cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax float64, procSum, procMax int, rxSum, rxMax, txSum, txMax float64) {
	if count <= 0 {
		count = 1
	}
	if a.count == 0 {
		a.count = count
		a.cpuSum, a.cpuMin, a.cpuMax = cpuSum, cpuMin, cpuMax
		a.freqSum, a.freqMin, a.freqMax = freqSum, freqMin, freqMax
		a.memSum, a.memMin, a.memMax = memSum, memMin, memMax
		a.diskSum, a.diskMin, a.diskMax = diskSum, diskMin, diskMax
		a.procSum, a.procMax = procSum, procMax
		a.rxSum, a.rxMax = rxSum, rxMax
		a.txSum, a.txMax = txSum, txMax
		return
	}
	a.count += count
	a.cpuSum += cpuSum
	if cpuMin < a.cpuMin {
		a.cpuMin = cpuMin
	}
	if cpuMax > a.cpuMax {
		a.cpuMax = cpuMax
	}
	a.freqSum += freqSum
	if freqMin > 0 && (a.freqMin <= 0 || freqMin < a.freqMin) {
		a.freqMin = freqMin
	}
	if freqMax > a.freqMax {
		a.freqMax = freqMax
	}
	a.memSum += memSum
	if memMin < a.memMin {
		a.memMin = memMin
	}
	if memMax > a.memMax {
		a.memMax = memMax
	}
	a.diskSum += diskSum
	if diskMin < a.diskMin {
		a.diskMin = diskMin
	}
	if diskMax > a.diskMax {
		a.diskMax = diskMax
	}
	a.procSum += procSum
	if procMax > a.procMax {
		a.procMax = procMax
	}
	a.rxSum += rxSum
	if rxMax > a.rxMax {
		a.rxMax = rxMax
	}
	a.txSum += txSum
	if txMax > a.txMax {
		a.txMax = txMax
	}
}

func (a *telemetryAcc) toPointEx(includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc bool) TelemetryPoint {
	c := a.count
	if c <= 0 {
		c = 1
	}
	pt := TelemetryPoint{TS: a.ts, Samples: c}
	if includeCPU {
		avg := round1(a.cpuSum / float64(c))
		lo, hi := round1(a.cpuMin), round1(a.cpuMax)
		pt.CPUAvg, pt.CPUMin, pt.CPUMax = &avg, &lo, &hi
	}
	if includeFreq && (a.freqSum > 0 || a.freqMax > 0) {
		avg := round1(a.freqSum / float64(c))
		lo, hi := round1(a.freqMin), round1(a.freqMax)
		pt.CPUFreqAvgMHz, pt.CPUFreqMinMHz, pt.CPUFreqMaxMHz = &avg, &lo, &hi
	}
	if includeMem {
		avg := round1(a.memSum / float64(c))
		lo, hi := round1(a.memMin), round1(a.memMax)
		pt.MemAvg, pt.MemMin, pt.MemMax = &avg, &lo, &hi
	}
	if includeDisk {
		avg := round1(a.diskSum / float64(c))
		lo, hi := round1(a.diskMin), round1(a.diskMax)
		pt.DiskAvg, pt.DiskMin, pt.DiskMax = &avg, &lo, &hi
	}
	if includeNet {
		ra, rm := round1(a.rxSum/float64(c)), round1(a.rxMax)
		ta, tm := round1(a.txSum/float64(c)), round1(a.txMax)
		pt.NetRxAvgBps, pt.NetRxMaxBps = &ra, &rm
		pt.NetTxAvgBps, pt.NetTxMaxBps = &ta, &tm
	}
	if includeProc {
		avg := round1(float64(a.procSum) / float64(c))
		pm := a.procMax
		pt.ProcessAvg, pt.ProcessMax = &avg, &pm
	}
	return pt
}

type rawTelemetryRow struct {
	ts   int64
	cpu  float64
	freq float64
	mem  float64
	disk float64
	proc int
	rx   float64
	tx   float64
}

func (r rawTelemetryRow) toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc bool) TelemetryPoint {
	a := telemetryAcc{ts: r.ts}
	a.mergeFreq(1, r.cpu, r.cpu, r.cpu, r.freq, r.freq, r.freq, r.mem, r.mem, r.mem, r.disk, r.disk, r.disk, r.proc, r.proc, r.rx, r.rx, r.tx, r.tx)
	return a.toPointEx(includeCPU, includeCPU && r.freq > 0, includeMem, includeDisk, includeNet, includeProc)
}

func decimateRawPeakPreserving(rows []rawTelemetryRow, maxPoints int) []rawTelemetryRow {
	n := len(rows)
	if n <= maxPoints || maxPoints < 4 {
		return rows
	}
	buckets := (maxPoints - 2) / 2
	if buckets < 1 {
		buckets = 1
	}
	out := make([]rawTelemetryRow, 0, maxPoints)
	out = append(out, rows[0])
	interior := n - 2
	for b := 0; b < buckets; b++ {
		start := 1 + (b * interior / buckets)
		end := 1 + ((b + 1) * interior / buckets)
		if end > n-1 {
			end = n - 1
		}
		if start >= end {
			continue
		}
		minIdx, maxIdx := start, start
		minScore := rows[start].cpu + rows[start].mem*0.1
		maxScore := rows[start].cpu + rows[start].mem*0.1
		for i := start + 1; i < end; i++ {
			score := rows[i].cpu + rows[i].mem*0.1
			if score < minScore {
				minScore = score
				minIdx = i
			}
			if score > maxScore {
				maxScore = score
				maxIdx = i
			}
		}
		if minIdx == maxIdx {
			out = append(out, rows[minIdx])
		} else if minIdx < maxIdx {
			out = append(out, rows[minIdx], rows[maxIdx])
		} else {
			out = append(out, rows[maxIdx], rows[minIdx])
		}
	}
	out = append(out, rows[n-1])
	return out
}

func (s *Store) queryRawTelemetry(ctx context.Context, nodeID, fromTS, toTS int64, includeCPU, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu, cpu_freq, mem, disk, proc, net_rx, net_tx
		FROM node_telemetry_raw
		WHERE node_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, nodeID, fromTS, toTS)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var raw []rawTelemetryRow
	for rows.Next() {
		var r rawTelemetryRow
		if err := rows.Scan(&r.ts, &r.cpu, &r.freq, &r.mem, &r.disk, &r.proc, &r.rx, &r.tx); err != nil {
			return nil, 0, err
		}
		raw = append(raw, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(raw) == 0 {
		return nil, 1, nil
	}
	effStep := 1
	if len(raw) > 900 {
		raw = decimateRawPeakPreserving(raw, 720)
		span := raw[len(raw)-1].ts - raw[0].ts
		if span > 0 && len(raw) > 1 {
			effStep = int(span / int64(len(raw)-1))
			if effStep < 1 {
				effStep = 1
			}
		}
	}
	out := make([]TelemetryPoint, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc))
	}
	return out, effStep, nil
}

func (s *Store) queryRollupTelemetry(ctx context.Context, table string, nodeID, fromTS, toTS, step int64, includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT bucket_ts, sample_count,
		       cpu_sum, cpu_min, cpu_max,
		       cpu_freq_sum, cpu_freq_min, cpu_freq_max,
		       mem_sum, mem_min, mem_max,
		       disk_sum, disk_min, disk_max,
		       proc_sum, proc_max,
		       net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		FROM %s
		WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, table), nodeID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TelemetryPoint
	var cur *telemetryAcc
	for rows.Next() {
		var ts int64
		var count, procSum, procMax int
		var cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, rxSum, rxMax, txSum, txMax float64
		if err := rows.Scan(&ts, &count, &cpuSum, &cpuMin, &cpuMax, &freqSum, &freqMin, &freqMax, &memSum, &memMin, &memMax, &diskSum, &diskMin, &diskMax, &procSum, &procMax, &rxSum, &rxMax, &txSum, &txMax); err != nil {
			return nil, err
		}
		bTS := ts
		if step > 0 {
			bTS = ts - (ts % step)
		}
		if cur == nil || cur.ts != bTS {
			if cur != nil {
				out = append(out, cur.toPointEx(includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc))
			}
			cur = &telemetryAcc{ts: bTS}
		}
		cur.mergeFreq(count, cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, procSum, procMax, rxSum, rxMax, txSum, txMax)
	}
	if cur != nil {
		out = append(out, cur.toPointEx(includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc))
	}
	return out, rows.Err()
}

// QueryTelemetryAdaptive automatically chooses raw (<=2h), minutely (hot+compressed chunks), or hourly storage.
func (s *Store) QueryTelemetryAdaptive(ctx context.Context, nodeID, fromTS, toTS int64, includeCPU, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, int, error) {
	if s == nil {
		return []TelemetryPoint{}, HourSeconds, nil
	}
	if !includeCPU && !includeMem && !includeDisk && !includeNet && !includeProc {
		return []TelemetryPoint{}, HourSeconds, nil
	}
	span := toTS - fromTS
	if span < 1 {
		span = 1
	}
	step := TelemetryStepForSpan(span)
	now := time.Now().UTC().Unix()

	if span <= 2*HourSeconds && fromTS >= now-RawRetentionSec-60 {
		pts, effStep, err := s.queryRawTelemetry(ctx, nodeID, fromTS, toTS, includeCPU, includeMem, includeDisk, includeNet, includeProc)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, effStep, nil
		}
	}

	if span <= 48*HourSeconds {
		minStep := step
		if minStep < MinuteSeconds {
			minStep = MinuteSeconds
		}
		pts, err := s.QueryTelemetryMinutely(ctx, nodeID, fromTS, toTS, minStep, includeCPU, includeCPU, includeMem, includeDisk, includeNet, includeProc)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, int(minStep), nil
		}
	}

	pts, err := s.queryRollupTelemetry(ctx, "node_telemetry_hourly", nodeID, truncateHour(fromTS), toTS, HourSeconds, includeCPU, includeCPU, includeMem, includeDisk, includeNet, includeProc)
	if err != nil {
		return nil, 0, err
	}
	if pts == nil {
		pts = []TelemetryPoint{}
	}
	return pts, HourSeconds, nil
}

func (s *Store) QueryTelemetry(ctx context.Context, nodeID, fromTS, toTS int64, includeCPU, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, error) {
	if s == nil {
		return []TelemetryPoint{}, nil
	}
	if !includeCPU && !includeMem && !includeDisk && !includeNet && !includeProc {
		return []TelemetryPoint{}, nil
	}
	pts, err := s.queryRollupTelemetry(ctx, "node_telemetry_hourly", nodeID, fromTS, toTS, 0, includeCPU, false, includeMem, includeDisk, includeNet, includeProc)
	if err != nil {
		return nil, err
	}
	if pts == nil {
		pts = []TelemetryPoint{}
	}
	return pts, nil
}

// ActiveTelemetryDays returns distinct UTC dates (YYYY-MM-DD) within the 90-day window that have telemetry data.
func (s *Store) ActiveTelemetryDays(ctx context.Context, nodeID int64) ([]string, error) {
	if s == nil {
		return []string{}, nil
	}
	cutoff := time.Now().UTC().Unix() - MaxWindowSec
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT strftime('%Y-%m-%d', bucket_ts, 'unixepoch') AS d
		FROM node_telemetry_hourly
		WHERE node_id = ? AND bucket_ts >= ?
		ORDER BY d ASC
	`, nodeID, cutoff)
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
