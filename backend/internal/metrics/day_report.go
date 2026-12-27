package metrics

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// DayTelemetrySummary summarizes a node's host telemetry over one calendar day.
type DayTelemetrySummary struct {
	Minutes       int     `json:"minutes"`
	CPUAvg        float64 `json:"cpu_avg"`
	CPUMax        float64 `json:"cpu_max"`
	CPUFreqAvgMHz float64 `json:"cpu_freq_avg_mhz,omitempty"`
	CPUFreqMinMHz float64 `json:"cpu_freq_min_mhz,omitempty"`
	CPUFreqMaxMHz float64 `json:"cpu_freq_max_mhz,omitempty"`
	MemAvg        float64 `json:"mem_avg"`
	MemMax        float64 `json:"mem_max"`
	DiskAvg       float64 `json:"disk_avg"`
	DiskMax       float64 `json:"disk_max"`
	ProcAvg       float64 `json:"proc_avg,omitempty"`
	ProcMax       int     `json:"proc_max,omitempty"`
	NetRxAvgBps   float64 `json:"net_rx_avg_bps"`
	NetRxMaxBps   float64 `json:"net_rx_max_bps"`
	NetTxAvgBps   float64 `json:"net_tx_avg_bps"`
	NetTxMaxBps   float64 `json:"net_tx_max_bps"`
}

// DayHealthSummary summarizes oversell/contention, memory latency, and disk I/O over one calendar day.
type DayHealthSummary struct {
	Minutes          int     `json:"minutes"`
	OversellScoreAvg float64 `json:"oversell_score_avg"`
	OversellScoreMax int     `json:"oversell_score_max"`
	WorstLevel       string  `json:"worst_level"`
	WorstLabel       string  `json:"worst_label"`
	WorstTone        string  `json:"worst_tone"`
	PlentyMin        int     `json:"plenty_min"`
	NormalMin        int     `json:"normal_min"`
	ContentionMin    int     `json:"contention_min"`
	OversoldMin      int     `json:"oversold_min"`
	CPUStealAvg      float64 `json:"cpu_steal_avg"`
	CPUStealMax      float64 `json:"cpu_steal_max"`
	CPUIOWaitAvg     float64 `json:"cpu_iowait_avg"`
	CPUSchedP99Avg   float64 `json:"cpu_sched_p99_us_avg,omitempty"`
	CPUSchedP99Max   float64 `json:"cpu_sched_p99_us_max,omitempty"`
	PSICPUSomeAvg    float64 `json:"psi_cpu_some10_avg,omitempty"`
	PSIMemSomeAvg    float64 `json:"psi_mem_some10_avg,omitempty"`
	PSIIOSomeAvg     float64 `json:"psi_io_some10_avg,omitempty"`
	MemLatNSAvg      float64 `json:"mem_lat_ns_avg,omitempty"`
	MemLatNSMax      float64 `json:"mem_lat_ns_max,omitempty"`
	DiskReadBpsAvg   float64 `json:"disk_read_bps_avg,omitempty"`
	DiskWriteBpsAvg  float64 `json:"disk_write_bps_avg,omitempty"`
	DiskReadIOPSAvg  float64 `json:"disk_read_iops_avg,omitempty"`
	DiskWriteIOPSAvg float64 `json:"disk_write_iops_avg,omitempty"`
	DiskAwaitMSAvg   float64 `json:"disk_await_ms_avg,omitempty"`
	DiskAwaitMSMax   float64 `json:"disk_await_ms_max,omitempty"`
	DiskReadLatAvg   float64 `json:"disk_read_lat_ms_avg,omitempty"`
	DiskWriteLatAvg  float64 `json:"disk_write_lat_ms_avg,omitempty"`
	DiskFsyncMSAvg   float64 `json:"disk_fsync_ms_avg,omitempty"`
	DiskFsyncMSMax   float64 `json:"disk_fsync_ms_max,omitempty"`
}

