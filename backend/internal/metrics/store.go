package metrics

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	RetentionDays        = 90
	HourSeconds          = 3600
	MinuteSeconds        = 60
	RawRetentionSec      = 2 * HourSeconds
	MinutelyRetentionSec = 50 * HourSeconds
	MaxWindowSec         = RetentionDays * 86400
)

const schema = `
CREATE TABLE IF NOT EXISTS node_telemetry_raw (
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	cpu REAL NOT NULL DEFAULT 0,
	mem REAL NOT NULL DEFAULT 0,
	disk REAL NOT NULL DEFAULT 0,
	proc INTEGER NOT NULL DEFAULT 0,
	net_rx REAL NOT NULL DEFAULT 0,
	net_tx REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, ts)
);
CREATE INDEX IF NOT EXISTS idx_telemetry_raw_ts ON node_telemetry_raw(ts);

CREATE TABLE IF NOT EXISTS node_telemetry_minutely (
	node_id INTEGER NOT NULL,
	bucket_ts INTEGER NOT NULL,
	sample_count INTEGER NOT NULL DEFAULT 0,
	cpu_sum REAL NOT NULL DEFAULT 0,
	cpu_min REAL NOT NULL DEFAULT 0,
	cpu_max REAL NOT NULL DEFAULT 0,
	mem_sum REAL NOT NULL DEFAULT 0,
	mem_min REAL NOT NULL DEFAULT 0,
	mem_max REAL NOT NULL DEFAULT 0,
	disk_sum REAL NOT NULL DEFAULT 0,
	disk_min REAL NOT NULL DEFAULT 0,
	disk_max REAL NOT NULL DEFAULT 0,
	proc_sum INTEGER NOT NULL DEFAULT 0,
	proc_max INTEGER NOT NULL DEFAULT 0,
	net_rx_sum REAL NOT NULL DEFAULT 0,
	net_rx_max REAL NOT NULL DEFAULT 0,
	net_tx_sum REAL NOT NULL DEFAULT 0,
	net_tx_max REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, bucket_ts)
);
CREATE INDEX IF NOT EXISTS idx_telemetry_minutely_ts ON node_telemetry_minutely(bucket_ts);

CREATE TABLE IF NOT EXISTS node_telemetry_hourly (
	node_id INTEGER NOT NULL,
	bucket_ts INTEGER NOT NULL,
	sample_count INTEGER NOT NULL DEFAULT 0,
	cpu_sum REAL NOT NULL DEFAULT 0,
	cpu_min REAL NOT NULL DEFAULT 0,
	cpu_max REAL NOT NULL DEFAULT 0,
	mem_sum REAL NOT NULL DEFAULT 0,
	mem_min REAL NOT NULL DEFAULT 0,
	mem_max REAL NOT NULL DEFAULT 0,
	disk_sum REAL NOT NULL DEFAULT 0,
	disk_min REAL NOT NULL DEFAULT 0,
	disk_max REAL NOT NULL DEFAULT 0,
	proc_sum INTEGER NOT NULL DEFAULT 0,
	proc_max INTEGER NOT NULL DEFAULT 0,
	net_rx_sum REAL NOT NULL DEFAULT 0,
	net_rx_max REAL NOT NULL DEFAULT 0,
	net_tx_sum REAL NOT NULL DEFAULT 0,
	net_tx_max REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, bucket_ts)
);
CREATE INDEX IF NOT EXISTS idx_telemetry_hourly_ts ON node_telemetry_hourly(bucket_ts);

CREATE TABLE IF NOT EXISTS probe_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	attempt_id TEXT NOT NULL,
	task_id INTEGER NOT NULL DEFAULT 0,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	success INTEGER NOT NULL DEFAULT 0,
	http_status INTEGER NOT NULL DEFAULT 0,
	error_kind TEXT NOT NULL DEFAULT 'ok',
	connect_ms REAL NOT NULL DEFAULT 0,
	tls_ms REAL NOT NULL DEFAULT 0,
	ttfb_ms REAL NOT NULL DEFAULT 0,
	rtt_p50_ms REAL NOT NULL DEFAULT 0,
	rtt_p95_ms REAL NOT NULL DEFAULT 0,
	rtt_p99_ms REAL NOT NULL DEFAULT 0,
	rtt_max_ms REAL NOT NULL DEFAULT 0,
	rtt_jitter_ms REAL NOT NULL DEFAULT 0,
	tail_ratio REAL NOT NULL DEFAULT 0,
	throughput_mbps REAL NOT NULL DEFAULT 0,
	loss_rate REAL NOT NULL DEFAULT 0,
	retransmits INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	UNIQUE(attempt_id, protocol, ip_family, direction)
);
CREATE INDEX IF NOT EXISTS idx_probe_history_task_ts ON probe_history(task_id, ts);
CREATE INDEX IF NOT EXISTS idx_probe_history_ts ON probe_history(ts);

CREATE TABLE IF NOT EXISTS probe_light_raw (
	task_id INTEGER NOT NULL,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	ts INTEGER NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0,
	ok INTEGER NOT NULL DEFAULT 0,
	rtt_ms REAL NOT NULL DEFAULT 0,
	connect_ms REAL NOT NULL DEFAULT 0,
	retrans INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (task_id, protocol, ip_family, direction, ts, seq)
);
CREATE INDEX IF NOT EXISTS idx_probe_light_raw_ts ON probe_light_raw(ts);

CREATE TABLE IF NOT EXISTS probe_light_minutely (
	task_id INTEGER NOT NULL,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	bucket_ts INTEGER NOT NULL,
	total_count INTEGER NOT NULL DEFAULT 0,
	ok_count INTEGER NOT NULL DEFAULT 0,
	rtt_sum REAL NOT NULL DEFAULT 0,
	rtt_min REAL NOT NULL DEFAULT 0,
	rtt_max REAL NOT NULL DEFAULT 0,
	rtt_p95 REAL NOT NULL DEFAULT 0,
	rtt_p99 REAL NOT NULL DEFAULT 0,
	jitter_sum REAL NOT NULL DEFAULT 0,
	connect_sum REAL NOT NULL DEFAULT 0,
	retrans_sum INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (task_id, protocol, ip_family, direction, bucket_ts)
);
CREATE INDEX IF NOT EXISTS idx_probe_light_minutely_ts ON probe_light_minutely(bucket_ts);

CREATE TABLE IF NOT EXISTS probe_light_hourly (
	task_id INTEGER NOT NULL,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	bucket_ts INTEGER NOT NULL,
	total_count INTEGER NOT NULL DEFAULT 0,
	ok_count INTEGER NOT NULL DEFAULT 0,
	rtt_sum REAL NOT NULL DEFAULT 0,
	rtt_min REAL NOT NULL DEFAULT 0,
	rtt_max REAL NOT NULL DEFAULT 0,
	rtt_p95 REAL NOT NULL DEFAULT 0,
	rtt_p99 REAL NOT NULL DEFAULT 0,
	jitter_sum REAL NOT NULL DEFAULT 0,
	connect_sum REAL NOT NULL DEFAULT 0,
	retrans_sum INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (task_id, protocol, ip_family, direction, bucket_ts)
);
CREATE INDEX IF NOT EXISTS idx_probe_light_hourly_ts ON probe_light_hourly(bucket_ts);

CREATE TABLE IF NOT EXISTS diag_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL DEFAULT 0,
	kind TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	success INTEGER NOT NULL DEFAULT 0,
	error_kind TEXT NOT NULL DEFAULT 'ok',
	latency_ms REAL NOT NULL DEFAULT 0,
	total_ms REAL NOT NULL DEFAULT 0,
	pmtu_bytes INTEGER NOT NULL DEFAULT 0,
	quic_1200_ok INTEGER NOT NULL DEFAULT 0,
	loss_rate REAL NOT NULL DEFAULT 0,
	hops INTEGER NOT NULL DEFAULT 0,
	reached INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_diag_history_task_ts ON diag_history(task_id, ts);
CREATE INDEX IF NOT EXISTS idx_diag_history_ts ON diag_history(ts);
`

