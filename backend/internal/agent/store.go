package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"time"

	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/sqlbatch"
)

const Schema = `
CREATE TABLE IF NOT EXISTS agent_install_links (
 code_hash TEXT PRIMARY KEY,
 nonce TEXT NOT NULL,
 windows INTEGER NOT NULL,
 expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_install_links_expiry ON agent_install_links(expires_at);
CREATE TABLE IF NOT EXISTS agent_nodes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	region TEXT NOT NULL DEFAULT '',
	probe_host TEXT NOT NULL DEFAULT '',
	probe_host_v4 TEXT NOT NULL DEFAULT '',
	probe_host_v6 TEXT NOT NULL DEFAULT '',
	probe_port INTEGER NOT NULL DEFAULT 19400,
	protocols_json TEXT NOT NULL DEFAULT '["tcp","tls","quic"]',
	heartbeat_sec INTEGER NOT NULL DEFAULT 15,
	telemetry_sample_sec INTEGER NOT NULL DEFAULT 1,
	telemetry_report_sec INTEGER NOT NULL DEFAULT 10,
	light_report_sec INTEGER NOT NULL DEFAULT 3,
	cpu_freq_enabled INTEGER NOT NULL DEFAULT 1,
	proc_live INTEGER NOT NULL DEFAULT 0, proc_cmd INTEGER NOT NULL DEFAULT 0, proc_history INTEGER NOT NULL DEFAULT 0,
 proc_sample_sec INTEGER NOT NULL DEFAULT 60,
	proc_top_k INTEGER NOT NULL DEFAULT 10,
	health_probe_sec INTEGER NOT NULL DEFAULT 300,
	max_bandwidth_mb INTEGER NOT NULL DEFAULT 100,
	max_concurrency INTEGER NOT NULL DEFAULT 2,
	auto_update INTEGER NOT NULL DEFAULT 1,
	update_check_interval_min INTEGER NOT NULL DEFAULT 360,
	update_channel TEXT NOT NULL DEFAULT 'stable',
	update_pinned_version TEXT NOT NULL DEFAULT '',
	github_mirror TEXT NOT NULL DEFAULT '',
	update_download_base TEXT NOT NULL DEFAULT '',
	paused INTEGER NOT NULL DEFAULT 0,
	disabled INTEGER NOT NULL DEFAULT 0,
	probe_ready INTEGER NOT NULL DEFAULT 0,
	tcp_ready INTEGER NOT NULL DEFAULT 0,
	quic_ready INTEGER NOT NULL DEFAULT 0,
	quic_alpn TEXT NOT NULL DEFAULT '',
	quic_error TEXT NOT NULL DEFAULT '',
	public_ipv4 TEXT NOT NULL DEFAULT '',
	public_ipv6 TEXT NOT NULL DEFAULT '',
	config_version INTEGER NOT NULL DEFAULT 1,
	config_applied_version INTEGER NOT NULL DEFAULT 0,
	config_synced_at TEXT NOT NULL DEFAULT '',
	config_sync_error TEXT NOT NULL DEFAULT '',
	enroll_token_hash TEXT NOT NULL DEFAULT '',
	enroll_token_prefix TEXT NOT NULL DEFAULT '',
	enroll_expires_at TEXT NOT NULL DEFAULT '',
	install_step TEXT NOT NULL DEFAULT '',
	install_progress INTEGER NOT NULL DEFAULT 0,
	install_message TEXT NOT NULL DEFAULT '',
	install_error TEXT NOT NULL DEFAULT '',
	install_updated_at TEXT NOT NULL DEFAULT '',
	install_deadline_at TEXT NOT NULL DEFAULT '',
	install_report_hash TEXT NOT NULL DEFAULT '',
	install_report_expires_at TEXT NOT NULL DEFAULT '',
	cred_hash TEXT NOT NULL DEFAULT '',
	enrolled_at TEXT NOT NULL DEFAULT '',
	version TEXT NOT NULL DEFAULT '',
	commit_hash TEXT NOT NULL DEFAULT '',
	build_time TEXT NOT NULL DEFAULT '',
	go_version TEXT NOT NULL DEFAULT '',
	runtime_mode TEXT NOT NULL DEFAULT '',
	os TEXT NOT NULL DEFAULT '',
	arch TEXT NOT NULL DEFAULT '',
	work_state TEXT NOT NULL DEFAULT 'idle',
	update_state TEXT NOT NULL DEFAULT '',
	update_progress INTEGER NOT NULL DEFAULT 0,
	update_target_version TEXT NOT NULL DEFAULT '',
	update_message TEXT NOT NULL DEFAULT '',
	telemetry_json TEXT NOT NULL DEFAULT '',
	display_fields_json TEXT NOT NULL DEFAULT '',
	last_heartbeat_at TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_agent_nodes_cred ON agent_nodes(cred_hash);
CREATE INDEX IF NOT EXISTS idx_agent_nodes_token ON agent_nodes(enroll_token_hash);

CREATE TABLE IF NOT EXISTS agent_tasks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	source_agent_id INTEGER NOT NULL REFERENCES agent_nodes(id) ON DELETE CASCADE,
	target_agent_id INTEGER NOT NULL REFERENCES agent_nodes(id) ON DELETE CASCADE,
	protocol TEXT NOT NULL DEFAULT 'tcp_quic',
	ip_family TEXT NOT NULL DEFAULT 'auto',
	bidirectional INTEGER NOT NULL DEFAULT 1,
	light_enabled INTEGER NOT NULL DEFAULT 1,
	light_interval_sec INTEGER NOT NULL DEFAULT 1,
	light_payload_bytes INTEGER NOT NULL DEFAULT 64,
	bulk_enabled INTEGER NOT NULL DEFAULT 1,
	interval_sec INTEGER NOT NULL DEFAULT 1800,
	duration_sec INTEGER NOT NULL DEFAULT 8,
	max_bytes_mb INTEGER NOT NULL DEFAULT 16,
	task_token TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	last_run_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_pair ON agent_tasks(source_agent_id, target_agent_id);
`

