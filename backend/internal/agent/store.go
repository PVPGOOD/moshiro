package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const Schema = `
CREATE TABLE IF NOT EXISTS agent_nodes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	region TEXT NOT NULL DEFAULT '',
	probe_host TEXT NOT NULL DEFAULT '',
	probe_port INTEGER NOT NULL DEFAULT 19400,
	protocols_json TEXT NOT NULL DEFAULT '["tcp","quic"]',
	heartbeat_sec INTEGER NOT NULL DEFAULT 15,
	max_bandwidth_mb INTEGER NOT NULL DEFAULT 100,
	max_concurrency INTEGER NOT NULL DEFAULT 2,
	paused INTEGER NOT NULL DEFAULT 0,
	disabled INTEGER NOT NULL DEFAULT 0,
	enroll_token_hash TEXT NOT NULL DEFAULT '',
	enroll_token_prefix TEXT NOT NULL DEFAULT '',
	enroll_expires_at TEXT NOT NULL DEFAULT '',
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
	protocol TEXT NOT NULL DEFAULT 'both',
	bidirectional INTEGER NOT NULL DEFAULT 1,
	interval_sec INTEGER NOT NULL DEFAULT 300,
	duration_sec INTEGER NOT NULL DEFAULT 10,
	max_bytes_mb INTEGER NOT NULL DEFAULT 64,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_run_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_pair ON agent_tasks(source_agent_id, target_agent_id);
`

const (
	tokenTTL         = 15 * time.Minute
	offlineThreshold = 45 * time.Second
)

var (
	ErrNotFound     = errors.New("agent not found")
	ErrTaskNotFound = errors.New("agent task not found")
	ErrBadInput     = errors.New("invalid agent input")
	ErrConflict     = errors.New("agent name already exists")
	ErrInvalidToken = errors.New("invalid or expired enrollment token")
	ErrUnauthorized = errors.New("invalid agent credential")
	ErrDisabled     = errors.New("agent is disabled")
)

type Service struct {
	db *sql.DB
}