// Store manages the independent 90-day time-series SQLite database (data/metrics.db).
type Store struct {
	db     *sql.DB
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL;` + schema); err != nil {
		db.Close()
		return nil, err
	}
	for _, col := range []string{"net_rx_sum", "net_rx_max", "net_tx_sum", "net_tx_max"} {
		_, _ = db.Exec(`ALTER TABLE node_telemetry_hourly ADD COLUMN ` + col + ` REAL NOT NULL DEFAULT 0`)
	}
	_, _ = db.Exec(`ALTER TABLE probe_history ADD COLUMN rtt_jitter_ms REAL NOT NULL DEFAULT 0`)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{db: db, cancel: cancel}
	s.wg.Add(1)
	go s.pruneLoop(ctx)
	return s, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
	return s.db.Close()
}

func (s *Store) pruneLoop(ctx context.Context) {
	defer s.wg.Done()
	s.Prune(ctx, time.Now().UTC())
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.Prune(ctx, now.UTC())
		}
	}
}

func (s *Store) Prune(ctx context.Context, now time.Time) {
	nowUnix := now.Unix()
	cutoff := nowUnix - MaxWindowSec
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_raw WHERE ts < ?`, nowUnix-RawRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_minutely WHERE bucket_ts < ?`, nowUnix-MinutelyRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_hourly WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_raw WHERE ts < ?`, nowUnix-RawRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_minutely WHERE bucket_ts < ?`, nowUnix-MinutelyRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_hourly WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_history WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM diag_history WHERE ts < ?`, cutoff)
}

