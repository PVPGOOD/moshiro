package metrics

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestTelemetryChunkRoundTripAndCompression(t *testing.T) {
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Unix()
	rows := make([]MinuteRow, 1440) // 1 full day at 1-minute resolution
	for i := range rows {
		rows[i] = MinuteRow{
			BucketTS:    base + int64(i*60),
			SampleCount: 20,
			CPUAvgX10:   int64(120 + (i % 15)),
			CPUMinX10:   110,
			CPUMaxX10:   int64(140 + (i % 20)),
			CPUFreqAvg:  int64(2400 + (i%5)*50),
			CPUFreqMin:  2200,
			CPUFreqMax:  2800,
			MemAvgX10:   452,
			MemMinX10:   450,
			MemMaxX10:   455,
			DiskAvgX10:  310,
			DiskMinX10:  310,
			DiskMaxX10:  310,
			ProcSum:     2400,
			ProcMax:     122,
			NetRxSum:    int64(20480 + (i%10)*256),
			NetRxMax:    30720,
			NetTxSum:    int64(10240 + (i%8)*128),
			NetTxMax:    20480,
		}
	}
	jsonBytes, _ := json.Marshal(rows)
	blob, codec, err := EncodeTelemetryChunk(rows)
	if err != nil {
		t.Fatalf("encode chunk: %v", err)
	}
	if codec != CodecZlib {
		t.Fatalf("expected zlib codec, got %d", codec)
	}
	t.Logf("1d telemetry minute chunk: json=%d bytes, compressed=%d bytes (%.2f%%)", len(jsonBytes), len(blob), float64(len(blob))*100/float64(len(jsonBytes)))
	if len(blob)*10 >= len(jsonBytes) {
		t.Fatalf("expected >10x compression over JSON, got json=%d blob=%d", len(jsonBytes), len(blob))
	}
	decoded, err := DecodeTelemetryChunk(blob)
	if err != nil {
		t.Fatalf("decode chunk: %v", err)
	}
	if len(decoded) != len(rows) {
		t.Fatalf("row count mismatch: %d vs %d", len(decoded), len(rows))
	}
	for i := range rows {
		if decoded[i] != rows[i] {
			t.Fatalf("mismatch at %d: got %+v want %+v", i, decoded[i], rows[i])
		}
	}
}

func TestProcChunkRoundTripAndSteadyDedup(t *testing.T) {
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Unix()
	snaps := make([]ProcSnapshot, 120) // 2 hours of minute Top-10
	for i := range snaps {
		cpuBump := 0.2
		if i == 60 {
			cpuBump = 25.0 // spike breaks steady state once
		}
		snaps[i] = ProcSnapshot{
			TS: base + int64(i*60),
			Entries: []ProcEntry{
				{PID: 100, PPID: 1, Comm: "moshiro-agent", CPUPercent: 1.5 + cpuBump, RSSBytes: 32 * 1024 * 1024, IOReadBps: 512, IOWriteBps: 1024},
				{PID: 200, PPID: 1, Comm: "systemd-journald", CPUPercent: 0.4, RSSBytes: 24 * 1024 * 1024},
				{PID: 300, PPID: 1, Comm: "sshd", CPUPercent: 0.1, RSSBytes: 8 * 1024 * 1024},
			},
		}
	}
	jsonBytes, _ := json.Marshal(snaps)
	blob, _, err := EncodeProcChunk(snaps)
	if err != nil {
		t.Fatalf("encode proc chunk: %v", err)
	}
	t.Logf("2h proc snapshot chunk: json=%d bytes, compressed=%d bytes (%.2f%%)", len(jsonBytes), len(blob), float64(len(blob))*100/float64(len(jsonBytes)))
	if len(blob)*15 >= len(jsonBytes) {
		t.Fatalf("expected >15x compression on steady proc snapshots, got json=%d blob=%d", len(jsonBytes), len(blob))
	}
	decoded, err := DecodeProcChunk(blob)
	if err != nil {
		t.Fatalf("decode proc chunk: %v", err)
	}
	if len(decoded) != len(snaps) || len(decoded[60].Entries) != 3 || decoded[60].Entries[0].Comm != "moshiro-agent" {
		t.Fatalf("unexpected decoded proc snapshots: len=%d entry=%+v", len(decoded), decoded[60].Entries)
	}
	if decoded[60].Entries[0].CPUPercent < 26.0 {
		t.Fatalf("expected cpu spike preserved at index 60, got %+v", decoded[60].Entries[0])
	}
}

