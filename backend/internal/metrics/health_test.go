package metrics

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestEvaluateOversellAndHealthStore(t *testing.T) {
	plenty := EvaluateOversell(HealthSample{
		CPUStealPct:  0.1,
		CPUSchedP99:  800,
		MemLatNS:     65,
		DiskFsyncMS:  1.2,
		DiskAwaitMS:  0.5,
		PSICPUSome10: 0.2,
	})
	if plenty.Level != OversellPlenty || plenty.Label != "充裕" || plenty.Tone != "success" {
		t.Fatalf("expected plenty, got %+v", plenty)
	}

	oversold := EvaluateOversell(HealthSample{
		CPUStealPct:  18.5,
		PSICPUSome10: 16.0,
		CPUSchedP99:  18000,
		MemLatNS:     240,
		DiskAwaitMS:  32,
		DiskFsyncMS:  40,
	})
	if oversold.Level != OversellOversold || oversold.Label != "明显超售" || oversold.Tone != "danger" || len(oversold.Reasons) == 0 {
		t.Fatalf("expected oversold with reasons, got %+v", oversold)
	}

	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open metrics store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute).Unix()
	if err := st.RecordHealthSample(ctx, HealthSample{
		NodeID:         7,
		TS:             now,
		CPUStealPct:    2.5,
		CPUSchedP99:    2500,
		MemLatNS:       78.4,
		DiskReadBps:    1024 * 1024,
		DiskWriteBps:   512 * 1024,
		DiskReadIOPS:   120,
		DiskWriteIOPS:  64,
		DiskAwaitMS:    3.2,
		DiskReadLatMS:  0.4,
		DiskWriteLatMS: 0.6,
		DiskFsyncMS:    4.5,
	}); err != nil {
		t.Fatalf("record health sample: %v", err)
	}

	pts, err := st.QueryHealthHistory(ctx, 7, now-60, now+60, 60)
	if err != nil {
		t.Fatalf("query health history: %v", err)
	}
	if len(pts) != 1 {
		t.Fatalf("expected 1 point, got %d", len(pts))
	}
	if pts[0].CPUStealAvg != 2.5 || pts[0].MemLatNSAvg != 78.4 || pts[0].DiskFsyncMSAvg != 4.5 {
		t.Fatalf("unexpected health point: %+v", pts[0])
	}
	n, err := st.PruneHealthBefore(ctx, now+60)
	if err != nil || n != 1 {
		t.Fatalf("expected prune 1 row, got n=%d err=%v", n, err)
	}
}

func TestSummarizeNodeDayAndListDeleteDays(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open metrics store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	day := "2026-12-20"
	fromTS, toTS, ok := ParseDayWindow(day, 0)
	if !ok || toTS-fromTS != 86399 {
		t.Fatalf("unexpected day window: %d..%d ok=%v", fromTS, toTS, ok)
	}

	if err := st.RecordTelemetry(ctx, TelemetrySample{
		NodeID: 3, TS: fromTS + 3600, CPUPercent: 22.5, CPUFreqMHz: 2800,
		MemPercent: 45, DiskPercent: 30, ProcessCount: 95,
		NetRxBytesPerSec: 1024, NetTxBytesPerSec: 2048,
	}); err != nil {
		t.Fatalf("record telemetry: %v", err)
	}
	if err := st.RecordHealthSample(ctx, HealthSample{
		NodeID: 3, TS: fromTS + 3600, CPUStealPct: 12.0, CPUSchedP99: 9000,
		MemLatNS: 155, DiskReadBps: 4096, DiskWriteBps: 8192,
		DiskAwaitMS: 14, DiskFsyncMS: 22,
	}); err != nil {
		t.Fatalf("record health: %v", err)
	}
	if err := st.RecordProcSnapshot(ctx, 3, ProcSnapshot{
		TS: fromTS + 3600,
		Entries: []ProcEntry{
			{PID: 100, Comm: "nginx", CPUPercent: 18.5, RSSBytes: 128 * 1024 * 1024, IOReadBps: 1024},
			{PID: 200, Comm: "postgres", CPUPercent: 9.2, RSSBytes: 512 * 1024 * 1024},
		},
	}); err != nil {
		t.Fatalf("record proc: %v", err)
	}

	days, err := st.ListDays(ctx)
	if err != nil || len(days) != 1 || days[0].Day != day || days[0].HealthCount != 1 || days[0].ProcCount != 1 {
		t.Fatalf("unexpected days list: %+v err=%v", days, err)
	}

	rep, err := st.SummarizeNodeDay(ctx, 3, day, 0, true, true)
	if err != nil {
		t.Fatalf("summarize node day: %v", err)
	}
	if rep.Telemetry == nil || rep.Telemetry.CPUAvg != 22.5 {
		t.Fatalf("unexpected telemetry summary: %+v", rep.Telemetry)
	}
	if rep.Health == nil || rep.Health.CPUStealMax != 12.0 || rep.Health.OversellScoreMax <= 0 {
		t.Fatalf("unexpected health summary: %+v", rep.Health)
	}
	if len(rep.WorstMinutes) != 1 || len(rep.TopProcs) != 2 || rep.TopProcs[0].Comm != "nginx" || len(rep.Hourly) != 1 {
		t.Fatalf("unexpected day report detail: worst=%d procs=%+v hourly=%d", len(rep.WorstMinutes), rep.TopProcs, len(rep.Hourly))
	}

	del, err := st.DeleteDay(ctx, day)
	if err != nil || del.HealthCount != 1 || del.ProcCount != 1 {
		t.Fatalf("unexpected delete day result: %+v err=%v", del, err)
	}
}