func New(db *sql.DB) *Service {
	return &Service{db: db}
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

func sanitizeProtocols(input []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, 2)
	for _, raw := range input {
		p := strings.ToLower(strings.TrimSpace(raw))
		if (p == ProtocolTCP || p == ProtocolQUIC) && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{ProtocolTCP, ProtocolQUIC}
	}
	return out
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

func computeNodeState(n *Node, enrolled bool, now time.Time) {
	n.Enrolled = enrolled
	switch {
	case n.Disabled:
		n.State = StateDisabled
	case !enrolled:
		n.State = StatePending
	case n.WorkState == WorkUpdating:
		n.State = StateUpdating
	case n.LastHeartbeatAt == "":
		n.State = StateOffline
	default:
		t, err := time.Parse(time.RFC3339, n.LastHeartbeatAt)
		if err != nil || now.Sub(t) > offlineThreshold {
			n.State = StateOffline
		} else if n.LastError != "" {
			n.State = StateDegraded
		} else {
			n.State = StateOnline
		}
	}
	n.StateLabel, n.StateTone = stateMeta(n.State)
	if n.Paused && n.WorkState == WorkIdle {
		n.WorkState = WorkPaused
	}
	n.WorkStateLabel, n.WorkStateTone = workStateMeta(n.WorkState)
}

func scanNode(scanner interface{ Scan(dest ...any) error }, now time.Time) (Node, error) {
	var n Node
	var protocolsJSON, enrolledAt string
	var paused, disabled int
	err := scanner.Scan(
		&n.ID, &n.Name, &n.Region, &n.ProbeHost, &n.ProbePort, &protocolsJSON,
		&n.HeartbeatSec, &n.MaxBandwidthMB, &n.MaxConcurrency, &paused, &disabled,
		&n.TokenPrefix, &n.TokenExpiresAt, &enrolledAt,
		&n.Version, &n.Commit, &n.BuildTime, &n.GoVersion, &n.RuntimeMode, &n.OS, &n.Arch, &n.WorkState,
		&n.LastHeartbeatAt, &n.LastError, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return Node{}, err
	}
	n.Paused = paused != 0
	n.Disabled = disabled != 0
	_ = json.Unmarshal([]byte(protocolsJSON), &n.Protocols)
	if len(n.Protocols) == 0 {
		n.Protocols = []string{ProtocolTCP, ProtocolQUIC}
	}
	computeNodeState(&n, enrolledAt != "", now)
	return n, nil
}

const selectNodeCols = `
	id, name, region, probe_host, probe_port, protocols_json,
	heartbeat_sec, max_bandwidth_mb, max_concurrency, paused, disabled,
	enroll_token_prefix, enroll_expires_at, enrolled_at,
	version, commit_hash, build_time, go_version, runtime_mode, os, arch, work_state,
	last_heartbeat_at, last_error, created_at, updated_at`

type CreateNodeInput struct {
	Name           string   `json:"name"`
	Region         string   `json:"region"`
	ProbeHost      string   `json:"probe_host"`
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
}

func (s *Service) CreateNode(ctx context.Context, origin string, input CreateNodeInput) (CreatedNode, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 64 {
		return CreatedNode{}, ErrBadInput
	}
	port, hb, bw, conc := clampDefaults(input.ProbePort, input.HeartbeatSec, input.MaxBandwidthMB, input.MaxConcurrency)
	protocols := sanitizeProtocols(input.Protocols)
	protocolsJSON, _ := json.Marshal(protocols)

	tokHex, err := randomHex(12)
	if err != nil {
		return CreatedNode{}, err
	}
	token := "mst_" + tokHex
	tokenHash := hashToken(token)
	tokenPrefix := token[:10]
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expiresAt := now.Add(tokenTTL).Format(time.RFC3339)

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_nodes (
			name, region, probe_host, probe_port, protocols_json,
			heartbeat_sec, max_bandwidth_mb, max_concurrency,
			enroll_token_hash, enroll_token_prefix, enroll_expires_at,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, name, strings.TrimSpace(input.Region), strings.TrimSpace(input.ProbeHost), port, string(protocolsJSON),
		hb, bw, conc, tokenHash, tokenPrefix, expiresAt, nowStr, nowStr)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return CreatedNode{}, ErrConflict
		}
		return CreatedNode{}, err
	}
	id, _ := res.LastInsertId()
	node, err := s.GetNode(ctx, id)
	if err != nil {
		return CreatedNode{}, err
	}
	cmds := BuildInstallCommands(origin, token)
	cmds.ExpiresAt = expiresAt
	return CreatedNode{Node: node, Install: cmds}, nil
}

func (s *Service) GetNode(ctx context.Context, id int64) (Node, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes WHERE id = ?`, id)
	n, err := scanNode(row, time.Now().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	return n, err
}

func (s *Service) ListNodes(ctx context.Context) (NodeListView, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes ORDER BY id DESC`)
	if err != nil {
		return NodeListView{}, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	items := []Node{}
	for rows.Next() {
		n, err := scanNode(rows, now)
		if err != nil {
			return NodeListView{}, err
		}
		items = append(items, n)
	}
	return NodeListView{
		Items:            items,
		StateOptions:     StateOptions(),
		WorkStateOptions: WorkStateOptions(),
		ProtocolOptions:  ProtocolOptions(),
	}, nil
}

func (s *Service) ListPublicNodes(ctx context.Context) (PublicNodeListView, error) {
	view, err := s.ListNodes(ctx)
	if err != nil {
		return PublicNodeListView{}, err
	}
	var sum PublicSummary
	items := make([]PublicNode, 0, len(view.Items))
	for _, n := range view.Items {
		if n.Disabled {
			continue
		}
		sum.Total++
		switch n.State {
		case StateOnline:
			sum.Online++
		case StateDegraded:
			sum.Degraded++
		case StateOffline:
			sum.Offline++
		case StatePending:
			sum.Pending++
		}
		items = append(items, PublicNode{
			Name:            n.Name,
			Region:          n.Region,
			State:           n.State,
			StateLabel:      n.StateLabel,
			StateTone:       n.StateTone,
			WorkState:       n.WorkState,
			WorkStateLabel:  n.WorkStateLabel,
			WorkStateTone:   n.WorkStateTone,
			Protocols:       n.Protocols,
			LastHeartbeatAt: n.LastHeartbeatAt,
		})
	}
	return PublicNodeListView{
		Summary: sum,
		Items:   items,
		StateOptions: []Option{
			{Code: StateOnline, Label: "在线", Tone: "success"},
			{Code: StateDegraded, Label: "异常", Tone: "warning"},
			{Code: StateOffline, Label: "离线", Tone: "danger"},
			{Code: StatePending, Label: "待接入", Tone: "warning"},
		},
	}, nil
}

