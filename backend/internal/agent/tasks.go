package agent

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// --- Dual-track mutual measurement tasks (Agent A <-> Agent B) ---

type CreateTaskInput struct {
	Name              string   `json:"name"`
	SourceAgentID     int64    `json:"source_agent_id"`
	TargetAgentID     int64    `json:"target_agent_id"`
	Protocol          string   `json:"protocol"`
	Protocols         []string `json:"protocols,omitempty"`
	TCPEnabled        *bool    `json:"tcp_enabled,omitempty"`
	TLSEnabled        *bool    `json:"tls_enabled,omitempty"`
	QUICEnabled       *bool    `json:"quic_enabled,omitempty"`
	IPFamily          string   `json:"ip_family"`
	Bidirectional     bool     `json:"bidirectional"`
	LightEnabled      *bool    `json:"light_enabled,omitempty"`
	LightIntervalSec  int      `json:"light_interval_sec"`
	LightPayloadBytes int      `json:"light_payload_bytes"`
	BulkEnabled       *bool    `json:"bulk_enabled,omitempty"`
	IntervalSec       int      `json:"interval_sec"`
	DurationSec       int      `json:"duration_sec"`
	MaxBytesMB        int      `json:"max_bytes_mb"`
}

func protocolFlagsFromCode(code string) (hasTCP, hasTLS, hasQUIC bool) {
	for _, p := range TaskProtocols(code) {
		switch p {
		case ProtocolTCP:
			hasTCP = true
		case ProtocolTLS:
			hasTLS = true
		case ProtocolQUIC:
			hasQUIC = true
		}
	}
	return
}

func applyProtocolMutation(
	baseCode string,
	protocol *string,
	protocols []string,
	enableProtos []string,
	disableProtos []string,
	tcpEnabled, tlsEnabled, quicEnabled *bool,
) (string, error) {
	hasTCP, hasTLS, hasQUIC := protocolFlagsFromCode(baseCode)
	if protocol != nil && strings.TrimSpace(*protocol) != "" {
		parsed, ok := ParseTaskProtocolInput(*protocol)
		if !ok {
			return "", ErrBadInput
		}
		hasTCP, hasTLS, hasQUIC = protocolFlagsFromCode(parsed)
	}
	if protocols != nil {
		parsed, ok := EncodeTaskProtocols(protocols)
		if !ok {
			return "", ErrBadInput
		}
		hasTCP, hasTLS, hasQUIC = protocolFlagsFromCode(parsed)
	}
	for _, raw := range enableProtos {
		parsed, ok := ParseTaskProtocolInput(raw)
		if !ok {
			return "", ErrBadInput
		}
		t, l, q := protocolFlagsFromCode(parsed)
		hasTCP = hasTCP || t
		hasTLS = hasTLS || l
		hasQUIC = hasQUIC || q
	}
	for _, raw := range disableProtos {
		parsed, ok := ParseTaskProtocolInput(raw)
		if !ok {
			return "", ErrBadInput
		}
		t, l, q := protocolFlagsFromCode(parsed)
		if t {
			hasTCP = false
		}
		if l {
			hasTLS = false
		}
		if q {
			hasQUIC = false
		}
	}
	if tcpEnabled != nil {
		hasTCP = *tcpEnabled
	}
	if tlsEnabled != nil {
		hasTLS = *tlsEnabled
	}
	if quicEnabled != nil {
		hasQUIC = *quicEnabled
	}
	encoded, ok := encodeProtocolFlags(hasTCP, hasTLS, hasQUIC)
	if !ok {
		return "", ErrBadInput
	}
	return encoded, nil
}

