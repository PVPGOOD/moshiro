package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"moshiro/backend/internal/metrics"
)

const DiagSchema = `
CREATE TABLE IF NOT EXISTS agent_diag_tasks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	agent_id INTEGER NOT NULL REFERENCES agent_nodes(id) ON DELETE CASCADE,
	target_agent_id INTEGER NOT NULL DEFAULT 0,
	kind TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	params_json TEXT NOT NULL DEFAULT '{}',
	interval_sec INTEGER NOT NULL DEFAULT 300,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_run_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_diag_tasks_agent ON agent_diag_tasks(agent_id);

CREATE INDEX IF NOT EXISTS idx_diag_due ON agent_diag_tasks(
    (COALESCE(unixepoch(last_run_at),0) + interval_sec), id
) WHERE enabled = 1;

CREATE TABLE IF NOT EXISTS agent_diag_results (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	request_id TEXT NOT NULL DEFAULT '',
	task_id INTEGER NOT NULL DEFAULT 0,
	agent_id INTEGER NOT NULL DEFAULT 0,
	agent_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	target_ip TEXT NOT NULL DEFAULT '',
	ip_family TEXT NOT NULL DEFAULT '',
	success INTEGER NOT NULL DEFAULT 0,
	error_kind TEXT NOT NULL DEFAULT 'ok',
	error TEXT NOT NULL DEFAULT '',
	latency_ms REAL NOT NULL DEFAULT 0,
	total_ms REAL NOT NULL DEFAULT 0,
	detail_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_diag_results_task ON agent_diag_results(task_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_diag_results_agent ON agent_diag_results(agent_id, id DESC);
`

var ErrDiagTaskNotFound = errors.New("diag task not found")