type UpdateNodeInput struct {
	Name           *string  `json:"name,omitempty"`
	Region         *string  `json:"region,omitempty"`
	ProbeHost      *string  `json:"probe_host,omitempty"`
	ProbePort      *int     `json:"probe_port,omitempty"`
	Protocols      []string `json:"protocols,omitempty"`
	HeartbeatSec   *int     `json:"heartbeat_sec,omitempty"`
	MaxBandwidthMB *int     `json:"max_bandwidth_mb,omitempty"`
	MaxConcurrency *int     `json:"max_concurrency,omitempty"`
	Paused         *bool    `json:"paused,omitempty"`
	Disabled       *bool    `json:"disabled,omitempty"`
}

func (s *Service) UpdateNode(ctx context.Context, id int64, input UpdateNodeInput) (Node, error) {
	cur, err := s.GetNode(ctx, id)
	if err != nil {
		return Node{}, err
	}
	name := cur.Name
	if input.Name != nil {
		name = strings.TrimSpace(*input.Name)
		if name == "" || len(name) > 64 {
			return Node{}, ErrBadInput
		}
	}
	region := cur.Region
	if input.Region != nil {
		region = strings.TrimSpace(*input.Region)
	}
	host := cur.ProbeHost
	if input.ProbeHost != nil {
		host = strings.TrimSpace(*input.ProbeHost)
	}
	port, hb, bw, conc := cur.ProbePort, cur.HeartbeatSec, cur.MaxBandwidthMB, cur.MaxConcurrency
	if input.ProbePort != nil {
		port = *input.ProbePort
	}
	if input.HeartbeatSec != nil {
		hb = *input.HeartbeatSec
	}
	if input.MaxBandwidthMB != nil {
		bw = *input.MaxBandwidthMB
	}
	if input.MaxConcurrency != nil {
		conc = *input.MaxConcurrency
	}
	port, hb, bw, conc = clampDefaults(port, hb, bw, conc)

	protocols := cur.Protocols
	if len(input.Protocols) > 0 {
		protocols = sanitizeProtocols(input.Protocols)
	}
	protocolsJSON, _ := json.Marshal(protocols)

	paused := cur.Paused
	if input.Paused != nil {
		paused = *input.Paused
	}
	disabled := cur.Disabled
	if input.Disabled != nil {
		disabled = *input.Disabled
	}
	pausedInt, disabledInt := 0, 0
	if paused {
		pausedInt = 1
	}
	if disabled {
		disabledInt = 1
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			name = ?, region = ?, probe_host = ?, probe_port = ?, protocols_json = ?,
			heartbeat_sec = ?, max_bandwidth_mb = ?, max_concurrency = ?,
			paused = ?, disabled = ?, updated_at = ?
		WHERE id = ?
	`, name, region, host, port, string(protocolsJSON), hb, bw, conc, pausedInt, disabledInt, nowStr, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Node{}, ErrConflict
		}
		return Node{}, err
	}
	return s.GetNode(ctx, id)
}

func (s *Service) RotateToken(ctx context.Context, origin string, id int64) (CreatedNode, error) {
	if _, err := s.GetNode(ctx, id); err != nil {
		return CreatedNode{}, err
	}
	tokHex, err := randomHex(12)
	if err != nil {
		return CreatedNode{}, err
	}
	token := "mst_" + tokHex
	tokenHash := hashToken(token)
	tokenPrefix := token[:10]
	now := time.Now().UTC()
	expiresAt := now.Add(tokenTTL).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET enroll_token_hash = ?, enroll_token_prefix = ?, enroll_expires_at = ?, updated_at = ?
		WHERE id = ?
	`, tokenHash, tokenPrefix, expiresAt, now.Format(time.RFC3339), id); err != nil {
		return CreatedNode{}, err
	}
	node, err := s.GetNode(ctx, id)
	if err != nil {
		return CreatedNode{}, err
	}
	cmds := BuildInstallCommands(origin, token)
	cmds.ExpiresAt = expiresAt
	return CreatedNode{Node: node, Install: cmds}, nil
}

