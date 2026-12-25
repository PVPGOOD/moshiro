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
	MemPercent       float64
	DiskPercent      float64
	ProcessCount     int
	NetRxBytesPerSec uint64
	NetTxBytesPerSec uint64
}

type TelemetryPoint struct {
	TS          int64    `json:"ts"`
	Samples     int      `json:"samples"`
	CPUAvg      *float64 `json:"cpu_avg,omitempty"`
	CPUMin      *float64 `json:"cpu_min,omitempty"`
	CPUMax      *float64 `json:"cpu_max,omitempty"`
	MemAvg      *float64 `json:"mem_avg,omitempty"`
	MemMin      *float64 `json:"mem_min,omitempty"`
	MemMax      *float64 `json:"mem_max,omitempty"`
	DiskAvg     *float64 `json:"disk_avg,omitempty"`
	DiskMin     *float64 `json:"disk_min,omitempty"`
	DiskMax     *float64 `json:"disk_max,omitempty"`
	NetRxAvgBps *float64 `json:"net_rx_avg_bps,omitempty"`
	NetRxMaxBps *float64 `json:"net_rx_max_bps,omitempty"`
	NetTxAvgBps *float64 `json:"net_tx_avg_bps,omitempty"`
	NetTxMaxBps *float64 `json:"net_tx_max_bps,omitempty"`
	ProcessAvg  *float64 `json:"process_avg,omitempty"`
	ProcessMax  *int     `json:"process_max,omitempty"`
}

func (s *Store) RecordTelemetry(ctx context.Context, sample TelemetrySample) error {
	return s.RecordTelemetryBatch(ctx, []TelemetrySample{sample})
}

// RecordTelemetryBatch persists a batch of 1-second samples into raw, minutely, and hourly tables in one transaction.
func (s *Store) RecordTelemetryBatch(ctx context.Context, samples []TelemetrySample) error {
	if s == nil || len(samples) == 0 {
		return nil
	}
	txDB, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	const rollupSQL = `
		INSERT INTO %s (
			node_id, bucket_ts, sample_count,
			cpu_sum, cpu_min, cpu_max,
			mem_sum, mem_min, mem_max,
			disk_sum, disk_min, disk_max,
			proc_sum, proc_max,
			net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		) VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, bucket_ts) DO UPDATE SET
			sample_count = sample_count + 1,
			cpu_sum = cpu_sum + excluded.cpu_sum,
			cpu_min = MIN(cpu_min, excluded.cpu_min),
			cpu_max = MAX(cpu_max, excluded.cpu_max),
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
	minSQL := fmt.Sprintf(rollupSQL, "node_telemetry_minutely")
	hourSQL := fmt.Sprintf(rollupSQL, "node_telemetry_hourly")
	for _, sample := range samples {
		if sample.NodeID <= 0 {
			continue
		}
		ts := sample.TS
		if ts <= 0 {
			ts = time.Now().UTC().Unix()
		}
		minBucket := truncateMinute(ts)
		hourBucket := truncateHour(ts)
		rx := float64(sample.NetRxBytesPerSec)
		tx := float64(sample.NetTxBytesPerSec)

		if _, err := txDB.ExecContext(ctx, `
			INSERT OR REPLACE INTO node_telemetry_raw (
				node_id, ts, cpu, mem, disk, proc, net_rx, net_tx
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, sample.NodeID, ts, sample.CPUPercent, sample.MemPercent, sample.DiskPercent, sample.ProcessCount, rx, tx); err != nil {
			_ = txDB.Rollback()
			return err
		}
		if _, err := txDB.ExecContext(ctx, minSQL,
			sample.NodeID, minBucket,
			sample.CPUPercent, sample.CPUPercent, sample.CPUPercent,
			sample.MemPercent, sample.MemPercent, sample.MemPercent,
			sample.DiskPercent, sample.DiskPercent, sample.DiskPercent,
			sample.ProcessCount, sample.ProcessCount,
			rx, rx, tx, tx); err != nil {
			_ = txDB.Rollback()
			return err
		}
		if _, err := txDB.ExecContext(ctx, hourSQL,
			sample.NodeID, hourBucket,
			sample.CPUPercent, sample.CPUPercent, sample.CPUPercent,
			sample.MemPercent, sample.MemPercent, sample.MemPercent,
			sample.DiskPercent, sample.DiskPercent, sample.DiskPercent,
			sample.ProcessCount, sample.ProcessCount,
			rx, rx, tx, tx); err != nil {
			_ = txDB.Rollback()
			return err
		}
	}
	return txDB.Commit()
}