// DayWorstMinute captures one of the highest-contention minutes in a day for root-cause triage.
type DayWorstMinute struct {
	TS            int64    `json:"ts"`
	TimeISO       string   `json:"time_iso"`
	OversellScore int      `json:"oversell_score"`
	OversellLevel string   `json:"oversell_level"`
	OversellLabel string   `json:"oversell_label"`
	Reasons       []string `json:"reasons,omitempty"`
	CPUStealPct   float64  `json:"cpu_steal_pct,omitempty"`
	CPUSchedP99   float64  `json:"cpu_sched_p99_us,omitempty"`
	MemLatNS      float64  `json:"mem_lat_ns,omitempty"`
	DiskAwaitMS   float64  `json:"disk_await_ms,omitempty"`
	DiskFsyncMS   float64  `json:"disk_fsync_ms,omitempty"`
}

// DayProcAggregate summarizes one process name across all snapshots captured on a day.
type DayProcAggregate struct {
	Comm        string  `json:"comm"`
	SeenCount   int     `json:"seen_count"`
	CPUAvg      float64 `json:"cpu_avg"`
	CPUMax      float64 `json:"cpu_max"`
	RSSMaxBytes uint64  `json:"rss_max_bytes"`
	IOMaxBps    uint64  `json:"io_max_bps,omitempty"`
}

// DayHourBucket combines telemetry and health rollups for one hour of a day.
type DayHourBucket struct {
	Hour             int     `json:"hour"`
	TS               int64   `json:"ts"`
	CPUAvg           float64 `json:"cpu_avg,omitempty"`
	MemAvg           float64 `json:"mem_avg,omitempty"`
	CPUStealAvg      float64 `json:"cpu_steal_avg,omitempty"`
	CPUSchedP99Avg   float64 `json:"cpu_sched_p99_us_avg,omitempty"`
	MemLatNSAvg      float64 `json:"mem_lat_ns_avg,omitempty"`
	DiskFsyncMSAvg   float64 `json:"disk_fsync_ms_avg,omitempty"`
	DiskAwaitMSAvg   float64 `json:"disk_await_ms_avg,omitempty"`
	OversellScoreAvg float64 `json:"oversell_score_avg,omitempty"`
	OversellScoreMax int     `json:"oversell_score_max,omitempty"`
}

// NodeDayReport is a compact, AI-friendly summary of everything observed on a node during one calendar day.
type NodeDayReport struct {
	Day          string               `json:"day"`
	TZOffsetMin  int                  `json:"tz_offset_min"`
	FromTS       int64                `json:"from"`
	ToTS         int64                `json:"to"`
	Telemetry    *DayTelemetrySummary `json:"telemetry,omitempty"`
	Health       *DayHealthSummary    `json:"health,omitempty"`
	WorstMinutes []DayWorstMinute     `json:"worst_minutes,omitempty"`
	TopProcs     []DayProcAggregate   `json:"top_procs,omitempty"`
	ProcSnaps    int                  `json:"proc_snapshots"`
	Hourly       []DayHourBucket      `json:"hourly,omitempty"`
}