func TestSecondLevelResolutionAndAnomalyEvents(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open metrics store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	base := time.Now().UTC().Unix() - 30
	if err := st.RecordTelemetryBatch(ctx, []TelemetrySample{
		{NodeID: 9, TS: base, CPUPercent: 20, CPUUserPct: 18, CPUSysPct: 2},
		{NodeID: 9, TS: base + 1, CPUPercent: 98, CPUUserPct: 82, CPUSysPct: 12, CPUStealPct: 4},
		{NodeID: 9, TS: base + 2, CPUPercent: 95, CPUUserPct: 80, CPUSysPct: 10, CPUStealPct: 5},
	}); err != nil {
		t.Fatalf("record raw batch: %v", err)
	}
	pts, step, err := st.QueryTelemetryResolution(ctx, 9, base-1, base+5, 1, true, false, false, false, false, false)
	if err != nil || step != 1 || len(pts) != 3 {
		t.Fatalf("expected 3 1s points, got len=%d step=%d err=%v", len(pts), step, err)
	}
	if pts[1].CPUUserAvg == nil || *pts[1].CPUUserAvg != 82 || pts[1].CPUStealAvg == nil || *pts[1].CPUStealAvg != 4 {
		t.Fatalf("unexpected 1s CPU breakdown: %+v", pts[1])
	}

	evID, err := st.RecordAnomalyEvent(ctx, AnomalyEvent{
		NodeID:     9,
		TS:         base + 1,
		Kind:       "cpu_high",
		Severity:   "critical",
		Reason:     "CPU 使用率触发高负载尖峰",
		PeakValue:  98,
		CPUPct:     98,
		CPUUserPct: 82,
		CPUSysPct:  12,
		Processes: []ProcEntry{
			{PID: 42, Comm: "python3", Cmdline: "python3 worker.py --token=***", State: "R", Threads: 4, CPUPercent: 91.5},
		},
		RawTicks: []AnomalyTick{
			{TS: base - 2, CPUPercent: 2, MemPercent: 40},
			{TS: base - 1, CPUPercent: 81, CPUUserPct: 75, MemPercent: 41},
			{TS: base, CPUPercent: 1, MemPercent: 40},
			{TS: base + 1, CPUPercent: 98, CPUUserPct: 82, CPUSysPct: 12, MemPercent: 42},
		},
	})
	if err != nil || evID <= 0 {
		t.Fatalf("record anomaly event: id=%d err=%v", evID, err)
	}
	evs, err := st.QueryAnomalyEvents(ctx, 9, base-10, base+10, "cpu_high", 10)
	if err != nil || len(evs) != 1 || len(evs[0].Processes) != 1 || evs[0].Processes[0].State != "R" {
		t.Fatalf("unexpected anomaly events: %+v err=%v", evs, err)
	}
	if len(evs[0].RawTicks) != 4 || evs[0].RawTicks[1].CPUPercent != 81 || evs[0].RawTicks[3].CPUUserPct != 82 {
		t.Fatalf("unexpected compressed raw_ticks roundtrip: %+v", evs[0].RawTicks)
	}
	// Older window falls back cleanly to minutely step.
	_, fbStep, err := st.QueryTelemetryResolution(ctx, 9, base-86400*2, base-86400, 1, true, false, false, false, false, false)
	if err != nil || fbStep != 60 {
		t.Fatalf("expected fallback step 60, got %d err=%v", fbStep, err)
	}
}

func TestHealthRawAdaptiveAndZeroFields(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open metrics store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	base := time.Now().UTC().Unix() - 20
	if err := st.RecordHealthRawBatch(ctx, []HealthSample{
		{NodeID: 5, TS: base, CPUStealPct: 0, PSICPUSome10: 1.2, DiskAwaitMS: 0.3, MemLatNS: 18},
		{NodeID: 5, TS: base + 1, CPUStealPct: 0.5, PSICPUSome10: 1.5, DiskAwaitMS: 0.4, MemLatNS: 18},
		{NodeID: 5, TS: base + 2, CPUStealPct: 0, PSICPUSome10: 1.1, DiskAwaitMS: 0.2, MemLatNS: 18},
	}); err != nil {
		t.Fatalf("record health raw batch: %v", err)
	}

	pts, step, err := st.QueryHealthHistoryAdaptive(ctx, 5, base-2, base+5, 1)
	if err != nil || step != 1 || len(pts) != 3 {
		t.Fatalf("expected 3 1s health points, got len=%d step=%d err=%v", len(pts), step, err)
	}
	if pts[0].CPUStealAvg != 0 || pts[1].CPUStealAvg != 0.5 || pts[2].CPUStealAvg != 0 {
		t.Fatalf("unexpected steal series: %+v", pts)
	}

	// Fallback to minutely storage when no raw health rows exist.
	minTS := time.Now().UTC().Truncate(time.Minute).Unix() - 86400
	if err := st.RecordHealthSample(ctx, HealthSample{NodeID: 5, TS: minTS, CPUStealPct: 0, DiskAwaitMS: 0.5}); err != nil {
		t.Fatalf("record health minute sample: %v", err)
	}
	fbPts, fbStep, err := st.QueryHealthHistoryAdaptive(ctx, 5, minTS-60, minTS+60, 1)
	if err != nil || fbStep != 60 || len(fbPts) != 1 {
		t.Fatalf("expected fallback 60s health point, got len=%d step=%d err=%v", len(fbPts), fbStep, err)
	}
}