func (s *Service) DeleteNode(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_nodes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) HasToken(ctx context.Context, token string) (bool, error) {
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, "mst_") || len(trimmed) < 16 {
		return false, nil
	}
	var expiresAt string
	var disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT enroll_expires_at, disabled FROM agent_nodes WHERE enroll_token_hash = ?
	`, hashToken(trimmed)).Scan(&expiresAt, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if disabled != 0 {
		return false, nil
	}
	if t, err := time.Parse(time.RFC3339, expiresAt); err == nil && time.Now().UTC().After(t) {
		return false, nil
	}
	return true, nil
}

type EnrollInput struct {
	Token   string `json:"token"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func (s *Service) Enroll(ctx context.Context, input EnrollInput) (EnrollResult, error) {
	trimmed := strings.TrimSpace(input.Token)
	if !strings.HasPrefix(trimmed, "mst_") || len(trimmed) < 16 {
		return EnrollResult{}, ErrInvalidToken
	}
	wantHash := hashToken(trimmed)
	var id int64
	var name, storedHash, expiresAt, protocolsJSON string
	var port, hb, bw, conc, paused, disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, enroll_token_hash, enroll_expires_at, probe_port, protocols_json,
		       heartbeat_sec, max_bandwidth_mb, max_concurrency, paused, disabled
		FROM agent_nodes WHERE enroll_token_hash = ?
	`, wantHash).Scan(&id, &name, &storedHash, &expiresAt, &port, &protocolsJSON, &hb, &bw, &conc, &paused, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return EnrollResult{}, ErrInvalidToken
	}
	if err != nil {
		return EnrollResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		return EnrollResult{}, ErrInvalidToken
	}
	if disabled != 0 {
		return EnrollResult{}, ErrDisabled
	}
	now := time.Now().UTC()
	if t, err := time.Parse(time.RFC3339, expiresAt); err == nil && now.After(t) {
		return EnrollResult{}, ErrInvalidToken
	}
	credHex, err := randomHex(24)
	if err != nil {
		return EnrollResult{}, err
	}
	cred := "msa_" + credHex
	nowStr := now.Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			enroll_token_hash = '', enroll_token_prefix = '', enroll_expires_at = '',
			cred_hash = ?, enrolled_at = ?, os = ?, arch = ?, version = ?, commit_hash = ?,
			updated_at = ?
		WHERE id = ?
	`, hashToken(cred), nowStr, strings.TrimSpace(input.OS), strings.TrimSpace(input.Arch),
		strings.TrimSpace(input.Version), strings.TrimSpace(input.Commit), nowStr, id); err != nil {
		return EnrollResult{}, err
	}
	var protocols []string
	_ = json.Unmarshal([]byte(protocolsJSON), &protocols)
	if len(protocols) == 0 {
		protocols = []string{ProtocolTCP, ProtocolQUIC}
	}
	return EnrollResult{
		NodeID:         id,
		Name:           name,
		Credential:     cred,
		ProbePort:      port,
		Protocols:      protocols,
		HeartbeatSec:   hb,
		MaxBandwidthMB: bw,
		MaxConcurrency: conc,
		Paused:         paused != 0,
	}, nil
}

func (s *Service) VerifyCredential(ctx context.Context, raw string) (Node, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "msa_") || len(trimmed) < 20 {
		return Node{}, ErrUnauthorized
	}
	wantHash := hashToken(trimmed)
	var id int64
	var storedHash string
	var disabled int
	err := s.db.QueryRowContext(ctx, `SELECT id, cred_hash, disabled FROM agent_nodes WHERE cred_hash = ?`, wantHash).
		Scan(&id, &storedHash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrUnauthorized
	}
	if err != nil {
		return Node{}, err
	}
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		return Node{}, ErrUnauthorized
	}
	if disabled != 0 {
		return Node{}, ErrDisabled
	}
	return s.GetNode(ctx, id)
}