// SummarizeNodeDay aggregates telemetry, oversell/latency health, worst contention minutes,
// and busiest processes across one calendar day (YYYY-MM-DD, optional tzOffsetMin).
func (s *Store) SummarizeNodeDay(ctx context.Context, nodeID int64, day string, tzOffsetMin int, includeHourly, includeTopProcs bool) (NodeDayReport, error) {
	if s == nil || nodeID <= 0 {
		return NodeDayReport{}, fmt.Errorf("invalid node or store")
	}
	fromTS, toTS, ok := ParseDayWindow(day, tzOffsetMin)
	if !ok {
		return NodeDayReport{}, fmt.Errorf("invalid day format, expected YYYY-MM-DD")
	}
	rep := NodeDayReport{
		Day:         strings.TrimSpace(day),
		TZOffsetMin: tzOffsetMin,
		FromTS:      fromTS,
		ToTS:        toTS,
	}

	// 1. Telemetry summary (from chunked + hot minutely).
	telPts, err := s.QueryTelemetryMinutely(ctx, nodeID, fromTS, toTS, MinuteSeconds, true, true, true, true, true, true)
	if err != nil {
		return rep, err
	}
	hourMap := make(map[int]*DayHourBucket)
	getHour := func(ts int64) *DayHourBucket {
		h := int((ts - fromTS) / HourSeconds)
		if h < 0 {
			h = 0
		} else if h > 23 {
			h = 23
		}
		if b := hourMap[h]; b != nil {
			return b
		}
		b := &DayHourBucket{Hour: h, TS: fromTS + int64(h)*HourSeconds}
		hourMap[h] = b
		return b
	}
	if len(telPts) > 0 {
		tsum := &DayTelemetrySummary{Minutes: len(telPts)}
		var cpuSum, memSum, diskSum, rxSum, txSum, freqSum, procSum float64
		var freqN, procN int
		hourTelN := make(map[int]int)
		for _, p := range telPts {
			if p.CPUAvg != nil {
				cpuSum += *p.CPUAvg
				getHour(p.TS).CPUAvg += *p.CPUAvg
				hourTelN[getHour(p.TS).Hour]++
			}
			if p.CPUMax != nil && *p.CPUMax > tsum.CPUMax {
				tsum.CPUMax = *p.CPUMax
			}
			if p.CPUFreqAvgMHz != nil && *p.CPUFreqAvgMHz > 0 {
				freqSum += *p.CPUFreqAvgMHz
				freqN++
			}
			if p.CPUFreqMinMHz != nil && *p.CPUFreqMinMHz > 0 && (tsum.CPUFreqMinMHz == 0 || *p.CPUFreqMinMHz < tsum.CPUFreqMinMHz) {
				tsum.CPUFreqMinMHz = *p.CPUFreqMinMHz
			}
			if p.CPUFreqMaxMHz != nil && *p.CPUFreqMaxMHz > tsum.CPUFreqMaxMHz {
				tsum.CPUFreqMaxMHz = *p.CPUFreqMaxMHz
			}
			if p.MemAvg != nil {
				memSum += *p.MemAvg
				getHour(p.TS).MemAvg += *p.MemAvg
			}
			if p.MemMax != nil && *p.MemMax > tsum.MemMax {
				tsum.MemMax = *p.MemMax
			}
			if p.DiskAvg != nil {
				diskSum += *p.DiskAvg
			}
			if p.DiskMax != nil && *p.DiskMax > tsum.DiskMax {
				tsum.DiskMax = *p.DiskMax
			}
			if p.NetRxAvgBps != nil {
				rxSum += *p.NetRxAvgBps
			}
			if p.NetRxMaxBps != nil && *p.NetRxMaxBps > tsum.NetRxMaxBps {
				tsum.NetRxMaxBps = *p.NetRxMaxBps
			}
			if p.NetTxAvgBps != nil {
				txSum += *p.NetTxAvgBps
			}
			if p.NetTxMaxBps != nil && *p.NetTxMaxBps > tsum.NetTxMaxBps {
				tsum.NetTxMaxBps = *p.NetTxMaxBps
			}
			if p.ProcessAvg != nil {
				procSum += *p.ProcessAvg
				procN++
			}
			if p.ProcessMax != nil && *p.ProcessMax > tsum.ProcMax {
				tsum.ProcMax = *p.ProcessMax
			}
		}
		fn := float64(len(telPts))
		tsum.CPUAvg = round1(cpuSum / fn)
		tsum.MemAvg = round1(memSum / fn)
		tsum.DiskAvg = round1(diskSum / fn)
		tsum.NetRxAvgBps = math.Round(rxSum / fn)
		tsum.NetTxAvgBps = math.Round(txSum / fn)
		if freqN > 0 {
			tsum.CPUFreqAvgMHz = round1(freqSum / float64(freqN))
		}
		if procN > 0 {
			tsum.ProcAvg = round1(procSum / float64(procN))
		}
		for h, cnt := range hourTelN {
			if cnt > 0 {
				b := hourMap[h]
				b.CPUAvg = round1(b.CPUAvg / float64(cnt))
				b.MemAvg = round1(b.MemAvg / float64(cnt))
			}
		}
		rep.Telemetry = tsum
	}

	// 2. Health / oversell / latency summary + worst minutes.
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts,
		       cpu_steal_pct, cpu_iowait_pct, cpu_sched_jitter_us, cpu_sched_p99_us,
		       psi_cpu_some10, psi_mem_some10, psi_mem_full10, psi_io_some10, psi_io_full10,
		       mem_lat_ns, mem_swap_pct, mem_pgmajfault_ps,
		       disk_read_bps, disk_write_bps, disk_read_iops, disk_write_iops,
		       disk_await_ms, disk_util_pct, disk_read_lat_ms, disk_write_lat_ms, disk_fsync_ms,
		       oversell_score, oversell_level
		FROM node_health_samples
		WHERE node_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, nodeID, truncateMinute(fromTS), toTS)
	if err != nil {
		return rep, err
	}
	var samples []HealthSample
	for rows.Next() {
		var hs HealthSample
		if err := rows.Scan(
			&hs.TS,
			&hs.CPUStealPct, &hs.CPUIOWaitPct, &hs.CPUSchedJitter, &hs.CPUSchedP99,
			&hs.PSICPUSome10, &hs.PSIMemSome10, &hs.PSIMemFull10, &hs.PSIIOSome10, &hs.PSIIOFull10,
			&hs.MemLatNS, &hs.MemSwapPct, &hs.MemPgMajFaultPS,
			&hs.DiskReadBps, &hs.DiskWriteBps, &hs.DiskReadIOPS, &hs.DiskWriteIOPS,
			&hs.DiskAwaitMS, &hs.DiskUtilPct, &hs.DiskReadLatMS, &hs.DiskWriteLatMS, &hs.DiskFsyncMS,
			&hs.OversellScore, &hs.OversellLevel,
		); err != nil {
			rows.Close()
			return rep, err
		}
		samples = append(samples, hs)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return rep, err
	}
	rows.Close()

	if len(samples) > 0 {
		hsSum := &DayHealthSummary{Minutes: len(samples), WorstLevel: OversellPlenty}
		var scoreSum, stealSum, iowaitSum, schedSum, psiCPUSum, psiMemSum, psiIOSum float64
		var memSum, rBpsSum, wBpsSum, rIOPSSum, wIOPSSum, awaitSum, rLatSum, wLatSum, fsyncSum float64
		var schedN, memN, diskLatN int
		hourHealthN := make(map[int]int)
		hourMemN := make(map[int]int)
		hourDiskN := make(map[int]int)
		hourSchedN := make(map[int]int)

		rank := func(lvl string) int {
			switch lvl {
			case OversellOversold:
				return 3
			case OversellContention:
				return 2
			case OversellNormal:
				return 1
			default:
				return 0
			}
		}

		for _, sm := range samples {
			hb := getHour(sm.TS)
			hourHealthN[hb.Hour]++
			scoreSum += float64(sm.OversellScore)
			hb.OversellScoreAvg += float64(sm.OversellScore)
			if sm.OversellScore > hb.OversellScoreMax {
				hb.OversellScoreMax = sm.OversellScore
			}
			if sm.OversellScore > hsSum.OversellScoreMax {
				hsSum.OversellScoreMax = sm.OversellScore
			}
			if rank(sm.OversellLevel) > rank(hsSum.WorstLevel) {
				hsSum.WorstLevel = sm.OversellLevel
			}
			switch sm.OversellLevel {
			case OversellPlenty:
				hsSum.PlentyMin++
			case OversellContention:
				hsSum.ContentionMin++
			case OversellOversold:
				hsSum.OversoldMin++
			default:
				hsSum.NormalMin++
			}
			stealSum += sm.CPUStealPct
			hb.CPUStealAvg += sm.CPUStealPct
			if sm.CPUStealPct > hsSum.CPUStealMax {
				hsSum.CPUStealMax = sm.CPUStealPct
			}
			iowaitSum += sm.CPUIOWaitPct
			if sm.CPUSchedP99 > 0 {
				schedSum += sm.CPUSchedP99
				schedN++
				hb.CPUSchedP99Avg += sm.CPUSchedP99
				hourSchedN[hb.Hour]++
				if sm.CPUSchedP99 > hsSum.CPUSchedP99Max {
					hsSum.CPUSchedP99Max = sm.CPUSchedP99
				}
			}
			psiCPUSum += sm.PSICPUSome10
			psiMemSum += sm.PSIMemSome10
			psiIOSum += sm.PSIIOSome10
			if sm.MemLatNS > 0 {
				memSum += sm.MemLatNS
				memN++
				hb.MemLatNSAvg += sm.MemLatNS
				hourMemN[hb.Hour]++
				if sm.MemLatNS > hsSum.MemLatNSMax {
					hsSum.MemLatNSMax = sm.MemLatNS
				}
			}
			rBpsSum += float64(sm.DiskReadBps)
			wBpsSum += float64(sm.DiskWriteBps)
			rIOPSSum += sm.DiskReadIOPS
			wIOPSSum += sm.DiskWriteIOPS
			awaitSum += sm.DiskAwaitMS
			hb.DiskAwaitMSAvg += sm.DiskAwaitMS
			if sm.DiskAwaitMS > hsSum.DiskAwaitMSMax {
				hsSum.DiskAwaitMSMax = sm.DiskAwaitMS
			}
			if sm.DiskReadLatMS > 0 || sm.DiskWriteLatMS > 0 || sm.DiskFsyncMS > 0 {
				rLatSum += sm.DiskReadLatMS
				wLatSum += sm.DiskWriteLatMS
				fsyncSum += sm.DiskFsyncMS
				diskLatN++
				hb.DiskFsyncMSAvg += sm.DiskFsyncMS
				hourDiskN[hb.Hour]++
				if sm.DiskFsyncMS > hsSum.DiskFsyncMSMax {
					hsSum.DiskFsyncMSMax = sm.DiskFsyncMS
				}
			}
		}

		fn := float64(len(samples))
		hsSum.OversellScoreAvg = round1(scoreSum / fn)
		hsSum.WorstLabel, hsSum.WorstTone = OversellMeta(hsSum.WorstLevel)
		hsSum.CPUStealAvg = round2(stealSum / fn)
		hsSum.CPUIOWaitAvg = round2(iowaitSum / fn)
		hsSum.PSICPUSomeAvg = round2(psiCPUSum / fn)
		hsSum.PSIMemSomeAvg = round2(psiMemSum / fn)
		hsSum.PSIIOSomeAvg = round2(psiIOSum / fn)
		hsSum.DiskReadBpsAvg = math.Round(rBpsSum / fn)
		hsSum.DiskWriteBpsAvg = math.Round(wBpsSum / fn)
		hsSum.DiskReadIOPSAvg = round1(rIOPSSum / fn)
		hsSum.DiskWriteIOPSAvg = round1(wIOPSSum / fn)
		hsSum.DiskAwaitMSAvg = round2(awaitSum / fn)
		if schedN > 0 {
			hsSum.CPUSchedP99Avg = round1(schedSum / float64(schedN))
		}
		if memN > 0 {
			hsSum.MemLatNSAvg = round1(memSum / float64(memN))
		}
		if diskLatN > 0 {
			dn := float64(diskLatN)
			hsSum.DiskReadLatAvg = round2(rLatSum / dn)
			hsSum.DiskWriteLatAvg = round2(wLatSum / dn)
			hsSum.DiskFsyncMSAvg = round2(fsyncSum / dn)
		}
		for h, cnt := range hourHealthN {
			if cnt > 0 {
				b := hourMap[h]
				b.OversellScoreAvg = round1(b.OversellScoreAvg / float64(cnt))
				b.CPUStealAvg = round2(b.CPUStealAvg / float64(cnt))
				b.DiskAwaitMSAvg = round2(b.DiskAwaitMSAvg / float64(cnt))
			}
			if sc := hourSchedN[h]; sc > 0 {
				hourMap[h].CPUSchedP99Avg = round1(hourMap[h].CPUSchedP99Avg / float64(sc))
			}
			if mc := hourMemN[h]; mc > 0 {
				hourMap[h].MemLatNSAvg = round1(hourMap[h].MemLatNSAvg / float64(mc))
			}
			if dc := hourDiskN[h]; dc > 0 {
				hourMap[h].DiskFsyncMSAvg = round2(hourMap[h].DiskFsyncMSAvg / float64(dc))
			}
		}
		rep.Health = hsSum

		// Sort copy of samples to extract Top-10 worst contention minutes.
		ranked := make([]HealthSample, len(samples))
		copy(ranked, samples)
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].OversellScore != ranked[j].OversellScore {
				return ranked[i].OversellScore > ranked[j].OversellScore
			}
			if ranked[i].CPUStealPct != ranked[j].CPUStealPct {
				return ranked[i].CPUStealPct > ranked[j].CPUStealPct
			}
			return ranked[i].DiskFsyncMS > ranked[j].DiskFsyncMS
		})
		limit := 10
		if len(ranked) < limit {
			limit = len(ranked)
		}
		loc := time.FixedZone("day", tzOffsetMin*60)
		for i := 0; i < limit; i++ {
			sm := ranked[i]
			ev := EvaluateOversell(sm)
			rep.WorstMinutes = append(rep.WorstMinutes, DayWorstMinute{
				TS:            sm.TS,
				TimeISO:       time.Unix(sm.TS, 0).In(loc).Format(time.RFC3339),
				OversellScore: ev.Score,
				OversellLevel: ev.Level,
				OversellLabel: ev.Label,
				Reasons:       ev.Reasons,
				CPUStealPct:   sm.CPUStealPct,
				CPUSchedP99:   sm.CPUSchedP99,
				MemLatNS:      sm.MemLatNS,
				DiskAwaitMS:   sm.DiskAwaitMS,
				DiskFsyncMS:   sm.DiskFsyncMS,
			})
		}
	}

	// 3. Top processes aggregated over the entire day (hot + compressed chunks).
	if includeTopProcs {
		snaps, err := s.QueryProcHistory(ctx, ProcQueryOptions{
			NodeID:   nodeID,
			FromTS:   fromTS,
			ToTS:     toTS,
			SortBy:   "cpu",
			Limit:    50,
			MaxSnaps: 1440,
		})
		if err == nil && len(snaps) > 0 {
			rep.ProcSnaps = len(snaps)
			type pAcc struct {
				comm   string
				seen   int
				cpuSum float64
				cpuMax float64
				rssMax uint64
				ioMax  uint64
			}
			byComm := make(map[string]*pAcc)
			for _, sn := range snaps {
				for _, e := range sn.Entries {
					if e.Comm == "" {
						continue
					}
					a := byComm[e.Comm]
					if a == nil {
						a = &pAcc{comm: e.Comm}
						byComm[e.Comm] = a
					}
					a.seen++
					a.cpuSum += e.CPUPercent
					if e.CPUPercent > a.cpuMax {
						a.cpuMax = e.CPUPercent
					}
					if e.RSSBytes > a.rssMax {
						a.rssMax = e.RSSBytes
					}
					ioSum := e.IOReadBps + e.IOWriteBps
					if ioSum > a.ioMax {
						a.ioMax = ioSum
					}
				}
			}
			list := make([]DayProcAggregate, 0, len(byComm))
			for _, a := range byComm {
				list = append(list, DayProcAggregate{
					Comm:        a.comm,
					SeenCount:   a.seen,
					CPUAvg:      round1(a.cpuSum / float64(a.seen)),
					CPUMax:      round1(a.cpuMax),
					RSSMaxBytes: a.rssMax,
					IOMaxBps:    a.ioMax,
				})
			}
			sort.Slice(list, func(i, j int) bool {
				if list[i].CPUMax != list[j].CPUMax {
					return list[i].CPUMax > list[j].CPUMax
				}
				return list[i].RSSMaxBytes > list[j].RSSMaxBytes
			})
			if len(list) > 15 {
				list = list[:15]
			}
			rep.TopProcs = list
		}
	}

	if includeHourly && len(hourMap) > 0 {
		hours := make([]int, 0, len(hourMap))
		for h := range hourMap {
			hours = append(hours, h)
		}
		sort.Ints(hours)
		for _, h := range hours {
			rep.Hourly = append(rep.Hourly, *hourMap[h])
		}
	}
	return rep, nil
}
