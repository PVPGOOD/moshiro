package metrics

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestTelemetryHourlyRollupAndRetention(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	hour := truncateHour(now.Unix())

	if err := st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: hour + 10, CPUPercent: 10, MemPercent: 40, DiskPercent: 50, ProcessCount: 100}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: hour + 1200, CPUPercent: 30, MemPercent: 60, DiskPercent: 50, ProcessCount: 140}); err != nil {
		t.Fatal(err)
	}
	// Old sample beyond 90 days should be pruned.
	oldTS := now.Unix() - (RetentionDays+2)*86400
	if err := st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: oldTS, CPUPercent: 99, MemPercent: 99, DiskPercent: 99, ProcessCount: 999}); err != nil {
		t.Fatal(err)
	}
	st.Prune(ctx, now)

	pts, err := st.QueryTelemetry(ctx, 1, hour-3600, hour+3600, true, false, true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0].Samples != 2 {
		t.Fatalf("expected 1 rolled-up point with 2 samples, got %+v", pts)
	}
	if pts[0].CPUAvg == nil || *pts[0].CPUAvg != 20 || pts[0].MemAvg != nil || pts[0].ProcessAvg != nil {
		t.Fatalf("unexpected field filtering/rollup: %+v", pts[0])
	}
}

func TestProbeHistoryBucketing(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	hour := truncateHour(time.Now().UTC().Unix())
	for i, p := range []struct {
		id  string
		p50 float64
		p99 float64
	}{
		{"a1", 10, 20},
		{"a2", 14, 48},
	} {
		if err := st.RecordProbe(ctx, ProbeSample{
			AttemptID:      p.id,
			TaskID:         7,
			Protocol:       "quic",
			Direction:      "a_to_b",
			Success:        true,
			RTTP50MS:       p.p50,
			RTTP99MS:       p.p99,
			ThroughputMbps: 500,
			TS:             hour + int64(i*600),
		}); err != nil {
			t.Fatal(err)
		}
	}

	series, scatter, err := st.QueryProbeSeries(ctx, 7, hour-3600, hour+3600, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(series) != 1 || series[0].Runs != 2 || series[0].RTTP99MS != 48 || series[0].IPFamily != "ipv4" || len(scatter) != 2 {
		t.Fatalf("unexpected probe series/scatter: series=%+v scatter=%+v", series, scatter)
	}
}

func TestListAndDeleteDayAllTables(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open metrics db: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC).Unix()
	day2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC).Unix()

	_ = st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: day1, CPUPercent: 10})
	_ = st.RecordTelemetry(ctx, TelemetrySample{NodeID: 1, TS: day2, CPUPercent: 20})
	_ = st.RecordProbe(ctx, ProbeSample{AttemptID: "a1", TaskID: 1, Protocol: "tcp", Direction: "forward", TS: day1, Success: true})
	_ = st.RecordDiag(ctx, DiagSample{TaskID: 1, Kind: "ping", TS: day1, Success: true})

	days, err := st.ListDays(ctx)
	if err != nil || len(days) != 2 {
		t.Fatalf("expected 2 days, got %+v err=%v", days, err)
	}
	if days[0].Day != "2026-12-21" || days[0].TelemetryCount != 1 {
		t.Fatalf("unexpected day2: %+v", days[0])
	}
	if days[1].Day != "2026-12-20" || days[1].Total != 3 {
		t.Fatalf("unexpected day1: %+v", days[1])
	}

	del, err := st.DeleteDay(ctx, "2026-12-20")
	if err != nil || del.TelemetryCount != 1 || del.ProbeCount != 1 || del.DiagCount != 1 || del.Total != 3 {
		t.Fatalf("unexpected delete result: %+v err=%v", del, err)
	}
	after, err := st.ListDays(ctx)
	if err != nil || len(after) != 1 || after[0].Day != "2026-12-21" {
		t.Fatalf("unexpected days after delete: %+v err=%v", after, err)
	}
	if _, err := st.DeleteDay(ctx, "invalid"); err == nil {
		t.Fatal("expected error for invalid day")
	}
}

func TestTelemetryAdaptiveMultiResolution(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	now := time.Now().UTC().Unix()

	// Seed 3-second raw samples in the past 60s.
	for i := 0; i < 20; i++ {
		ts := now - 60 + int64(i*3)
		if err := st.RecordTelemetry(ctx, TelemetrySample{
			NodeID:           1,
			TS:               ts,
			CPUPercent:       float64(10 + i),
			MemPercent:       50,
			DiskPercent:      40,
			NetRxBytesPerSec: 1000,
			NetTxBytesPerSec: 2000,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Seed minutely samples 6 hours ago.
	for i := 0; i < 10; i++ {
		ts := now - 6*HourSeconds + int64(i*300)
		if err := st.RecordTelemetry(ctx, TelemetrySample{
			NodeID:     1,
			TS:         ts,
			CPUPercent: 25,
		}); err != nil {
			t.Fatal(err)
		}
	}

	rawPts, rawStep, err := st.QueryTelemetryAdaptive(ctx, 1, now-60, now, true, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if rawStep != 1 || len(rawPts) < 18 {
		t.Fatalf("expected 1s raw resolution (>=18 pts), got step=%d len=%d", rawStep, len(rawPts))
	}

	minPts, minStep, err := st.QueryTelemetryAdaptive(ctx, 1, now-12*HourSeconds, now, true, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if minStep != 120 || len(minPts) < 5 {
		t.Fatalf("expected 120s minutely rollup (>=5 pts), got step=%d len=%d", minStep, len(minPts))
	}
}
