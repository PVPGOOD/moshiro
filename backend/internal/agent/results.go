package agent

import (
	"context"
	"strings"
	"time"
)

const ResultsSchema = `
CREATE TABLE IF NOT EXISTS agent_probe_results (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	attempt_id TEXT NOT NULL,
	task_id INTEGER NOT NULL DEFAULT 0,
	agent_id INTEGER NOT NULL DEFAULT 0,
	protocol TEXT NOT NULL,
	direction TEXT NOT NULL DEFAULT 'outbound',
	success INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	connect_ms REAL NOT NULL DEFAULT 0,
	rtt_ms REAL NOT NULL DEFAULT 0,
	min_rtt_ms REAL NOT NULL DEFAULT 0,
	rtt_var_ms REAL NOT NULL DEFAULT 0,
	throughput_mbps REAL NOT NULL DEFAULT 0,
	bytes_sent INTEGER NOT NULL DEFAULT 0,
	bytes_received INTEGER NOT NULL DEFAULT 0,
	cwnd_bytes INTEGER NOT NULL DEFAULT 0,
	max_cwnd_bytes INTEGER NOT NULL DEFAULT 0,
	in_flight_bytes INTEGER NOT NULL DEFAULT 0,
	loss_rate REAL NOT NULL DEFAULT 0,
	retransmits INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	UNIQUE(attempt_id, direction)
);
CREATE INDEX IF NOT EXISTS idx_probe_results_task ON agent_probe_results(task_id, id DESC);
`

type ProbeReport struct {
	ID             int64   `json:"id,omitempty"`
	AttemptID      string  `json:"attempt_id"`
	TaskID         int64   `json:"task_id"`
	AgentID        int64   `json:"agent_id"`
	Protocol       string  `json:"protocol"`
	Direction      string  `json:"direction"`
	Success        bool    `json:"success"`
	Error          string  `json:"error,omitempty"`
	ConnectMS      float64 `json:"connect_ms"`
	RTTMS          float64 `json:"rtt_ms,omitempty"`
	MinRTTMS       float64 `json:"min_rtt_ms,omitempty"`
	RTTVarMS       float64 `json:"rtt_var_ms,omitempty"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	BytesSent      int64   `json:"bytes_sent"`
	BytesReceived  int64   `json:"bytes_received"`
	CwndBytes      int64   `json:"cwnd_bytes,omitempty"`
	MaxCwndBytes   int64   `json:"max_cwnd_bytes,omitempty"`
	InFlightBytes  int64   `json:"in_flight_bytes,omitempty"`
	LossRate       float64 `json:"loss_rate,omitempty"`
	Retransmits    int64   `json:"retransmits,omitempty"`
	CreatedAt      string  `json:"created_at,omitempty"`
}

func (s *Service) RecordProbeReport(ctx context.Context, agentID int64, r ProbeReport) error {
	attemptID := strings.TrimSpace(r.AttemptID)
	if attemptID == "" {
		return ErrBadInput
	}
	dir := strings.TrimSpace(r.Direction)
	if dir == "" {
		dir = "outbound"
	}
	proto := strings.ToLower(strings.TrimSpace(r.Protocol))
	if proto != ProtocolTCP && proto != ProtocolQUIC {
		proto = ProtocolTCP
	}
	okInt := 0
	if r.Success {
		okInt = 1
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	// Idempotent insert keyed by (attempt_id, direction).
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO agent_probe_results (
			attempt_id, task_id, agent_id, protocol, direction, success, error,
			connect_ms, rtt_ms, min_rtt_ms, rtt_var_ms, throughput_mbps,
			bytes_sent, bytes_received, cwnd_bytes, max_cwnd_bytes, in_flight_bytes,
			loss_rate, retransmits, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, attemptID, r.TaskID, agentID, proto, dir, okInt, strings.TrimSpace(r.Error),
		r.ConnectMS, r.RTTMS, r.MinRTTMS, r.RTTVarMS, r.ThroughputMbps,
		r.BytesSent, r.BytesReceived, r.CwndBytes, r.MaxCwndBytes, r.InFlightBytes,
		r.LossRate, r.Retransmits, nowStr)
	return err
}

func (s *Service) ListProbeResults(ctx context.Context, taskID int64, limit int) ([]ProbeReport, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `
		SELECT id, attempt_id, task_id, agent_id, protocol, direction, success, error,
		       connect_ms, rtt_ms, min_rtt_ms, rtt_var_ms, throughput_mbps,
		       bytes_sent, bytes_received, cwnd_bytes, max_cwnd_bytes, in_flight_bytes,
		       loss_rate, retransmits, created_at
		FROM agent_probe_results`
	var args []any
	if taskID > 0 {
		query += ` WHERE task_id = ?`
		args = append(args, taskID)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProbeReport{}
	for rows.Next() {
		var r ProbeReport
		var okInt int
		if err := rows.Scan(
			&r.ID, &r.AttemptID, &r.TaskID, &r.AgentID, &r.Protocol, &r.Direction, &okInt, &r.Error,
			&r.ConnectMS, &r.RTTMS, &r.MinRTTMS, &r.RTTVarMS, &r.ThroughputMbps,
			&r.BytesSent, &r.BytesReceived, &r.CwndBytes, &r.MaxCwndBytes, &r.InFlightBytes,
			&r.LossRate, &r.Retransmits, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.Success = okInt != 0
		out = append(out, r)
	}
	return out, nil
}
