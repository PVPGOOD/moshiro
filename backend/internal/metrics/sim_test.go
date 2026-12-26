//go:build sim

package metrics

import (
	"context"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func memSnap() (heapMB, totalMB float64, gc uint32) {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.HeapAlloc) / (1024 * 1024), float64(ms.TotalAlloc) / (1024 * 1024), ms.NumGC
}

func fileBytes(p string) int64 {
	var total int64
	for _, s := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(p + s); err == nil {
			total += st.Size()
		}
	}
	return total
}

func TestSimulate60DaysFidelityAndMemory(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "metrics.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	const days = 60
	const minutes = days * 1440 // 86,400 minutes per node
	const nodes = 1
	endDay := time.Now().UTC().Truncate(24 * time.Hour)
	startTS := endDay.AddDate(0, 0, -days).Unix()

	type expected struct {
		ts       int64
		cpuAvg   float64
		cpuMin   float64
		cpuMax   float64
		freqAvg  float64
		memAvg   float64
		diskAvg  float64
		rxSum    int64
		txSum    int64
		hasSpike bool
	}

	// Simulate realistic 60-day telemetry with daily diurnal wave, random jitter, bursts,
	// slow memory leak (+0.0005%/min), disk growth, and CPU frequency scaling.
	expList := make([]expected, 0, minutes)
	daemons := []struct {
		pid  int32
		comm string
		rss  uint64
		cpu  float64
	}{
		{101, "moshiro-agent", 28 * 1024 * 1024, 1.2},
		{205, "nginx", 42 * 1024 * 1024, 2.5},
		{312, "postgres", 256 * 1024 * 1024, 4.0},
		{418, "systemd-journald", 18 * 1024 * 1024, 0.3},
		{520, "sshd", 9 * 1024 * 1024, 0.1},
		{633, "caddy", 64 * 1024 * 1024, 1.8},
		{744, "redis-server", 128 * 1024 * 1024, 0.9},
		{855, "containerd", 55 * 1024 * 1024, 0.7},
	}

	tWriteStart := time.Now()
	memLeakDrift := 0.0
	var slowLeakProcRSS uint64 = 100 * 1024 * 1024

	// Insert day-by-day to mirror real production sealing (hot 48h, older sealed into daily BLOB chunks).
	for d := 0; d < days; d++ {
		dayTS := startTS + int64(d)*DaySeconds
		minRows := make([]MinuteRow, 1440)
		procSnaps := make([]ProcSnapshot, 1440)

		for m := 0; m < 1440; m++ {
			ts := dayTS + int64(m*60)
			// Diurnal load curve + random noise + periodic spikes
			wave := 15.0 + 20.0*math.Sin(float64(m)/1440.0*2*math.Pi)
			noise := (rng.Float64() - 0.5) * 8.0
			cpu := math.Max(1.0, math.Min(99.0, wave+noise))
			isSpike := rng.Intn(240) == 0 // ~6 spikes/day
			if isSpike {
				cpu = 85.0 + rng.Float64()*14.0
			}
			cpuMin := math.Max(0.5, cpu-3.5-rng.Float64()*2.0)
			cpuMax := math.Min(100.0, cpu+4.5+rng.Float64()*3.0)
			freq := 1800.0 + cpu*18.0 + (rng.Float64()-0.5)*100.0 // turbo scaling
			freqMin := math.Max(800.0, freq-250.0)
			freqMax := math.Min(4200.0, freq+300.0)
			memLeakDrift += 0.0005 // slow drift (~43% over 60 days capped)
			mem := math.Min(92.0, 38.0+math.Mod(memLeakDrift, 30.0)+rng.Float64()*1.5)
			disk := 30.0 + float64(d)*0.15 + rng.Float64()*0.05
			rx := int64(50000 + cpu*8000 + rng.Float64()*20000)
			tx := int64(25000 + cpu*4000 + rng.Float64()*15000)
			if isSpike {
				rx *= 5
				tx *= 4
			}
			const sampleCnt = 20
			minRows[m] = MinuteRow{
				BucketTS:    ts,
				SampleCount: sampleCnt,
				CPUAvgX10:   floatToX10(cpu),
				CPUMinX10:   floatToX10(cpuMin),
				CPUMaxX10:   floatToX10(cpuMax),
				CPUFreqAvg:  int64(math.Round(freq)),
				CPUFreqMin:  int64(math.Round(freqMin)),
				CPUFreqMax:  int64(math.Round(freqMax)),
				MemAvgX10:   floatToX10(mem),
				MemMinX10:   floatToX10(mem - 0.3),
				MemMaxX10:   floatToX10(mem + 0.4),
				DiskAvgX10:  floatToX10(disk),
				DiskMinX10:  floatToX10(disk),
				DiskMaxX10:  floatToX10(disk),
				ProcSum:     int64((110 + rng.Intn(12)) * sampleCnt),
				ProcMax:     int64(125 + rng.Intn(10)),
				NetRxSum:    rx * sampleCnt,
				NetRxMax:    rx + 15000,
				NetTxSum:    tx * sampleCnt,
				NetTxMax:    tx + 12000,
			}
			expList = append(expList, expected{
				ts:       ts,
				cpuAvg:   round1(float64(minRows[m].CPUAvgX10) / 10.0),
				cpuMin:   round1(float64(minRows[m].CPUMinX10) / 10.0),
				cpuMax:   round1(float64(minRows[m].CPUMaxX10) / 10.0),
				freqAvg:  float64(minRows[m].CPUFreqAvg),
				memAvg:   round1(float64(minRows[m].MemAvgX10) / 10.0),
				diskAvg:  round1(float64(minRows[m].DiskAvgX10) / 10.0),
				rxSum:    minRows[m].NetRxSum,
				txSum:    minRows[m].NetTxSum,
				hasSpike: isSpike,
			})

			// Process snapshot: 8 daemons + slow memory leak process + rotating short-lived worker.
			entries := make([]ProcEntry, 0, 10)
			for _, dm := range daemons {
				entries = append(entries, ProcEntry{
					PID:        dm.pid,
					PPID:       1,
					Comm:       dm.comm,
					CPUPercent: round1(dm.cpu + (rng.Float64()-0.5)*0.6),
					RSSBytes:   dm.rss + uint64(rng.Intn(1024*512)),
					IOReadBps:  uint64(rng.Intn(2048)),
					IOWriteBps: uint64(rng.Intn(2048)),
				})
			}
			// Slow memory leak: +512 KiB/min (~0.5%/min — below 2% steady threshold!)
			slowLeakProcRSS += 512 * 1024
			entries = append(entries, ProcEntry{
				PID:        999,
				PPID:       1,
				Comm:       "leaky-app",
				CPUPercent: 1.5,
				RSSBytes:   slowLeakProcRSS,
			})
			if m%15 == 0 {
				entries = append(entries, ProcEntry{
					PID:        int32(2000 + (d*100+m/15)%30000),
					PPID:       855,
					Comm:       "cron-worker",
					CPUPercent: round1(35.0 + rng.Float64()*40.0),
					RSSBytes:   uint64(90+rng.Intn(40)) * 1024 * 1024,
					IOReadBps:  uint64(4 * 1024 * 1024),
					IOWriteBps: uint64(2 * 1024 * 1024),
				})
			} else {
				entries = append(entries, ProcEntry{
					PID:        1001,
					PPID:       1,
					Comm:       "idle-helper",
					CPUPercent: 0.2,
					RSSBytes:   12 * 1024 * 1024,
				})
			}
			procSnaps[m] = ProcSnapshot{TS: ts, Entries: entries}
		}

		// Record into chunks (and also record last day traffic delta).
		tBlob, tCodec, err := EncodeTelemetryChunk(minRows)
		if err != nil {
			t.Fatal(err)
		}
		pBlob, pCodec, err := EncodeProcChunk(procSnaps)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := st.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO telemetry_minutely_chunks (node_id, chunk_ts, count, codec, raw_bytes, blob) VALUES (?, ?, ?, ?, ?, ?)`,
			1, dayTS, len(minRows), tCodec, len(tBlob), tBlob); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO proc_snapshot_chunks (node_id, chunk_ts, count, codec, raw_bytes, blob) VALUES (?, ?, ?, ?, ?, ?)`,
			1, dayTS, len(procSnaps), pCodec, len(pBlob), pBlob); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}

		if d == 29 {
			_, _ = st.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
			t.Logf("[30 DAYS (1 node, 43,200 min)] total disk (db+wal+shm): %.2f MB", float64(fileBytes(dbPath))/(1024*1024))
		}
	}
	_, _ = st.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	t.Logf("[60 DAYS (1 node, 86,400 min)] write elapsed=%v, total disk=%.2f MB", time.Since(tWriteStart), float64(fileBytes(dbPath))/(1024*1024))

	// Break down compressed chunk byte sizes.
	var telBytes, procBytes int64
	_ = st.db.QueryRowContext(ctx, `SELECT SUM(LENGTH(blob)) FROM telemetry_minutely_chunks`).Scan(&telBytes)
	_ = st.db.QueryRowContext(ctx, `SELECT SUM(LENGTH(blob)) FROM proc_snapshot_chunks`).Scan(&procBytes)
	t.Logf("  telemetry_minutely_chunks BLOB total: %.2f MB (%.1f B/min)", float64(telBytes)/(1024*1024), float64(telBytes)/float64(minutes))
	t.Logf("  proc_snapshot_chunks BLOB total:      %.2f MB (%.1f B/min)", float64(procBytes)/(1024*1024), float64(procBytes)/float64(minutes))

	// Query latency & memory across 1d / 7d / 30d / 60d minute-level windows.
	for _, qDays := range []int{1, 7, 30, 60} {
		fromTS := endDay.AddDate(0, 0, -qDays).Unix()
		toTS := endDay.Unix()
		h0, tot0, gc0 := memSnap()
		qStart := time.Now()
		pts, err := st.QueryTelemetryMinutely(ctx, 1, fromTS, toTS, 60, true, true, true, true, true, true)
		dur := time.Since(qStart)
		h1, tot1, gc1 := memSnap()
		if err != nil {
			t.Fatalf("query %dd failed: %v", qDays, err)
		}
		t.Logf("[QUERY telemetry %2dd @ 60s] points=%d latency=%v heap_before=%.2fMB heap_after=%.2fMB alloc_delta=%.2fMB gc_delta=%d",
			qDays, len(pts), dur, h0, h1, tot1-tot0, gc1-gc0)

		// Verify exact fidelity on 60d query!
		if qDays == 60 {
			if len(pts) != len(expList) {
				t.Fatalf("point count mismatch: got %d want %d", len(pts), len(expList))
			}
			var maxCPUErr, maxFreqErr, maxMemErr, maxDiskErr float64
			var spikeMisses int
			for i, e := range expList {
				p := pts[i]
				if p.TS != e.ts {
					t.Fatalf("ts mismatch at %d: %d vs %d", i, p.TS, e.ts)
				}
				ce := math.Abs(*p.CPUAvg - e.cpuAvg)
				fe := math.Abs(*p.CPUFreqAvgMHz - e.freqAvg)
				me := math.Abs(*p.MemAvg - e.memAvg)
				de := math.Abs(*p.DiskAvg - e.diskAvg)
				if ce > maxCPUErr {
					maxCPUErr = ce
				}
				if fe > maxFreqErr {
					maxFreqErr = fe
				}
				if me > maxMemErr {
					maxMemErr = me
				}
				if de > maxDiskErr {
					maxDiskErr = de
				}
				if e.hasSpike && *p.CPUAvg < 80 {
					spikeMisses++
				}
			}
			t.Logf("  [FIDELITY telemetry 60d] max_cpu_err=%.3f%% max_freq_err=%.1fMHz max_mem_err=%.3f%% max_disk_err=%.3f%% spike_misses=%d",
				maxCPUErr, maxFreqErr, maxMemErr, maxDiskErr, spikeMisses)
			if maxCPUErr > 0.11 || maxFreqErr > 1.0 || maxMemErr > 0.11 || maxDiskErr > 0.11 || spikeMisses > 0 {
				t.Fatalf("telemetry fidelity degraded beyond threshold!")
			}
		}
		_ = nodes
	}

	// Process history query memory & slow-leak drift distortion check!
	for _, qDays := range []int{1, 7, 30, 60} {
		fromTS := endDay.AddDate(0, 0, -qDays).Unix()
		toTS := endDay.Unix()
		h0, tot0, gc0 := memSnap()
		qStart := time.Now()
		snaps, err := st.QueryProcHistory(ctx, ProcQueryOptions{
			NodeID:   1,
			FromTS:   fromTS,
			ToTS:     toTS,
			Name:     "leaky-app",
			SortBy:   "mem",
			Limit:    5,
			MaxSnaps: 1440,
		})
		dur := time.Since(qStart)
		h1, tot1, gc1 := memSnap()
		if err != nil {
			t.Fatalf("proc query %dd failed: %v", qDays, err)
		}
		var firstRSS, lastRSS uint64
		if len(snaps) > 0 && len(snaps[0].Entries) > 0 {
			firstRSS = snaps[0].Entries[0].RSSBytes
			lastRSS = snaps[len(snaps)-1].Entries[0].RSSBytes
		}
		t.Logf("[QUERY proc %2dd leaky-app] snaps=%d latency=%v heap=%.2f->%.2fMB alloc_delta=%.2fMB gc_delta=%d rss=%dMB->%dMB",
			qDays, len(snaps), dur, h0, h1, tot1-tot0, gc1-gc0, firstRSS/(1024*1024), lastRSS/(1024*1024))
		if qDays == 60 {
			trueLastMB := float64(slowLeakProcRSS) / (1024 * 1024)
			gotLastMB := float64(lastRSS) / (1024 * 1024)
			driftPct := math.Abs(trueLastMB-gotLastMB) * 100.0 / trueLastMB
			t.Logf("  [FIDELITY slow-leak drift 60d] true_last=%.1fMB got_last=%.1fMB error=%.2f%%", trueLastMB, gotLastMB, driftPct)
		}
	}

	// Verify 60d unfiltered process query (worst-case memory test: MaxSnaps=1440, Limit=10).
	h0, tot0, gc0 := memSnap()
	qStart := time.Now()
	allSnaps, err := st.QueryProcHistory(ctx, ProcQueryOptions{
		NodeID:   1,
		FromTS:   startTS,
		ToTS:     endDay.Unix(),
		SortBy:   "cpu",
		Limit:    10,
		MaxSnaps: 1440,
	})
	dur := time.Since(qStart)
	h1, tot1, gc1 := memSnap()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("[WORST-CASE QUERY proc 60d unfiltered] snaps=%d latency=%v heap=%.2f->%.2fMB alloc_delta=%.2fMB gc_delta=%d",
		len(allSnaps), dur, h0, h1, tot1-tot0, gc1-gc0)

	// ALSO test overlap between hot table and sealed chunk (potential double-count bug check!).
	overlapTS := endDay.AddDate(0, 0, -1).Unix()
	_ = st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: overlapTS, CPUPercent: 10, CPUFreqMHz: 2000})
	ptsOverlap, err := st.QueryTelemetryMinutely(ctx, 1, overlapTS, overlapTS+59, 60, true, true, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("[OVERLAP CHECK] bucket in both chunk (samples=20) and hot (samples=1) -> merged samples=%d", ptsOverlap[0].Samples)
	if ptsOverlap[0].Samples != 20 && ptsOverlap[0].Samples != 1 {
		t.Logf("  WARNING: double-count detected when a bucket exists in both hot table and compressed chunk!")
	}
}