type DiagParams struct {
	IPFamily   string `json:"ip_family,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	Port       int    `json:"port,omitempty"`
	RecordType string `json:"record_type,omitempty"`
	Server     string `json:"server,omitempty"`
	SNI        string `json:"sni,omitempty"`
	Count      int    `json:"count,omitempty"`
	MaxHops    int    `json:"max_hops,omitempty"`
	Queries    int    `json:"queries,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

// DiagRunRequest is sent over WSS ("diag.run") to an Agent and accepted by Admin/MCP APIs.
type DiagPingSample struct {
	Seq   int     `json:"seq"`
	OK    bool    `json:"ok"`
	RTTMS float64 `json:"rtt_ms,omitempty"`
	TTL   int     `json:"ttl,omitempty"`
	Mode  string  `json:"mode,omitempty"`
}

type DiagEvent struct {
	RequestID string          `json:"request_id,omitempty"`
	Kind      string          `json:"kind"`
	Stage     string          `json:"stage"`
	TargetIP  string          `json:"target_ip,omitempty"`
	IPFamily  string          `json:"ip_family,omitempty"`
	Message   string          `json:"message,omitempty"`
	Hop       json.RawMessage `json:"hop,omitempty"`
	Ping      *DiagPingSample `json:"ping,omitempty"`
}

type DiagRunRequest struct {
	RequestID     string `json:"request_id,omitempty"`
	TaskID        int64  `json:"task_id,omitempty"`
	AgentID       int64  `json:"agent_id,omitempty"`
	TargetAgentID int64  `json:"target_agent_id,omitempty"`
	Kind          string `json:"kind"`
	Target        string `json:"target"`
	IPFamily      string `json:"ip_family,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	Port          int    `json:"port,omitempty"`
	RecordType    string `json:"record_type,omitempty"`
	Server        string `json:"server,omitempty"`
	SNI           string `json:"sni,omitempty"`
	Count         int    `json:"count,omitempty"`
	MaxHops       int    `json:"max_hops,omitempty"`
	Queries       int    `json:"queries,omitempty"`
	TimeoutSec    int    `json:"timeout_sec,omitempty"`
	IsPeerAgent   bool   `json:"is_peer_agent,omitempty"`
}

// DiagResult mirrors agent/internal/diag.Result.
type DiagResult struct {
	ID          int64          `json:"id,omitempty"`
	RequestID   string         `json:"request_id,omitempty"`
	TaskID      int64          `json:"task_id,omitempty"`
	AgentID     int64          `json:"agent_id,omitempty"`
	AgentName   string         `json:"agent_name,omitempty"`
	Kind        string         `json:"kind"`
	KindLabel   string         `json:"kind_label,omitempty"`
	Target      string         `json:"target"`
	TargetIP    string         `json:"target_ip,omitempty"`
	IPFamily    string         `json:"ip_family,omitempty"`
	Success     bool           `json:"success"`
	ErrorKind   string         `json:"error_kind,omitempty"`
	Error       string         `json:"error,omitempty"`
	LatencyMS   float64        `json:"latency_ms,omitempty"`
	TotalMS     float64        `json:"total_ms,omitempty"`
	HTTP        map[string]any `json:"http,omitempty"`
	DNS         map[string]any `json:"dns,omitempty"`
	PMTU        map[string]any `json:"pmtu,omitempty"`
	Ping        map[string]any `json:"ping,omitempty"`
	Trace       map[string]any `json:"trace,omitempty"`
	CollectedAt string         `json:"collected_at,omitempty"`
	CreatedAt   string         `json:"created_at,omitempty"`
}

type DiagTask struct {
	ID              int64       `json:"id"`
	Name            string      `json:"name"`
	AgentID         int64       `json:"agent_id"`
	AgentName       string      `json:"agent_name"`
	TargetAgentID   int64       `json:"target_agent_id,omitempty"`
	TargetAgentName string      `json:"target_agent_name,omitempty"`
	Kind            string      `json:"kind"`
	KindLabel       string      `json:"kind_label"`
	Target          string      `json:"target"`
	Params          DiagParams  `json:"params"`
	IntervalSec     int         `json:"interval_sec"`
	Enabled         bool        `json:"enabled"`
	Status          string      `json:"status"`
	StatusLabel     string      `json:"status_label"`
	StatusTone      string      `json:"status_tone"`
	LastRunAt       string      `json:"last_run_at,omitempty"`
	Latest          *DiagResult `json:"latest,omitempty"`
	CreatedAt       string      `json:"created_at"`
	UpdatedAt       string      `json:"updated_at"`
}

type DiagTaskListView struct {
	Items           []DiagTask `json:"items"`
	KindOptions     []Option   `json:"kind_options"`
	IPFamilyOptions []Option   `json:"ip_family_options"`
}

type CreateDiagTaskInput struct {
	Name          string     `json:"name"`
	AgentID       int64      `json:"agent_id"`
	TargetAgentID int64      `json:"target_agent_id"`
	Kind          string     `json:"kind"`
	Target        string     `json:"target"`
	Params        DiagParams `json:"params"`
	IntervalSec   int        `json:"interval_sec"`
}

type UpdateDiagTaskInput struct {
	Name        *string     `json:"name"`
	Target      *string     `json:"target"`
	Params      *DiagParams `json:"params"`
	IntervalSec *int        `json:"interval_sec"`
	Enabled     *bool       `json:"enabled"`
}

type PublicDiagTask struct {
	ID              int64          `json:"id"`
	Name            string         `json:"name"`
	AgentName       string         `json:"agent_name"`
	TargetAgentName string         `json:"target_agent_name,omitempty"`
	Kind            string         `json:"kind"`
	KindLabel       string         `json:"kind_label"`
	Target          string         `json:"target"`
	IntervalSec     int            `json:"interval_sec"`
	LastRunAt       string         `json:"last_run_at,omitempty"`
	Runs24h         int            `json:"runs_24h"`
	SuccessRate24h  float64        `json:"success_rate_24h"`
	AvgLatencyMS    float64        `json:"avg_latency_ms"`
	LatestSuccess   *bool          `json:"latest_success,omitempty"`
	LatestErrorKind string         `json:"latest_error_kind,omitempty"`
	LatestSummary   map[string]any `json:"latest_summary,omitempty"`
}

type PublicDiagTaskListView struct {
	Items []PublicDiagTask `json:"items"`
}

type PublicDiagTaskHistory struct {
	Task       PublicDiagTask        `json:"task"`
	From       int64                 `json:"from"`
	To         int64                 `json:"to"`
	StepSec    int                   `json:"step_sec"`
	ActiveDays []string              `json:"active_days,omitempty"`
	Series     []metrics.DiagBucket  `json:"series"`
	Scatter    []metrics.DiagScatter `json:"scatter"`
	Latest     *DiagResult           `json:"latest,omitempty"`
}

func normalizeDiagKind(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DiagHTTP:
		return DiagHTTP, true
	case DiagDNS:
		return DiagDNS, true
	case DiagDoT:
		return DiagDoT, true
	case DiagDoH:
		return DiagDoH, true
	case DiagPMTU:
		return DiagPMTU, true
	case DiagPing:
		return DiagPing, true
	case DiagTrace:
		return DiagTrace, true
	default:
		return "", false
	}
}

func (s *Service) CreateDiagTask(ctx context.Context, in CreateDiagTaskInput) (DiagTask, error) {
	name := strings.TrimSpace(in.Name)
	kind, ok := normalizeDiagKind(in.Kind)
	if !ok || in.AgentID <= 0 {
		return DiagTask{}, ErrBadInput
	}
	if _, err := s.GetNode(ctx, in.AgentID); err != nil {
		return DiagTask{}, err
	}
	target := strings.TrimSpace(in.Target)
	if in.TargetAgentID > 0 {
		if in.TargetAgentID == in.AgentID {
			return DiagTask{}, ErrBadInput
		}
		tnode, err := s.GetNode(ctx, in.TargetAgentID)
		if err != nil {
			return DiagTask{}, err
		}
		if target == "" {
			target = tnode.Name
		}
	}
	if target == "" && kind != DiagDoT && kind != DiagDoH {
		return DiagTask{}, ErrBadInput
	}
	if name == "" {
		name = diagKindLabel(kind) + " · " + target
	}
	interval := in.IntervalSec
	if interval < 30 {
		interval = 300
	}
	if interval > 86400 {
		interval = 86400
	}
	paramsBytes, _ := json.Marshal(in.Params)
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_diag_tasks (name, agent_id, target_agent_id, kind, target, params_json, interval_sec, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, name, in.AgentID, in.TargetAgentID, kind, target, string(paramsBytes), interval, now, now)
	if err != nil {
		return DiagTask{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetDiagTask(ctx, id)
}

func (s *Service) GetDiagTask(ctx context.Context, id int64) (DiagTask, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.agent_id, a.name, t.target_agent_id, COALESCE(b.name, ''),
		       t.kind, t.target, t.params_json, t.interval_sec, t.enabled, t.last_run_at, t.created_at, t.updated_at
		FROM agent_diag_tasks t
		JOIN agent_nodes a ON a.id = t.agent_id
		LEFT JOIN agent_nodes b ON b.id = t.target_agent_id
		WHERE t.id = ?
	`, id)
	return scanDiagTask(row)
}