const (
	tokenTTL                = 15 * time.Minute
	offlineThreshold        = 45 * time.Second
	displayTelemetryFlagKey = "display_telemetry_fields"
)

var (
	ErrNotFound     = errors.New("agent not found")
	ErrTaskNotFound = errors.New("agent task not found")
	ErrBadInput     = errors.New("invalid agent input")
	ErrConflict     = errors.New("agent name already exists")
	ErrInvalidToken = errors.New("invalid or expired enrollment token")
	ErrUnauthorized = errors.New("invalid agent credential")
	ErrDisabled     = errors.New("agent is disabled")
	ErrRevoked      = errors.New("agent credential revoked")
	ErrOffline      = errors.New("agent is offline")
)

type Service struct {
	writes  *sqlbatch.Writer
	db      *sql.DB
	metrics *metrics.Store
}

func New(db *sql.DB) *Service {
	return &Service{writes: sqlbatch.New(db), db: db}
}

func (s *Service) SetMetrics(st *metrics.Store) {
	if st != nil {
		st.ProcessHistoryAllowed = func(ctx context.Context, id int64) bool {
			var enabled bool
			return s.db.QueryRowContext(ctx, `SELECT proc_history AND proc_sample_sec>0 AND NOT disabled FROM agent_nodes WHERE id=?`, id).Scan(&enabled) == nil && enabled
		}
	}
	s.metrics = st
}

// Metrics exposes the attached time-series store for MCP queries and accounting.
func (s *Service) Metrics() *metrics.Store {
	return s.metrics
}

// DB exposes the underlying main SQLite database handle for inspection and maintenance.
func (s *Service) DB() *sql.DB {
	return s.db
}