func truncateHour(ts int64) int64 {
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return ts - (ts % HourSeconds)
}

func truncateMinute(ts int64) int64 {
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return ts - (ts % MinuteSeconds)
}

// ClampExactRange normalizes [from, to] to second precision capped at now within the 90-day retention window.
func ClampExactRange(from, to int64, defaultSec int64) (int64, int64) {
	now := time.Now().UTC().Unix()
	minTS := now - MaxWindowSec
	if defaultSec <= 0 || defaultSec > MaxWindowSec {
		defaultSec = HourSeconds
	}
	if to <= 0 || to > now {
		to = now
	}
	if from <= 0 {
		from = to - defaultSec
	}
	if from < minTS {
		from = minTS
	}
	if to <= from {
		from = max64(minTS, to-60)
		if to <= from {
			to = from + 15
		}
	}
	return from, to
}

// TelemetryStepForSpan selects an appropriate display bucket step (seconds) for a telemetry window span.
func TelemetryStepForSpan(span int64) int64 {
	switch {
	case span <= 900:
		return 1
	case span <= 2*HourSeconds:
		return 3
	case span <= 6*HourSeconds:
		return 60
	case span <= 12*HourSeconds:
		return 120
	case span <= 24*HourSeconds:
		return 300
	case span <= 48*HourSeconds:
		return 600
	default:
		return HourSeconds
	}
}

// ProbeStepForSpan selects an appropriate bucket step (seconds) for probe/diag history charts.
func ProbeStepForSpan(span int64) int64 {
	switch {
	case span <= 1800:
		return 60
	case span <= 2*HourSeconds:
		return 120
	case span <= 6*HourSeconds:
		return 300
	case span <= 12*HourSeconds:
		return 600
	case span <= 24*HourSeconds:
		return 900
	case span <= 48*HourSeconds:
		return 1800
	default:
		return HourSeconds
	}
}

// ClampRange normalizes [from, to] to hour boundaries within the 90-day retention window.
func ClampRange(from, to int64, defaultDays int) (int64, int64) {
	now := time.Now().UTC().Unix()
	nowHour := truncateHour(now) + HourSeconds
	minTS := nowHour - MaxWindowSec
	if defaultDays <= 0 || defaultDays > RetentionDays {
		defaultDays = 30
	}
	if to <= 0 || to > nowHour {
		to = nowHour
	}
	if from <= 0 {
		from = to - int64(defaultDays)*86400
	}
	if from < minTS {
		from = minTS
	}
	if to <= from {
		to = from + 6*HourSeconds
		if to > nowHour {
			to = nowHour
			from = max64(minTS, to-6*HourSeconds)
		}
	}
	from = truncateHour(from)
	if to%HourSeconds != 0 {
		to = truncateHour(to) + HourSeconds
	}
	return from, to
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }
func round4(v float64) float64 { return float64(int64(v*10000+0.5)) / 10000 }