func (s *Service) ListDiagTasks(ctx context.Context) (DiagTaskListView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.name, t.agent_id, a.name, t.target_agent_id, COALESCE(b.name, ''),
		       t.kind, t.target, t.params_json, t.interval_sec, t.enabled, t.last_run_at, t.created_at, t.updated_at
		FROM agent_diag_tasks t
		JOIN agent_nodes a ON a.id = t.agent_id
		LEFT JOIN agent_nodes b ON b.id = t.target_agent_id
		ORDER BY t.id DESC
	`)
	if err != nil {
		return DiagTaskListView{}, err
	}
	defer rows.Close()
	items := []DiagTask{}
	for rows.Next() {
		item, err := scanDiagTask(rows)
		if err != nil {
			return DiagTaskListView{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return DiagTaskListView{}, err
	}
	for i := range items {
		if lat, err := s.latestDiagResultForTask(ctx, items[i].ID); err == nil && lat != nil {
			items[i].Latest = lat
		}
	}
	return DiagTaskListView{
		Items:           items,
		KindOptions:     DiagKindOptions(),
		IPFamilyOptions: IPFamilyOptions(),
	}, nil
}

func (s *Service) UpdateDiagTask(ctx context.Context, id int64, in UpdateDiagTaskInput) (DiagTask, error) {
	cur, err := s.GetDiagTask(ctx, id)
	if err != nil {
		return DiagTask{}, err
	}
	name := cur.Name
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = strings.TrimSpace(*in.Name)
	}
	target := cur.Target
	if in.Target != nil && strings.TrimSpace(*in.Target) != "" {
		target = strings.TrimSpace(*in.Target)
	}
	params := cur.Params
	if in.Params != nil {
		params = *in.Params
	}
	interval := cur.IntervalSec
	if in.IntervalSec != nil && *in.IntervalSec >= 30 && *in.IntervalSec <= 86400 {
		interval = *in.IntervalSec
	}
	enabled := cur.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	enInt := 0
	if enabled {
		enInt = 1
	}
	paramsBytes, _ := json.Marshal(params)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, `
		UPDATE agent_diag_tasks SET name = ?, target = ?, params_json = ?, interval_sec = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`, name, target, string(paramsBytes), interval, enInt, now, id)
	if err != nil {
		return DiagTask{}, err
	}
	return s.GetDiagTask(ctx, id)
}

func (s *Service) DeleteDiagTask(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_diag_tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return ErrDiagTaskNotFound
	}
	return nil
}

func (s *Service) dueDiagIDs(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM agent_diag_tasks
 WHERE enabled = 1 AND COALESCE(unixepoch(last_run_at),0) + interval_sec <= ?
 ORDER BY COALESCE(unixepoch(last_run_at),0) + interval_sec, id LIMIT ?`, now.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) TouchDiagTaskRun(ctx context.Context, id int64, now time.Time) {
	ts := now.UTC().Format(time.RFC3339)
	_, _ = s.db.ExecContext(ctx, `UPDATE agent_diag_tasks SET last_run_at = ?, updated_at = ? WHERE id = ?`, ts, ts, id)
}