// PruneLegacyResults cleans up unbounded probe/diag result history in moshiro.db.
func (s *Service) PruneLegacyResults(ctx context.Context, probeDays, rttSampleDays, diagDays int, dryRun bool) (map[string]int64, error) {
	now := time.Now().UTC()
	out := map[string]int64{"probe_rows": 0, "rtt_samples_stripped": 0, "diag_rows": 0}
	if probeDays > 0 {
		cut := now.AddDate(0, 0, -probeDays).Format(time.RFC3339)
		var cnt int64
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_probe_results WHERE created_at < ?`, cut).Scan(&cnt)
		out["probe_rows"] = cnt
		if !dryRun && cnt > 0 {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_probe_results WHERE created_at < ?`, cut); err != nil {
				return out, err
			}
		}
	}
	if rttSampleDays >= 0 {
		cut := now.AddDate(0, 0, -rttSampleDays).Format(time.RFC3339)
		var cnt int64
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_probe_results WHERE created_at < ? AND rtt_samples_json <> '[]' AND rtt_samples_json <> ''`, cut).Scan(&cnt)
		out["rtt_samples_stripped"] = cnt
		if !dryRun && cnt > 0 {
			_, _ = s.db.ExecContext(ctx, `UPDATE agent_probe_results SET rtt_samples_json = '[]' WHERE created_at < ? AND rtt_samples_json <> '[]' AND rtt_samples_json <> ''`, cut)
		}
	}
	if diagDays > 0 {
		cut := now.AddDate(0, 0, -diagDays).Format(time.RFC3339)
		var cnt int64
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_diag_results WHERE created_at < ?`, cut).Scan(&cnt)
		out["diag_rows"] = cnt
		if !dryRun && cnt > 0 {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_diag_results WHERE created_at < ?`, cut); err != nil {
				return out, err
			}
		}
	}
	if !dryRun {
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
	}
	return out, nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func sanitizeProtocols(input []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, 3)
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, raw := range input {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case ProtocolTCP, "raw-tcp":
			add(ProtocolTCP)
		case ProtocolTLS:
			add(ProtocolTLS)
		case ProtocolQUIC, "raw-quic":
			add(ProtocolQUIC)
		case ProtocolTCPQUIC, "tcp+quic", "both":
			add(ProtocolTCP)
			add(ProtocolQUIC)
		case ProtocolTCPTLS, "tcp+tls":
			add(ProtocolTCP)
			add(ProtocolTLS)
		case ProtocolTLSQUIC, "tls+quic":
			add(ProtocolTLS)
			add(ProtocolQUIC)
		case ProtocolAll:
			add(ProtocolTCP)
			add(ProtocolTLS)
			add(ProtocolQUIC)
		}
	}
	if len(out) == 0 {
		return []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC}
	}
	return out
}

func clampFreqDefaults(sampleSec, reportSec, lightReportSec int) (int, int, int) {
	if sampleSec < 1 {
		sampleSec = 1
	} else if sampleSec > 30 {
		sampleSec = 30
	}
	if reportSec < 1 {
		reportSec = 10
	} else if reportSec > 60 {
		reportSec = 60
	}
	if reportSec < sampleSec {
		reportSec = sampleSec
	}
	if lightReportSec < 1 {
		lightReportSec = 3
	} else if lightReportSec > 30 {
		lightReportSec = 30
	}
	return sampleSec, reportSec, lightReportSec
}

func sanitizeIPFamily(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case IPFamilyV4:
		return IPFamilyV4
	case IPFamilyV6:
		return IPFamilyV6
	case IPFamilyDual:
		return IPFamilyDual
	default:
		return IPFamilyAuto
	}
}

func sanitizeUpdateChannel(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), UpdateChannelPinned) {
		return UpdateChannelPinned
	}
	return UpdateChannelStable
}

func clampUpdateInterval(mins int) int {
	if mins <= 0 {
		return 360
	}
	if mins < 15 {
		return 15
	}
	if mins > 10080 {
		return 10080
	}
	return mins
}

func sanitizePublicIP(raw string, wantV6 bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return ""
	}
	if wantV6 {
		if ip.To4() != nil {
			return ""
		}
		return ip.String()
	}
	if ip.To4() == nil {
		return ""
	}
	return ip.To4().String()
}

func clampDefaults(port, heartbeat, maxBW, maxConc int) (int, int, int, int) {
	if port <= 0 || port > 65535 {
		port = 19400
	}
	if heartbeat < 5 {
		heartbeat = 15
	} else if heartbeat > 300 {
		heartbeat = 300
	}
	if maxBW <= 0 {
		maxBW = 100
	} else if maxBW > 10000 {
		maxBW = 10000
	}
	if maxConc <= 0 {
		maxConc = 2
	} else if maxConc > 32 {
		maxConc = 32
	}
	return port, heartbeat, maxBW, maxConc
}
