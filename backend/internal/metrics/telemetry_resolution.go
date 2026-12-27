package metrics

import (
	"context"
	"sort"
)

// QueryTelemetryResolution returns telemetry at the requested stepSec granularity.
// When stepSec < 60, it queries node_telemetry_raw (including CPU user/sys/softirq/iowait/steal breakdown)
// and buckets into stepSec intervals; if no raw rows exist in that window, it falls back seamlessly
// to minutely chunks/hot rows and returns the actual stepSec used.
func (s *Store) QueryTelemetryResolution(
	ctx context.Context,
	nodeID, fromTS, toTS, stepSec int64,
	includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc bool,
) ([]TelemetryPoint, int64, error) {
	if s == nil || nodeID <= 0 {
		return []TelemetryPoint{}, stepSec, nil
	}
	if stepSec <= 0 {
		stepSec = 60
	}
	if stepSec < MinuteSeconds {
		pts, err := s.queryRawBucketed(ctx, nodeID, fromTS, toTS, stepSec, includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc)
		if err != nil {
			return nil, 0, err
		}
		if len(pts) > 0 {
			return pts, stepSec, nil
		}
		// Fallback to minutely storage when requested window is older than raw retention.
		fallbackPts, err := s.QueryTelemetryMinutely(ctx, nodeID, fromTS, toTS, MinuteSeconds, includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc)
		return fallbackPts, MinuteSeconds, err
	}
	pts, err := s.QueryTelemetryMinutely(ctx, nodeID, fromTS, toTS, stepSec, includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc)
	return pts, stepSec, err
}

func (s *Store) queryRawBucketed(
	ctx context.Context,
	nodeID, fromTS, toTS, stepSec int64,
	includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc bool,
) ([]TelemetryPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu, cpu_user, cpu_sys, cpu_softirq, cpu_iowait, cpu_steal,
		       cpu_freq, mem, disk, proc, net_rx, net_tx
		FROM node_telemetry_raw
		WHERE node_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, nodeID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rAcc struct {
		ts                                               int64
		n                                                int
		cpuSum, cpuMin, cpuMax                           float64
		userSum, sysSum, softirqSum, iowaitSum, stealSum float64
		freqSum, freqMin, freqMax                        float64
		memSum, memMin, memMax                           float64
		diskSum, diskMin, diskMax                        float64
		procSum, procMax                                 int
		rxSum, rxMax, txSum, txMax                       float64
	}
	byTS := make(map[int64]*rAcc)
	for rows.Next() {
		var ts int64
		var proc int
		var cpu, user, sys, softirq, iowait, steal, freq, mem, disk, rx, tx float64
		if err := rows.Scan(&ts, &cpu, &user, &sys, &softirq, &iowait, &steal, &freq, &mem, &disk, &proc, &rx, &tx); err != nil {
			return nil, err
		}
		k := ts - (ts % stepSec)
		a := byTS[k]
		if a == nil {
			a = &rAcc{ts: k, cpuMin: cpu, cpuMax: cpu, freqMin: freq, freqMax: freq, memMin: mem, memMax: mem, diskMin: disk, diskMax: disk}
			byTS[k] = a
		}
		a.n++
		a.cpuSum += cpu
		if cpu < a.cpuMin {
			a.cpuMin = cpu
		}
		if cpu > a.cpuMax {
			a.cpuMax = cpu
		}
		a.userSum += user
		a.sysSum += sys
		a.softirqSum += softirq
		a.iowaitSum += iowait
		a.stealSum += steal
		if freq > 0 {
			a.freqSum += freq
			if a.freqMin <= 0 || freq < a.freqMin {
				a.freqMin = freq
			}
			if freq > a.freqMax {
				a.freqMax = freq
			}
		}
		a.memSum += mem
		if mem < a.memMin {
			a.memMin = mem
		}
		if mem > a.memMax {
			a.memMax = mem
		}
		a.diskSum += disk
		if disk < a.diskMin {
			a.diskMin = disk
		}
		if disk > a.diskMax {
			a.diskMax = disk
		}
		a.procSum += proc
		if proc > a.procMax {
			a.procMax = proc
		}
		a.rxSum += rx
		if rx > a.rxMax {
			a.rxMax = rx
		}
		a.txSum += tx
		if tx > a.txMax {
			a.txMax = tx
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(byTS) == 0 {
		return nil, nil
	}
	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	fSlab := make([]float64, 0, len(keys)*22)
	iSlab := make([]int, 0, len(keys))
	takeF := func(v float64) *float64 {
		idx := len(fSlab)
		fSlab = append(fSlab, v)
		return &fSlab[idx]
	}
	takeI := func(v int) *int {
		idx := len(iSlab)
		iSlab = append(iSlab, v)
		return &iSlab[idx]
	}
	out := make([]TelemetryPoint, 0, len(keys))
	for _, k := range keys {
		a := byTS[k]
		fn := float64(a.n)
		pt := TelemetryPoint{TS: a.ts, Samples: a.n}
		if includeCPU {
			pt.CPUAvg = takeF(round1(a.cpuSum / fn))
			pt.CPUMin = takeF(round1(a.cpuMin))
			pt.CPUMax = takeF(round1(a.cpuMax))
			if a.userSum > 0 || a.sysSum > 0 || a.softirqSum > 0 || a.iowaitSum > 0 || a.stealSum > 0 {
				pt.CPUUserAvg = takeF(round1(a.userSum / fn))
				pt.CPUSysAvg = takeF(round1(a.sysSum / fn))
				pt.CPUSoftIRQAvg = takeF(round1(a.softirqSum / fn))
				pt.CPUIOWaitAvg = takeF(round1(a.iowaitSum / fn))
				pt.CPUStealAvg = takeF(round1(a.stealSum / fn))
			}
		}
		if includeFreq && (a.freqSum > 0 || a.freqMax > 0) {
			pt.CPUFreqAvgMHz = takeF(round1(a.freqSum / fn))
			pt.CPUFreqMinMHz = takeF(round1(a.freqMin))
			pt.CPUFreqMaxMHz = takeF(round1(a.freqMax))
		}
		if includeMem {
			pt.MemAvg = takeF(round1(a.memSum / fn))
			pt.MemMin = takeF(round1(a.memMin))
			pt.MemMax = takeF(round1(a.memMax))
		}
		if includeDisk {
			pt.DiskAvg = takeF(round1(a.diskSum / fn))
			pt.DiskMin = takeF(round1(a.diskMin))
			pt.DiskMax = takeF(round1(a.diskMax))
		}
		if includeNet {
			pt.NetRxAvgBps = takeF(round1(a.rxSum / fn))
			pt.NetRxMaxBps = takeF(round1(a.rxMax))
			pt.NetTxAvgBps = takeF(round1(a.txSum / fn))
			pt.NetTxMaxBps = takeF(round1(a.txMax))
		}
		if includeProc {
			pt.ProcessAvg = takeF(round1(float64(a.procSum) / fn))
			pt.ProcessMax = takeI(a.procMax)
		}
		out = append(out, pt)
	}
	return out, nil
}
