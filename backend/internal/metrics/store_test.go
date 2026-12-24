package metrics

import (
	"context"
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
			Protocol:       "h3",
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