func (s *Service) RecordDiagResult(ctx context.Context, agentID int64, res DiagResult) (DiagResult, error) {
	agentName := res.AgentName
	if agentName == "" && agentID > 0 {
		if n, err := s.GetNode(ctx, agentID); err == nil {
			agentName = n.Name
		}
	}
	detail := map[string]any{}
	if res.HTTP != nil {
		detail["http"] = res.HTTP
	}
	if res.DNS != nil {
		detail["dns"] = res.DNS
	}
	if res.PMTU != nil {
		detail["pmtu"] = res.PMTU
	}
	if res.Ping != nil {
		detail["ping"] = res.Ping
	}
	if res.Trace != nil {
		detail["trace"] = res.Trace
	}
	detailJSON, _ := json.Marshal(detail)
	okInt := 0
	if res.Success {
		okInt = 1
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	r, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_diag_results (
			request_id, task_id, agent_id, agent_name, kind, target, target_ip, ip_family,
			success, error_kind, error, latency_ms, total_ms, detail_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, res.RequestID, res.TaskID, agentID, agentName, res.Kind, res.Target, res.TargetIP, res.IPFamily,
		okInt, res.ErrorKind, res.Error, res.LatencyMS, res.TotalMS, string(detailJSON), nowStr)
	if err != nil {
		return res, err
	}
	res.ID, _ = r.LastInsertId()
	res.AgentID = agentID
	res.AgentName = agentName
	res.KindLabel = diagKindLabel(res.Kind)
	res.CreatedAt = nowStr

	if res.TaskID > 0 && s.metrics != nil {
		sample := metrics.DiagSample{
			TaskID:    res.TaskID,
			Kind:      res.Kind,
			IPFamily:  res.IPFamily,
			Success:   res.Success,
			ErrorKind: res.ErrorKind,
			LatencyMS: res.LatencyMS,
			TotalMS:   res.TotalMS,
			TS:        now.Unix(),
		}
		if res.PMTU != nil {
			if v, ok := res.PMTU["pmtu_bytes"].(float64); ok {
				sample.PMTUBytes = int(v)
			}
			if v, ok := res.PMTU["quic_1200_ok"].(bool); ok {
				sample.QUIC1200OK = v
			}
		}
		if res.Ping != nil {
			if v, ok := res.Ping["loss_rate"].(float64); ok {
				sample.LossRate = v
			}
		}
		if res.Trace != nil {
			if v, ok := res.Trace["total_hops"].(float64); ok {
				sample.Hops = int(v)
			}
			if v, ok := res.Trace["reached"].(bool); ok {
				sample.Reached = v
			}
		}
		_ = s.metrics.RecordDiag(ctx, sample)
	}
	return res, nil
}

func (s *Service) ListDiagResults(ctx context.Context, taskID, agentID int64, kind string, limit int) ([]DiagResult, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	where := []string{"1=1"}
	args := []any{}
	if taskID > 0 {
		where = append(where, "task_id = ?")
		args = append(args, taskID)
	}
	if agentID > 0 {
		where = append(where, "agent_id = ?")
		args = append(args, agentID)
	}
	if k := strings.ToLower(strings.TrimSpace(kind)); k != "" {
		where = append(where, "kind = ?")
		args = append(args, k)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, request_id, task_id, agent_id, agent_name, kind, target, target_ip, ip_family,
		       success, error_kind, error, latency_ms, total_ms, detail_json, created_at
		FROM agent_diag_results
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY id DESC LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []DiagResult{}
	for rows.Next() {
		item, err := scanDiagResult(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) latestDiagResultForTask(ctx context.Context, taskID int64) (*DiagResult, error) {
	list, err := s.ListDiagResults(ctx, taskID, 0, "", 1)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func summarizeDiagForPublic(res *DiagResult) map[string]any {
	if res == nil {
		return nil
	}
	out := map[string]any{
		"latency_ms": res.LatencyMS,
		"total_ms":   res.TotalMS,
		"ip_family":  res.IPFamily,
	}
	switch res.Kind {
	case DiagHTTP:
		if res.HTTP != nil {
			out["http_status"] = res.HTTP["http_status"]
			out["alpn"] = res.HTTP["alpn"]
			out["tls_version"] = res.HTTP["tls_version"]
			out["h3_advertised"] = res.HTTP["h3_advertised"]
			out["ttfb_ms"] = res.HTTP["ttfb_ms"]
			out["cert_days_left"] = res.HTTP["cert_days_left"]
		}
	case DiagDNS, DiagDoT, DiagDoH:
		if res.DNS != nil {
			out["rcode_label"] = res.DNS["rcode_label"]
			out["transport"] = res.DNS["transport"]
			out["record_type"] = res.DNS["record_type"]
			out["alpn"] = res.DNS["alpn"]
			out["tls_version"] = res.DNS["tls_version"]
			if ans, ok := res.DNS["answers"].([]any); ok {
				out["answer_count"] = len(ans)
			}
		}
	case DiagPMTU:
		if res.PMTU != nil {
			out["pmtu_bytes"] = res.PMTU["pmtu_bytes"]
			out["quic_1200_ok"] = res.PMTU["quic_1200_ok"]
			out["quic_1280_ok"] = res.PMTU["quic_1280_ok"]
			out["quic_1452_ok"] = res.PMTU["quic_1452_ok"]
			out["blackhole_detected"] = res.PMTU["blackhole_detected"]
			out["method"] = res.PMTU["method"]
		}
	case DiagPing:
		if res.Ping != nil {
			out["mode_used"] = res.Ping["mode_used"]
			out["loss_rate"] = res.Ping["loss_rate"]
			out["min_ms"] = res.Ping["min_ms"]
			out["avg_ms"] = res.Ping["avg_ms"]
			out["p95_ms"] = res.Ping["p95_ms"]
			out["jitter_ms"] = res.Ping["jitter_ms"]
		}
	case DiagTrace:
		if res.Trace != nil {
			out["reached"] = res.Trace["reached"]
			out["total_hops"] = res.Trace["total_hops"]
			out["protocol_used"] = res.Trace["protocol_used"]
		}
	}
	return out
}

func (s *Service) buildPublicDiagTask(ctx context.Context, t DiagTask) PublicDiagTask {
	pt := PublicDiagTask{
		ID:              t.ID,
		Name:            t.Name,
		AgentName:       t.AgentName,
		TargetAgentName: t.TargetAgentName,
		Kind:            t.Kind,
		KindLabel:       t.KindLabel,
		Target:          t.Target,
		IntervalSec:     t.IntervalSec,
		LastRunAt:       t.LastRunAt,
	}
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	var runs, okRuns int
	var latSum float64
	_ = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END), COALESCE(SUM(CASE WHEN success = 1 THEN latency_ms ELSE 0 END), 0)
		FROM agent_diag_results WHERE task_id = ? AND created_at >= ?
	`, t.ID, cutoff).Scan(&runs, &okRuns, &latSum)
	pt.Runs24h = runs
	if runs > 0 {
		pt.SuccessRate24h = round2(float64(okRuns) * 100.0 / float64(runs))
	}
	if okRuns > 0 {
		pt.AvgLatencyMS = round2(latSum / float64(okRuns))
	}
	if t.Latest != nil {
		ok := t.Latest.Success
		pt.LatestSuccess = &ok
		pt.LatestErrorKind = t.Latest.ErrorKind
		pt.LatestSummary = summarizeDiagForPublic(t.Latest)
	}
	return pt
}

func (s *Service) ListPublicDiagTasks(ctx context.Context) (PublicDiagTaskListView, error) {
	view, err := s.ListDiagTasks(ctx)
	if err != nil {
		return PublicDiagTaskListView{}, err
	}
	items := []PublicDiagTask{}
	for _, t := range view.Items {
		if !t.Enabled {
			continue
		}
		items = append(items, s.buildPublicDiagTask(ctx, t))
	}
	return PublicDiagTaskListView{Items: items}, nil
}

func (s *Service) GetPublicDiagTaskHistory(ctx context.Context, id int64, fromTS, toTS int64, days int) (PublicDiagTaskHistory, error) {
	t, err := s.GetDiagTask(ctx, id)
	if err != nil {
		return PublicDiagTaskHistory{}, err
	}
	if !t.Enabled {
		return PublicDiagTaskHistory{}, ErrDiagTaskNotFound
	}
	if lat, err := s.latestDiagResultForTask(ctx, t.ID); err == nil && lat != nil {
		t.Latest = lat
	}
	defaultSec := int64(days) * 86400
	if defaultSec <= 0 {
		defaultSec = 24 * metrics.HourSeconds
	}
	from, to := metrics.ClampExactRange(fromTS, toTS, defaultSec)
	var series []metrics.DiagBucket
	var scatter []metrics.DiagScatter
	var activeDays []string
	stepSec := metrics.HourSeconds
	if s.metrics != nil {
		series, scatter, stepSec, _ = s.metrics.QueryDiagHistoryAdaptive(ctx, t.ID, from, to)
		activeDays, _ = s.metrics.QueryDiagActiveDays(ctx, t.ID)
	}
	if series == nil {
		series = []metrics.DiagBucket{}
	}
	if scatter == nil {
		scatter = []metrics.DiagScatter{}
	}
	if activeDays == nil {
		activeDays = []string{}
	}
	return PublicDiagTaskHistory{
		Task:       s.buildPublicDiagTask(ctx, t),
		From:       from,
		To:         to,
		StepSec:    stepSec,
		ActiveDays: activeDays,
		Series:     series,
		Scatter:    scatter,
		Latest:     t.Latest,
	}, nil
}

type diagScanner interface {
	Scan(dest ...any) error
}

func scanDiagTask(row diagScanner) (DiagTask, error) {
	var t DiagTask
	var paramsJSON string
	var enabled int
	if err := row.Scan(
		&t.ID, &t.Name, &t.AgentID, &t.AgentName, &t.TargetAgentID, &t.TargetAgentName,
		&t.Kind, &t.Target, &paramsJSON, &t.IntervalSec, &enabled, &t.LastRunAt, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DiagTask{}, ErrDiagTaskNotFound
		}
		return DiagTask{}, err
	}
	_ = json.Unmarshal([]byte(paramsJSON), &t.Params)
	t.KindLabel = diagKindLabel(t.Kind)
	t.Enabled = enabled != 0
	if t.Enabled {
		t.Status = TaskEnabled
		t.StatusLabel = "已启用"
		t.StatusTone = "success"
	} else {
		t.Status = TaskPaused
		t.StatusLabel = "已暂停"
		t.StatusTone = "neutral"
	}
	return t, nil
}

func scanDiagResult(row diagScanner) (DiagResult, error) {
	var r DiagResult
	var okInt int
	var detailJSON string
	if err := row.Scan(
		&r.ID, &r.RequestID, &r.TaskID, &r.AgentID, &r.AgentName,
		&r.Kind, &r.Target, &r.TargetIP, &r.IPFamily,
		&okInt, &r.ErrorKind, &r.Error, &r.LatencyMS, &r.TotalMS, &detailJSON, &r.CreatedAt,
	); err != nil {
		return DiagResult{}, err
	}
	r.Success = okInt != 0
	r.KindLabel = diagKindLabel(r.Kind)
	r.CollectedAt = r.CreatedAt
	var detail map[string]map[string]any
	if err := json.Unmarshal([]byte(detailJSON), &detail); err == nil {
		r.HTTP = detail["http"]
		r.DNS = detail["dns"]
		r.PMTU = detail["pmtu"]
		r.Ping = detail["ping"]
		r.Trace = detail["trace"]
	}
	return r, nil
}