type HelloPayload struct {
	Version     string   `json:"version"`
	Commit      string   `json:"commit"`
	BuildTime   string   `json:"build_time"`
	GoVersion   string   `json:"go_version"`
	RuntimeMode string   `json:"runtime_mode"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	Protocols   []string `json:"protocols"`
	ProbePort   int      `json:"probe_port"`
}

func (s *Service) RecordHello(ctx context.Context, id int64, p HelloPayload) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			version = ?, commit_hash = ?, build_time = ?, go_version = ?, runtime_mode = ?,
			os = ?, arch = ?, last_heartbeat_at = ?, updated_at = ?
		WHERE id = ?
	`, strings.TrimSpace(p.Version), strings.TrimSpace(p.Commit), strings.TrimSpace(p.BuildTime),
		strings.TrimSpace(p.GoVersion), strings.TrimSpace(p.RuntimeMode),
		strings.TrimSpace(p.OS), strings.TrimSpace(p.Arch), nowStr, nowStr, id)
	return err
}

func (s *Service) RecordHeartbeat(ctx context.Context, id int64, workState, lastError string) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	ws := strings.TrimSpace(workState)
	if ws != WorkIdle && ws != WorkProbing && ws != WorkUpdating && ws != WorkPaused {
		ws = WorkIdle
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET work_state = ?, last_heartbeat_at = ?, last_error = ?, updated_at = ?
		WHERE id = ?
	`, ws, nowStr, strings.TrimSpace(lastError), nowStr, id)
	return err
}

// --- Mutual measurement tasks (Agent A <-> Agent B) ---

type CreateTaskInput struct {
	Name          string `json:"name"`
	SourceAgentID int64  `json:"source_agent_id"`
	TargetAgentID int64  `json:"target_agent_id"`
	Protocol      string `json:"protocol"`
	Bidirectional bool   `json:"bidirectional"`
	IntervalSec   int    `json:"interval_sec"`
	DurationSec   int    `json:"duration_sec"`
	MaxBytesMB    int    `json:"max_bytes_mb"`
}

func sanitizeTaskParams(proto string, interval, duration, maxBytes int) (string, int, int, int) {
	p := strings.ToLower(strings.TrimSpace(proto))
	if p != ProtocolTCP && p != ProtocolQUIC && p != ProtocolBoth {
		p = ProtocolBoth
	}
	if interval < 0 {
		interval = 300
	} else if interval > 0 && interval < 30 {
		interval = 30
	}
	if duration <= 0 {
		duration = 10
	} else if duration > 120 {
		duration = 120
	}
	if maxBytes <= 0 {
		maxBytes = 64
	} else if maxBytes > 2048 {
		maxBytes = 2048
	}
	return p, interval, duration, maxBytes
}

func (s *Service) CreateTask(ctx context.Context, input CreateTaskInput) (Task, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 80 {
		return Task{}, ErrBadInput
	}
	if input.SourceAgentID <= 0 || input.TargetAgentID <= 0 || input.SourceAgentID == input.TargetAgentID {
		return Task{}, ErrBadInput
	}
	if _, err := s.GetNode(ctx, input.SourceAgentID); err != nil {
		return Task{}, err
	}
	if _, err := s.GetNode(ctx, input.TargetAgentID); err != nil {
		return Task{}, err
	}
	proto, interval, duration, maxBytes := sanitizeTaskParams(input.Protocol, input.IntervalSec, input.DurationSec, input.MaxBytesMB)
	bidir := 0
	if input.Bidirectional {
		bidir = 1
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_tasks (
			name, source_agent_id, target_agent_id, protocol, bidirectional,
			interval_sec, duration_sec, max_bytes_mb, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, name, input.SourceAgentID, input.TargetAgentID, proto, bidir, interval, duration, maxBytes, nowStr, nowStr)
	if err != nil {
		return Task{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetTask(ctx, id)
}

func scanTask(scanner interface{ Scan(dest ...any) error }) (Task, error) {
	var t Task
	var bidir, enabled int
	err := scanner.Scan(
		&t.ID, &t.Name, &t.SourceAgentID, &t.SourceAgentName,
		&t.TargetAgentID, &t.TargetAgentName, &t.Protocol, &bidir,
		&t.IntervalSec, &t.DurationSec, &t.MaxBytesMB, &enabled,
		&t.LastRunAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return Task{}, err
	}
	t.Bidirectional = bidir != 0
	t.Enabled = enabled != 0
	t.ProtocolLabel = protocolLabel(t.Protocol)
	if t.Enabled {
		t.Status = TaskEnabled
		t.StatusLabel = "运行中"
		t.StatusTone = "success"
	} else {
		t.Status = TaskPaused
		t.StatusLabel = "已暂停"
		t.StatusTone = "neutral"
	}
	return t, nil
}

const selectTaskQuery = `
	SELECT t.id, t.name, t.source_agent_id, s.name,
	       t.target_agent_id, d.name, t.protocol, t.bidirectional,
	       t.interval_sec, t.duration_sec, t.max_bytes_mb, t.enabled,
	       t.last_run_at, t.created_at, t.updated_at
	FROM agent_tasks t
	JOIN agent_nodes s ON s.id = t.source_agent_id
	JOIN agent_nodes d ON d.id = t.target_agent_id`

func (s *Service) GetTask(ctx context.Context, id int64) (Task, error) {
	row := s.db.QueryRowContext(ctx, selectTaskQuery+` WHERE t.id = ?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	return t, err
}