type telemetryAcc struct {
	ts      int64
	count   int
	cpuSum  float64
	cpuMin  float64
	cpuMax  float64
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

func (a *telemetryAcc) merge(count int, cpuSum, cpuMin, cpuMax, memSum, memMin, memMax, diskSum, diskMin, diskMax float64, procSum, procMax int, rxSum, rxMax, txSum, txMax float64) {
	if count <= 0 {
		count = 1
	}
	if a.count == 0 {
		a.count = count
		a.cpuSum, a.cpuMin, a.cpuMax = cpuSum, cpuMin, cpuMax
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

func (a *telemetryAcc) toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc bool) TelemetryPoint {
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
	mem  float64
	disk float64
	proc int
	rx   float64
	tx   float64
}

func (r rawTelemetryRow) toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc bool) TelemetryPoint {
	a := telemetryAcc{ts: r.ts}
	a.merge(1, r.cpu, r.cpu, r.cpu, r.mem, r.mem, r.mem, r.disk, r.disk, r.disk, r.proc, r.proc, r.rx, r.rx, r.tx, r.tx)
	return a.toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc)
}

// decimateRawPeakPreserving reduces large raw sequences while preserving exact local min/max peaks and timestamps.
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
		SELECT ts, cpu, mem, disk, proc, net_rx, net_tx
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
		if err := rows.Scan(&r.ts, &r.cpu, &r.mem, &r.disk, &r.proc, &r.rx, &r.tx); err != nil {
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

func (s *Store) queryRollupTelemetry(ctx context.Context, table string, nodeID, fromTS, toTS, step int64, includeCPU, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT bucket_ts, sample_count,
		       cpu_sum, cpu_min, cpu_max,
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
		var cpuSum, cpuMin, cpuMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, rxSum, rxMax, txSum, txMax float64
		if err := rows.Scan(&ts, &count, &cpuSum, &cpuMin, &cpuMax, &memSum, &memMin, &memMax, &diskSum, &diskMin, &diskMax, &procSum, &procMax, &rxSum, &rxMax, &txSum, &txMax); err != nil {
			return nil, err
		}
		bTS := ts
		if step > 0 {
			bTS = ts - (ts % step)
		}
		if cur == nil || cur.ts != bTS {
			if cur != nil {
				out = append(out, cur.toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc))
			}
			cur = &telemetryAcc{ts: bTS}
		}
		cur.merge(count, cpuSum, cpuMin, cpuMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, procSum, procMax, rxSum, rxMax, txSum, txMax)
	}
	if cur != nil {
		out = append(out, cur.toPoint(includeCPU, includeMem, includeDisk, includeNet, includeProc))
	}
	return out, rows.Err()
}

// QueryTelemetryAdaptive automatically chooses raw (<=1h), minutely (<=48h), or hourly (>48h/historical) storage.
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

	if span <= 2*HourSeconds && fromTS >= now-RawRetentionSec {
		pts, effStep, err := s.queryRawTelemetry(ctx, nodeID, fromTS, toTS, includeCPU, includeMem, includeDisk, includeNet, includeProc)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, effStep, nil
		}
	}

	if span <= 48*HourSeconds && fromTS >= now-MinutelyRetentionSec {
		minStep := step
		if minStep < MinuteSeconds {
			minStep = MinuteSeconds
		}
		pts, err := s.queryRollupTelemetry(ctx, "node_telemetry_minutely", nodeID, truncateMinute(fromTS), toTS, minStep, includeCPU, includeMem, includeDisk, includeNet, includeProc)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, int(minStep), nil
		}
	}

	pts, err := s.queryRollupTelemetry(ctx, "node_telemetry_hourly", nodeID, truncateHour(fromTS), toTS, HourSeconds, includeCPU, includeMem, includeDisk, includeNet, includeProc)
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
	pts, err := s.queryRollupTelemetry(ctx, "node_telemetry_hourly", nodeID, fromTS, toTS, 0, includeCPU, includeMem, includeDisk, includeNet, includeProc)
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