func TestSealAndQueryTelemetryMinutelyAndDeleteRange(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	oldBase := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Hour).Unix()
	hotBase := time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Minute).Unix()

	// Write batched 1s samples across old and hot windows with CPU frequency.
	batch := []TelemetrySample{
		{NodeID: 1, TS: oldBase + 10, CPUPercent: 10, CPUFreqMHz: 2200, MemPercent: 40, DiskPercent: 50, ProcessCount: 80, NetRxBytesPerSec: 1000, NetTxBytesPerSec: 500},
		{NodeID: 1, TS: oldBase + 20, CPUPercent: 30, CPUFreqMHz: 2600, MemPercent: 42, DiskPercent: 50, ProcessCount: 84, NetRxBytesPerSec: 2000, NetTxBytesPerSec: 700},
		{NodeID: 1, TS: oldBase + 70, CPUPercent: 20, CPUFreqMHz: 2400, MemPercent: 41, DiskPercent: 50, ProcessCount: 82, NetRxBytesPerSec: 1500, NetTxBytesPerSec: 600},
		{NodeID: 1, TS: hotBase + 5, CPUPercent: 55, CPUFreqMHz: 3200, MemPercent: 60, DiskPercent: 51, ProcessCount: 90, NetRxBytesPerSec: 5000, NetTxBytesPerSec: 3000},
	}
	if err := st.RecordTelemetryBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}

	cw, rs, err := st.SealMinutelyTelemetry(ctx, time.Now().UTC().Add(-48*time.Hour).Unix())
	if err != nil {
		t.Fatal(err)
	}
	if cw != 1 || rs != 2 {
		t.Fatalf("expected 1 chunk / 2 sealed rows, got chunks=%d rows=%d", cw, rs)
	}

	pts, err := st.QueryTelemetryMinutely(ctx, 1, oldBase, hotBase+60, 60, true, true, true, true, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 3 {
		t.Fatalf("expected 3 minute points (2 sealed + 1 hot), got %d: %+v", len(pts), pts)
	}
	if pts[0].CPUFreqAvgMHz == nil || *pts[0].CPUFreqAvgMHz != 2400 {
		t.Fatalf("expected freq avg 2400MHz on sealed bucket, got %+v", pts[0])
	}
	if pts[2].CPUFreqAvgMHz == nil || *pts[2].CPUFreqAvgMHz != 3200 {
		t.Fatalf("expected freq avg 3200MHz on hot bucket, got %+v", pts[2])
	}

	// Delete the first sealed minute and confirm chunk rewrite preserves the second.
	if _, err := st.DeleteTelemetryRange(ctx, 1, oldBase, oldBase+59, false); err != nil {
		t.Fatal(err)
	}
	after, err := st.QueryTelemetryMinutely(ctx, 1, oldBase, hotBase+60, 60, true, true, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 {
		t.Fatalf("expected 2 points after deleting 1 sealed minute, got %d", len(after))
	}
}

func TestTrafficFootprintAndStoragePolicy(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now().UTC().Unix()

	_ = st.RecordTrafficDelta(ctx, TrafficDelta{NodeID: 0, TS: now, CtrlRawRx: 1000, CtrlRawTx: 500, HTTPRx: 200, HTTPTx: 4000})
	_ = st.RecordTrafficDelta(ctx, TrafficDelta{NodeID: 2, TS: now, CtrlRawRx: 500, CtrlRawTx: 1000, ProbeRx: 10240, ProbeTx: 20480, HostRxDelta: 100000, HostTxDelta: 100000})

	sum, err := st.QueryTrafficFootprintSummary(ctx, nil, now-300, now+60)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Nodes) != 2 || sum.Total.TotalBytes != (1000+500+200+4000)+(500+1000+10240+20480) {
		t.Fatalf("unexpected footprint summary: %+v", sum)
	}

	if _, err := st.SetTrafficQuota(ctx, TrafficQuota{NodeID: 2, MaxDailyMB: 500, WarnPercent: 75, Action: "pause_bulk"}); err != nil {
		t.Fatal(err)
	}
	quotas, err := st.ListTrafficQuotas(ctx)
	if err != nil || len(quotas) != 1 || quotas[0].Action != "pause_bulk" {
		t.Fatalf("unexpected quotas: %+v err=%v", quotas, err)
	}

	pol, err := st.SetStoragePolicy(ctx, StoragePolicy{RawRetentionMin: 60, MinutelyHotHours: 24, MetricsRetentionDays: 90, ProcRetentionDays: 30, ProbeDetailDays: 14, RTTSamplesDays: 3, TrafficRetentionDays: 14, Codec: "zlib", JournalSizeLimitMB: 4, DiskWarnPercent: 80})
	if err != nil {
		t.Fatal(err)
	}
	if pol.RawRetentionMin != 60 || pol.ProcRetentionDays != 30 {
		t.Fatalf("unexpected policy: %+v", pol)
	}
	rep := st.InspectStorage(ctx)
	if rep.AutoVacuum != 2 {
		t.Fatalf("expected new metrics.db to have auto_vacuum=INCREMENTAL(2), got %d", rep.AutoVacuum)
	}
}

func TestArchiveFailureKeepsSourceAndContinues(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	ts := truncateDay(now.Unix()) - 4*DaySeconds
	_, err = st.db.Exec(`INSERT INTO node_telemetry_minutely(node_id,bucket_ts) VALUES(1,?1),(1,?1+86400),(2,?1)`, ts)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.db.Exec(`CREATE TRIGGER fail_archive BEFORE DELETE ON node_telemetry_minutely WHEN OLD.node_id=1 AND OLD.bucket_ts=(SELECT min(bucket_ts) FROM node_telemetry_minutely WHERE node_id=1) BEGIN SELECT RAISE(FAIL,'test'); END`)
	if err != nil {
		t.Fatal(err)
	}
	st.Prune(ctx, now)
	var hot, cold int
	if err = st.db.QueryRow(`SELECT (SELECT count(*) FROM node_telemetry_minutely),(SELECT count(*) FROM telemetry_minutely_chunks)`).Scan(&hot, &cold); err != nil || hot != 1 || cold != 2 {
		t.Fatalf("hot=%d cold=%d err=%v", hot, cold, err)
	}
	if _, err = st.db.Exec("DROP TRIGGER fail_archive"); err != nil {
		t.Fatal(err)
	}
	if chunks, rows, err := st.SealMinutelyTelemetry(ctx, now.Unix()); err != nil || chunks != 1 || rows != 1 {
		t.Fatalf("retry chunks=%d rows=%d err=%v", chunks, rows, err)
	}
}