func sanitizeTaskParams(proto string, lightInterval, lightBytes, bulkInterval, duration, maxBytes int) (string, int, int, int, int, int) {
	p := ProtocolTCPQUIC
	if strings.TrimSpace(proto) != "" {
		if parsed, ok := ParseTaskProtocolInput(proto); ok {
			p = parsed
		}
	}
	if lightInterval < 1 {
		lightInterval = 1
	} else if lightInterval > 60 {
		lightInterval = 60
	}
	if lightBytes < 32 {
		lightBytes = 64
	} else if lightBytes > 1200 {
		lightBytes = 1200
	}
	if bulkInterval < 0 {
		bulkInterval = 1800
	} else if bulkInterval > 0 && bulkInterval < 60 {
		bulkInterval = 60
	}
	if duration <= 0 {
		duration = 8
	} else if duration > 120 {
		duration = 120
	}
	if maxBytes <= 0 {
		maxBytes = 16
	} else if maxBytes > 2048 {
		maxBytes = 2048
	}
	return p, lightInterval, lightBytes, bulkInterval, duration, maxBytes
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
	lightEnabled := true
	if input.LightEnabled != nil {
		lightEnabled = *input.LightEnabled
	}
	bulkEnabled := true
	if input.BulkEnabled != nil {
		bulkEnabled = *input.BulkEnabled
	}
	var protoPtr *string
	if strings.TrimSpace(input.Protocol) != "" {
		p := input.Protocol
		protoPtr = &p
	}
	resolvedProto, err := applyProtocolMutation(
		ProtocolTCPQUIC,
		protoPtr,
		input.Protocols,
		nil,
		nil,
		input.TCPEnabled,
		input.TLSEnabled,
		input.QUICEnabled,
	)
	if err != nil {
		return Task{}, err
	}
	proto, lightInt, lightBytes, bulkInt, duration, maxBytes := sanitizeTaskParams(
		resolvedProto, input.LightIntervalSec, input.LightPayloadBytes,
		input.IntervalSec, input.DurationSec, input.MaxBytesMB,
	)
	ipFam := sanitizeIPFamily(input.IPFamily)
	tokHex, err := randomHex(16)
	if err != nil {
		return Task{}, err
	}
	taskToken := "ptk_" + tokHex
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_tasks (
			name, source_agent_id, target_agent_id, protocol, ip_family, bidirectional,
			light_enabled, light_interval_sec, light_payload_bytes, bulk_enabled,
			interval_sec, duration_sec, max_bytes_mb, task_token, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, name, input.SourceAgentID, input.TargetAgentID, proto, ipFam, boolToInt(input.Bidirectional),
		boolToInt(lightEnabled), lightInt, lightBytes, boolToInt(bulkEnabled),
		bulkInt, duration, maxBytes, taskToken, nowStr, nowStr)
	if err != nil {
		return Task{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetTask(ctx, id)
}

func scanTask(scanner interface{ Scan(dest ...any) error }) (Task, error) {
	var t Task
	var bidir, lightEn, bulkEn, enabled int
	err := scanner.Scan(
		&t.ID, &t.Name, &t.SourceAgentID, &t.SourceAgentName,
		&t.TargetAgentID, &t.TargetAgentName, &t.Protocol, &t.IPFamily, &bidir,
		&lightEn, &t.LightIntervalSec, &t.LightPayloadBytes, &bulkEn,
		&t.IntervalSec, &t.DurationSec, &t.MaxBytesMB, &t.TaskToken, &enabled,
		&t.LastRunAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return Task{}, err
	}
	t.Protocol, t.LightIntervalSec, t.LightPayloadBytes, t.IntervalSec, t.DurationSec, t.MaxBytesMB = sanitizeTaskParams(
		t.Protocol, t.LightIntervalSec, t.LightPayloadBytes, t.IntervalSec, t.DurationSec, t.MaxBytesMB,
	)
	t.IPFamily = sanitizeIPFamily(t.IPFamily)
	t.Bidirectional = bidir != 0
	t.LightEnabled = lightEn != 0
	t.BulkEnabled = bulkEn != 0
	t.Enabled = enabled != 0
	t.ProtocolLabel = protocolLabel(t.Protocol)
	t.Protocols = TaskProtocols(t.Protocol)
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
	       t.target_agent_id, d.name, t.protocol, t.ip_family, t.bidirectional,
	       t.light_enabled, t.light_interval_sec, t.light_payload_bytes, t.bulk_enabled,
	       t.interval_sec, t.duration_sec, t.max_bytes_mb, t.task_token, t.enabled,
	       t.last_run_at, t.created_at, t.updated_at
	FROM agent_tasks t
	JOIN agent_nodes s ON s.id = t.source_agent_id
	JOIN agent_nodes d ON d.id = t.target_agent_id`

func (s *Service) ensureTaskToken(ctx context.Context, t *Task) {
	if t.TaskToken != "" || t.ID <= 0 {
		return
	}
	if h, err := randomHex(16); err == nil {
		tok := "ptk_" + h
		if _, err := s.db.ExecContext(ctx, `UPDATE agent_tasks SET task_token = ? WHERE id = ? AND task_token = ''`, tok, t.ID); err == nil {
			t.TaskToken = tok
		}
	}
}

func (s *Service) GetTask(ctx context.Context, id int64) (Task, error) {
	row := s.db.QueryRowContext(ctx, selectTaskQuery+` WHERE t.id = ?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	if err == nil {
		s.ensureTaskToken(ctx, &t)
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
	for i := range items {
		s.ensureTaskToken(ctx, &items[i])
	}
	return TaskListView{
		Items:           items,
		ProtocolOptions: ProtocolOptions(),
		IPFamilyOptions: IPFamilyOptions(),
	}, nil
}

func (s *Service) MarkTaskRun(ctx context.Context, id int64) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `UPDATE agent_tasks SET last_run_at = ?, updated_at = ? WHERE id = ?`, nowStr, nowStr, id)
	return err
}

type UpdateTaskInput struct {
	Name              *string  `json:"name,omitempty"`
	Protocol          *string  `json:"protocol,omitempty"`
	Protocols         []string `json:"protocols,omitempty"`
	EnableProtocols   []string `json:"enable_protocols,omitempty"`
	DisableProtocols  []string `json:"disable_protocols,omitempty"`
	TCPEnabled        *bool    `json:"tcp_enabled,omitempty"`
	TLSEnabled        *bool    `json:"tls_enabled,omitempty"`
	QUICEnabled       *bool    `json:"quic_enabled,omitempty"`
	IPFamily          *string  `json:"ip_family,omitempty"`
	Bidirectional     *bool    `json:"bidirectional,omitempty"`
	LightEnabled      *bool    `json:"light_enabled,omitempty"`
	LightIntervalSec  *int     `json:"light_interval_sec,omitempty"`
	LightPayloadBytes *int     `json:"light_payload_bytes,omitempty"`
	BulkEnabled       *bool    `json:"bulk_enabled,omitempty"`
	IntervalSec       *int     `json:"interval_sec,omitempty"`
	DurationSec       *int     `json:"duration_sec,omitempty"`
	MaxBytesMB        *int     `json:"max_bytes_mb,omitempty"`
	Enabled           *bool    `json:"enabled,omitempty"`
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
	proto, err := applyProtocolMutation(
		cur.Protocol,
		input.Protocol,
		input.Protocols,
		input.EnableProtocols,
		input.DisableProtocols,
		input.TCPEnabled,
		input.TLSEnabled,
		input.QUICEnabled,
	)
	if err != nil {
		return Task{}, err
	}
	ipFam := cur.IPFamily
	if input.IPFamily != nil {
		ipFam = sanitizeIPFamily(*input.IPFamily)
	}
	lightEn := cur.LightEnabled
	if input.LightEnabled != nil {
		lightEn = *input.LightEnabled
	}
	lightInt := cur.LightIntervalSec
	if input.LightIntervalSec != nil {
		lightInt = *input.LightIntervalSec
	}
	lightBytes := cur.LightPayloadBytes
	if input.LightPayloadBytes != nil {
		lightBytes = *input.LightPayloadBytes
	}
	bulkEn := cur.BulkEnabled
	if input.BulkEnabled != nil {
		bulkEn = *input.BulkEnabled
	}
	bulkInt := cur.IntervalSec
	if input.IntervalSec != nil {
		bulkInt = *input.IntervalSec
	}
	duration := cur.DurationSec
	if input.DurationSec != nil {
		duration = *input.DurationSec
	}
	maxBytes := cur.MaxBytesMB
	if input.MaxBytesMB != nil {
		maxBytes = *input.MaxBytesMB
	}
	proto, lightInt, lightBytes, bulkInt, duration, maxBytes = sanitizeTaskParams(
		proto, lightInt, lightBytes, bulkInt, duration, maxBytes,
	)
	bidir := cur.Bidirectional
	if input.Bidirectional != nil {
		bidir = *input.Bidirectional
	}
	enabled := cur.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_tasks SET
			name = ?, protocol = ?, ip_family = ?, bidirectional = ?,
			light_enabled = ?, light_interval_sec = ?, light_payload_bytes = ?, bulk_enabled = ?,
			interval_sec = ?, duration_sec = ?, max_bytes_mb = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`, name, proto, ipFam, boolToInt(bidir),
		boolToInt(lightEn), lightInt, lightBytes, boolToInt(bulkEn),
		bulkInt, duration, maxBytes, boolToInt(enabled), nowStr, id); err != nil {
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