func (s *Service) ListTasks(ctx context.Context) (TaskListView, error) {
	rows, err := s.db.QueryContext(ctx, selectTaskQuery+` ORDER BY t.id DESC`)
	if err != nil {
		return TaskListView{}, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return TaskListView{}, err
		}
		items = append(items, t)
	}
	return TaskListView{
		Items:           items,
		ProtocolOptions: ProtocolOptions(),
	}, nil
}

type UpdateTaskInput struct {
	Name          *string `json:"name,omitempty"`
	Protocol      *string `json:"protocol,omitempty"`
	Bidirectional *bool   `json:"bidirectional,omitempty"`
	IntervalSec   *int    `json:"interval_sec,omitempty"`
	DurationSec   *int    `json:"duration_sec,omitempty"`
	MaxBytesMB    *int    `json:"max_bytes_mb,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
}

func (s *Service) UpdateTask(ctx context.Context, id int64, input UpdateTaskInput) (Task, error) {
	cur, err := s.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	name := cur.Name
	if input.Name != nil {
		name = strings.TrimSpace(*input.Name)
		if name == "" || len(name) > 80 {
			return Task{}, ErrBadInput
		}
	}
	proto, interval, duration, maxBytes := cur.Protocol, cur.IntervalSec, cur.DurationSec, cur.MaxBytesMB
	if input.Protocol != nil {
		proto = *input.Protocol
	}
	if input.IntervalSec != nil {
		interval = *input.IntervalSec
	}
	if input.DurationSec != nil {
		duration = *input.DurationSec
	}
	if input.MaxBytesMB != nil {
		maxBytes = *input.MaxBytesMB
	}
	proto, interval, duration, maxBytes = sanitizeTaskParams(proto, interval, duration, maxBytes)
	bidir := cur.Bidirectional
	if input.Bidirectional != nil {
		bidir = *input.Bidirectional
	}
	enabled := cur.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	bidirInt, enabledInt := 0, 0
	if bidir {
		bidirInt = 1
	}
	if enabled {
		enabledInt = 1
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_tasks SET
			name = ?, protocol = ?, bidirectional = ?,
			interval_sec = ?, duration_sec = ?, max_bytes_mb = ?,
			enabled = ?, updated_at = ?
		WHERE id = ?
	`, name, proto, bidirInt, interval, duration, maxBytes, enabledInt, nowStr, id); err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, id)
}

func (s *Service) DeleteTask(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrTaskNotFound
	}
	return nil
}
