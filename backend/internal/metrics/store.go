package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"moshiro/backend/internal/sqlbatch"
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
	cpu_user REAL NOT NULL DEFAULT 0,
	cpu_sys REAL NOT NULL DEFAULT 0,
	cpu_softirq REAL NOT NULL DEFAULT 0,
	cpu_iowait REAL NOT NULL DEFAULT 0,
	cpu_steal REAL NOT NULL DEFAULT 0,
	cpu_freq REAL NOT NULL DEFAULT 0,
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
	cpu_freq_sum REAL NOT NULL DEFAULT 0,
	cpu_freq_min REAL NOT NULL DEFAULT 0,
	cpu_freq_max REAL NOT NULL DEFAULT 0,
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
	cpu_freq_sum REAL NOT NULL DEFAULT 0,
	cpu_freq_min REAL NOT NULL DEFAULT 0,
	cpu_freq_max REAL NOT NULL DEFAULT 0,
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

CREATE TABLE IF NOT EXISTS telemetry_minutely_chunks (
	node_id INTEGER NOT NULL,
	chunk_ts INTEGER NOT NULL,
	count INTEGER NOT NULL DEFAULT 0,
	codec INTEGER NOT NULL DEFAULT 1,
	raw_bytes INTEGER NOT NULL DEFAULT 0,
	blob BLOB NOT NULL,
	PRIMARY KEY (node_id, chunk_ts)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS proc_snapshot_hot (
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	entries_json TEXT NOT NULL DEFAULT '[]',
	PRIMARY KEY (node_id, ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_proc_snapshot_hot_ts ON proc_snapshot_hot(ts);

CREATE TABLE IF NOT EXISTS proc_snapshot_chunks (
	node_id INTEGER NOT NULL,
	chunk_ts INTEGER NOT NULL,
	count INTEGER NOT NULL DEFAULT 0,
	codec INTEGER NOT NULL DEFAULT 1,
	raw_bytes INTEGER NOT NULL DEFAULT 0,
	blob BLOB NOT NULL,
	PRIMARY KEY (node_id, chunk_ts)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS node_health_raw (
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	cpu_steal_pct REAL NOT NULL DEFAULT 0,
	cpu_iowait_pct REAL NOT NULL DEFAULT 0,
	cpu_sched_jitter_us REAL NOT NULL DEFAULT 0,
	cpu_sched_p99_us REAL NOT NULL DEFAULT 0,
	psi_cpu_some10 REAL NOT NULL DEFAULT 0,
	psi_mem_some10 REAL NOT NULL DEFAULT 0,
	psi_mem_full10 REAL NOT NULL DEFAULT 0,
	psi_io_some10 REAL NOT NULL DEFAULT 0,
	psi_io_full10 REAL NOT NULL DEFAULT 0,
	mem_lat_ns REAL NOT NULL DEFAULT 0,
	mem_swap_pct REAL NOT NULL DEFAULT 0,
	mem_pgmajfault_ps REAL NOT NULL DEFAULT 0,
	disk_read_bps INTEGER NOT NULL DEFAULT 0,
	disk_write_bps INTEGER NOT NULL DEFAULT 0,
	disk_read_iops REAL NOT NULL DEFAULT 0,
	disk_write_iops REAL NOT NULL DEFAULT 0,
	disk_await_ms REAL NOT NULL DEFAULT 0,
	disk_util_pct REAL NOT NULL DEFAULT 0,
	disk_read_lat_ms REAL NOT NULL DEFAULT 0,
	disk_write_lat_ms REAL NOT NULL DEFAULT 0,
	disk_fsync_ms REAL NOT NULL DEFAULT 0,
	oversell_score INTEGER NOT NULL DEFAULT 0,
	oversell_level TEXT NOT NULL DEFAULT 'normal',
	PRIMARY KEY (node_id, ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_node_health_raw_ts ON node_health_raw(ts);

CREATE TABLE IF NOT EXISTS node_health_samples (
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	cpu_steal_pct REAL NOT NULL DEFAULT 0,
	cpu_iowait_pct REAL NOT NULL DEFAULT 0,
	cpu_sched_jitter_us REAL NOT NULL DEFAULT 0,
	cpu_sched_p99_us REAL NOT NULL DEFAULT 0,
	psi_cpu_some10 REAL NOT NULL DEFAULT 0,
	psi_mem_some10 REAL NOT NULL DEFAULT 0,
	psi_mem_full10 REAL NOT NULL DEFAULT 0,
	psi_io_some10 REAL NOT NULL DEFAULT 0,
	psi_io_full10 REAL NOT NULL DEFAULT 0,
	mem_lat_ns REAL NOT NULL DEFAULT 0,
	mem_swap_pct REAL NOT NULL DEFAULT 0,
	mem_pgmajfault_ps REAL NOT NULL DEFAULT 0,
	disk_read_bps INTEGER NOT NULL DEFAULT 0,
	disk_write_bps INTEGER NOT NULL DEFAULT 0,
	disk_read_iops REAL NOT NULL DEFAULT 0,
	disk_write_iops REAL NOT NULL DEFAULT 0,
	disk_await_ms REAL NOT NULL DEFAULT 0,
	disk_util_pct REAL NOT NULL DEFAULT 0,
	disk_read_lat_ms REAL NOT NULL DEFAULT 0,
	disk_write_lat_ms REAL NOT NULL DEFAULT 0,
	disk_fsync_ms REAL NOT NULL DEFAULT 0,
	oversell_score INTEGER NOT NULL DEFAULT 0,
	oversell_level TEXT NOT NULL DEFAULT 'normal',
	PRIMARY KEY (node_id, ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_node_health_ts ON node_health_samples(ts);

CREATE TABLE IF NOT EXISTS node_anomaly_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	kind TEXT NOT NULL,
	severity TEXT NOT NULL DEFAULT 'warning',
	reason TEXT NOT NULL DEFAULT '',
	peak_value REAL NOT NULL DEFAULT 0,
	cpu_pct REAL NOT NULL DEFAULT 0,
	cpu_user_pct REAL NOT NULL DEFAULT 0,
	cpu_sys_pct REAL NOT NULL DEFAULT 0,
	cpu_softirq_pct REAL NOT NULL DEFAULT 0,
	cpu_iowait_pct REAL NOT NULL DEFAULT 0,
	cpu_steal_pct REAL NOT NULL DEFAULT 0,
	mem_pct REAL NOT NULL DEFAULT 0,
	disk_pct REAL NOT NULL DEFAULT 0,
	load1 REAL NOT NULL DEFAULT 0,
	psi_cpu_some10 REAL NOT NULL DEFAULT 0,
	psi_mem_some10 REAL NOT NULL DEFAULT 0,
	psi_io_some10 REAL NOT NULL DEFAULT 0,
	disk_await_ms REAL NOT NULL DEFAULT 0,
	disk_fsync_ms REAL NOT NULL DEFAULT 0,
	mem_lat_ns REAL NOT NULL DEFAULT 0,
	procs_json TEXT NOT NULL DEFAULT '[]',
	raw_ticks_blob BLOB
);
CREATE INDEX IF NOT EXISTS idx_node_anomaly_node_ts ON node_anomaly_events(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_node_anomaly_ts ON node_anomaly_events(ts);

CREATE TABLE IF NOT EXISTS node_ops_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	actor_key TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	dry_run INTEGER NOT NULL DEFAULT 0,
	ok INTEGER NOT NULL DEFAULT 0,
	exit_code INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	reboot_triggered INTEGER NOT NULL DEFAULT 0,
	summary TEXT NOT NULL DEFAULT '',
	detail_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_node_ops_events_node_ts ON node_ops_events(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_node_ops_events_ts ON node_ops_events(ts);

CREATE TABLE IF NOT EXISTS node_auth_minutely (
	node_id INTEGER NOT NULL,
	bucket_ts INTEGER NOT NULL,
	ssh_failed INTEGER NOT NULL DEFAULT 0,
	ssh_accepted INTEGER NOT NULL DEFAULT 0,
	sudo_count INTEGER NOT NULL DEFAULT 0,
	top_ips_json TEXT NOT NULL DEFAULT '{}',
	top_users_json TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY (node_id, bucket_ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_node_auth_minutely_ts ON node_auth_minutely(bucket_ts);

CREATE TABLE IF NOT EXISTS node_drift_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	kind TEXT NOT NULL,
	subject TEXT NOT NULL,
	action TEXT NOT NULL,
	old_val TEXT NOT NULL DEFAULT '',
	new_val TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_node_drift_events_node_ts ON node_drift_events(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_node_drift_events_ts ON node_drift_events(ts);

CREATE TABLE IF NOT EXISTS node_kernel_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	kind TEXT NOT NULL,
	severity TEXT NOT NULL DEFAULT 'warning',
	message TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_node_kernel_events_node_ts ON node_kernel_events(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_node_kernel_events_ts ON node_kernel_events(ts);

CREATE TABLE IF NOT EXISTS node_pkg_inventory (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	pkg_manager TEXT NOT NULL DEFAULT '',
	distro_id TEXT NOT NULL DEFAULT '',
	distro_version TEXT NOT NULL DEFAULT '',
	reboot_required INTEGER NOT NULL DEFAULT 0,
	reboot_packages_json TEXT NOT NULL DEFAULT '[]',
	pending_security_count INTEGER NOT NULL DEFAULT 0,
	versions_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_node_pkg_inventory_node_ts ON node_pkg_inventory(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_node_pkg_inventory_ts ON node_pkg_inventory(ts);

CREATE TABLE IF NOT EXISTS node_traffic_minutely (
	node_id INTEGER NOT NULL,
	bucket_ts INTEGER NOT NULL,
	ctrl_raw_rx INTEGER NOT NULL DEFAULT 0,
	ctrl_raw_tx INTEGER NOT NULL DEFAULT 0,
	ctrl_wire_rx INTEGER NOT NULL DEFAULT 0,
	ctrl_wire_tx INTEGER NOT NULL DEFAULT 0,
	probe_rx INTEGER NOT NULL DEFAULT 0,
	probe_tx INTEGER NOT NULL DEFAULT 0,
	http_rx INTEGER NOT NULL DEFAULT 0,
	http_tx INTEGER NOT NULL DEFAULT 0,
	host_rx_delta INTEGER NOT NULL DEFAULT 0,
	host_tx_delta INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, bucket_ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_node_traffic_minutely_ts ON node_traffic_minutely(bucket_ts);

CREATE TABLE IF NOT EXISTS storage_policy (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	policy_json TEXT NOT NULL DEFAULT '{}',
	updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS traffic_quota (
	node_id INTEGER PRIMARY KEY,
	max_daily_mb INTEGER NOT NULL DEFAULT 0,
	max_monthly_mb INTEGER NOT NULL DEFAULT 0,
	warn_percent INTEGER NOT NULL DEFAULT 80,
	action TEXT NOT NULL DEFAULT 'alert',
	updated_at TEXT NOT NULL DEFAULT ''
);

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
	ProcessHistoryAllowed func(context.Context, int64) bool
	archiveMu             sync.Mutex
	writes                *sqlbatch.Writer
	traffic               trafficBuffer
	db                    *sql.DB
	path                  string
	cancel                context.CancelFunc
	wg                    sync.WaitGroup
}

func Open(path string) (*Store, error) {
	isNew := path == ":memory:"
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if st, err := os.Stat(path); os.IsNotExist(err) || (err == nil && st.Size() == 0) {
			isNew = true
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
	if isNew {
		_, _ = db.Exec(`PRAGMA auto_vacuum = INCREMENTAL;`)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA journal_size_limit = 4194304; PRAGMA synchronous = NORMAL;` + schema); err != nil {
		db.Close()
		return nil, err
	}
	for _, stmt := range []string{
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_freq REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_user REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_sys REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_softirq REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_iowait REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_raw ADD COLUMN cpu_steal REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_anomaly_events ADD COLUMN raw_ticks_blob BLOB`,
		`ALTER TABLE node_telemetry_minutely ADD COLUMN cpu_freq_sum REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_minutely ADD COLUMN cpu_freq_min REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_minutely ADD COLUMN cpu_freq_max REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN cpu_freq_sum REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN cpu_freq_min REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN cpu_freq_max REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN net_rx_sum REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN net_rx_max REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN net_tx_sum REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE node_telemetry_hourly ADD COLUMN net_tx_max REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE probe_history ADD COLUMN rtt_jitter_ms REAL NOT NULL DEFAULT 0`,
	} {
		_, _ = db.Exec(stmt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{writes: sqlbatch.New(db), db: db, path: path, cancel: cancel}
	s.wg.Add(2)
	go s.trafficLoop(ctx)
	go s.pruneLoop(ctx)
	return s, nil
}

// DB exposes the underlying handle for maintenance and storage inspection helpers.
func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// Path returns the configured SQLite path.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// InspectStorage reports physical file usage, freelist pages, and per-table sizes for metrics.db.
func (s *Store) InspectStorage(ctx context.Context) DBStorageReport {
	if s == nil {
		return DBStorageReport{Label: "metrics"}
	}
	return InspectDB(ctx, s.db, "metrics", s.path)
}

// GetStoragePolicy returns the persisted storage policy (falling back to defaults).
func (s *Store) GetStoragePolicy(ctx context.Context) StoragePolicy {
	def := DefaultStoragePolicy()
	if s == nil {
		return def
	}
	var raw, updatedAt string
	if err := s.db.QueryRowContext(ctx, `SELECT policy_json, updated_at FROM storage_policy WHERE id = 1`).Scan(&raw, &updatedAt); err != nil {
		return def
	}
	p := def
	if json.Unmarshal([]byte(raw), &p) == nil {
		p = clampStoragePolicy(p)
	}
	p.UpdatedAt = updatedAt
	return p
}

// SetStoragePolicy validates, persists, and applies WAL journal size limits immediately.
func (s *Store) SetStoragePolicy(ctx context.Context, next StoragePolicy) (StoragePolicy, error) {
	p := clampStoragePolicy(next)
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if s == nil {
		return p, nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO storage_policy (id, policy_json, updated_at)
		VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET policy_json = excluded.policy_json, updated_at = excluded.updated_at
	`, string(raw), p.UpdatedAt); err != nil {
		return p, err
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA journal_size_limit = ?`, int64(p.JournalSizeLimitMB)*1024*1024)
	return p, nil
}

// Compact seals cold minute telemetry/process rows, reclaims free pages, and truncates the WAL file.
func (s *Store) Compact(ctx context.Context, fullVacuum bool) (map[string]any, error) {
	if s == nil {
		return map[string]any{}, nil
	}
	before := s.InspectStorage(ctx)
	pol := s.GetStoragePolicy(ctx)
	now := time.Now().UTC().Unix()
	hotCut := now - int64(pol.MinutelyHotHours)*HourSeconds

	telChunks, telRows, telErr := s.SealMinutelyTelemetry(ctx, hotCut)
	procChunks, procRows, procErr := s.SealProcSnapshots(ctx, now-DaySeconds)
	if fullVacuum {
		_, _ = s.db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL`)
		if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
			return nil, err
		}
	} else {
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(512)`)
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	_, _ = s.db.ExecContext(ctx, `PRAGMA optimize`)
	after := s.InspectStorage(ctx)
	res := map[string]any{
		"telemetry_chunks_written": telChunks,
		"telemetry_rows_sealed":    telRows,
		"proc_chunks_written":      procChunks,
		"proc_rows_sealed":         procRows,
		"before_bytes":             before.TotalBytes,
		"after_bytes":              after.TotalBytes,
		"reclaimed_bytes":          before.TotalBytes - after.TotalBytes,
		"full_vacuum":              fullVacuum,
	}
	if telErr != nil {
		res["telemetry_seal_error"] = telErr.Error()
	}
	if procErr != nil {
		res["proc_seal_error"] = procErr.Error()
	}
	return res, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
	return errors.Join(s.flushTraffic(true), s.db.Close())
}

func (s *Store) pruneLoop(ctx context.Context) {
	defer s.wg.Done()
	// Delay initial background prune slightly so short-lived callers/tests opening a store do not race at t=0.
	initTimer := time.NewTimer(15 * time.Second)
	defer initTimer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-initTimer.C:
		s.Prune(ctx, time.Now().UTC())
	}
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
	pol := s.GetStoragePolicy(ctx)
	rawSec := int64(pol.RawRetentionMin) * MinuteSeconds
	hotMinSec := int64(pol.MinutelyHotHours) * HourSeconds
	retentionSec := int64(pol.MetricsRetentionDays) * DaySeconds
	procRetentionSec := int64(pol.ProcRetentionDays) * DaySeconds
	cutoff := nowUnix - retentionSec

	// Seal cold minutely telemetry & hot process snapshots into compressed BLOB chunks before deleting hot rows.
	if _, _, err := s.SealMinutelyTelemetry(ctx, nowUnix-hotMinSec); err != nil && ctx.Err() == nil {
		slog.Warn("metrics archive incomplete", "kind", "MinutelyTelemetry")
	}
	if _, _, err := s.SealProcSnapshots(ctx, nowUnix-DaySeconds); err != nil && ctx.Err() == nil {
		slog.Warn("metrics archive incomplete", "kind", "ProcSnapshots")
	}

	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_raw WHERE ts < ?`, nowUnix-rawSec)
	// Only sealDays may delete unexpired source rows, in the same transaction as the chunk.
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_minutely WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM telemetry_minutely_chunks WHERE chunk_ts < ?`, truncateDay(cutoff))
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_hourly WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_hot WHERE ts < ?`, nowUnix-procRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_chunks WHERE chunk_ts < ?`, truncateDay(nowUnix-procRetentionSec))
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_health_raw WHERE ts < ?`, nowUnix-rawSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_health_samples WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_anomaly_events WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_ops_events WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_auth_minutely WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_drift_events WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_kernel_events WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_pkg_inventory WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_traffic_minutely WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_raw WHERE ts < ?`, nowUnix-rawSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_minutely WHERE bucket_ts < ?`, nowUnix-MinutelyRetentionSec)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_light_hourly WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_history WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM diag_history WHERE ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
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
