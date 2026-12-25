package agent

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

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
		} else if n.LastError != "" || !n.ProbeReady {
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
	n.UpdateStateLabel, n.UpdateStateTone = UpdateStateMeta(n.UpdateState)

	// Config sync status (single source of truth).
	switch {
	case !enrolled:
		n.ConfigSyncState = ConfigSyncUnclaimed
	case n.ConfigSyncError != "":
		n.ConfigSyncState = ConfigSyncError
	case n.ConfigAppliedVersion >= n.ConfigVersion && n.ConfigVersion > 0:
		n.ConfigSyncState = ConfigSyncSynced
	default:
		n.ConfigSyncState = ConfigSyncPending
	}
	n.ConfigSyncLabel, n.ConfigSyncTone = ConfigSyncMeta(n.ConfigSyncState)

	// QUIC status (single source of truth).
	quicEnabled := false
	for _, p := range n.Protocols {
		if p == ProtocolQUIC {
			quicEnabled = true
			break
		}
	}
	switch {
	case !quicEnabled:
		n.QUICStatus = QUICStatusDisabled
	case n.State == StateOffline || n.State == StatePending || n.State == StateDisabled:
		n.QUICStatus = QUICStatusOffline
	case n.QUICReady && n.QUICError == "":
		n.QUICStatus = QUICStatusReady
	default:
		n.QUICStatus = QUICStatusDegraded
	}
	n.QUICStatusLabel, n.QUICStatusTone = QUICStatusMeta(n.QUICStatus)
}

func scanNode(scanner interface{ Scan(dest ...any) error }, now time.Time) (Node, error) {
	var n Node
	var protocolsJSON, enrolledAt, telemetryJSON, displayFieldsJSON string
	var autoUpdate, paused, disabled, probeReady, tcpReady, quicReady int
	err := scanner.Scan(
		&n.ID, &n.Name, &n.Region, &n.ProbeHost, &n.ProbeHostV4, &n.ProbeHostV6, &n.ProbePort, &protocolsJSON,
		&n.HeartbeatSec, &n.TelemetrySampleSec, &n.TelemetryReportSec, &n.LightReportSec, &n.MaxBandwidthMB, &n.MaxConcurrency,
		&autoUpdate, &n.UpdateCheckIntervalMin, &n.UpdateChannel, &n.UpdatePinnedVersion, &n.UpdateDownloadBase,
		&paused, &disabled, &probeReady, &tcpReady, &quicReady, &n.QUICALPN, &n.QUICError,
		&n.PublicIPv4, &n.PublicIPv6,
		&n.ConfigVersion, &n.ConfigAppliedVersion, &n.ConfigSyncedAt, &n.ConfigSyncError,
		&n.TokenPrefix, &n.TokenExpiresAt, &enrolledAt,
		&n.Version, &n.Commit, &n.BuildTime, &n.GoVersion, &n.RuntimeMode, &n.OS, &n.Arch, &n.WorkState,
		&n.UpdateState, &n.UpdateProgress, &n.UpdateTargetVersion, &n.UpdateMessage,
		&telemetryJSON, &displayFieldsJSON,
		&n.LastHeartbeatAt, &n.LastError, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return Node{}, err
	}
	n.TelemetrySampleSec, n.TelemetryReportSec, n.LightReportSec = clampFreqDefaults(n.TelemetrySampleSec, n.TelemetryReportSec, n.LightReportSec)
	n.AutoUpdate = autoUpdate != 0
	n.UpdateCheckIntervalMin = clampUpdateInterval(n.UpdateCheckIntervalMin)
	n.UpdateChannel = sanitizeUpdateChannel(n.UpdateChannel)
	n.Paused = paused != 0
	n.Disabled = disabled != 0
	n.ProbeReady = probeReady != 0
	n.TCPReady = tcpReady != 0
	n.QUICReady = quicReady != 0
	if n.ConfigVersion <= 0 {
		n.ConfigVersion = 1
	}
	var rawProtos []string
	_ = json.Unmarshal([]byte(protocolsJSON), &rawProtos)
	n.Protocols = sanitizeProtocols(rawProtos)
	if strings.TrimSpace(telemetryJSON) != "" {
		var tel Telemetry
		if json.Unmarshal([]byte(telemetryJSON), &tel) == nil {
			n.Telemetry = &tel
			if n.PublicIPv4 == "" && tel.PublicIPv4 != "" {
				n.PublicIPv4 = tel.PublicIPv4
			}
			if n.PublicIPv6 == "" && tel.PublicIPv6 != "" {
				n.PublicIPv6 = tel.PublicIPv6
			}
		}
	}
	if strings.TrimSpace(displayFieldsJSON) != "" {
		var df DisplayTelemetryFields
		if json.Unmarshal([]byte(displayFieldsJSON), &df) == nil {
			n.DisplayFields = &df
		}
	}
	computeNodeState(&n, enrolledAt != "", now)
	return n, nil
}

const selectNodeCols = `
	id, name, region, probe_host, probe_host_v4, probe_host_v6, probe_port, protocols_json,
	heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, max_bandwidth_mb, max_concurrency,
	auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base,
	paused, disabled, probe_ready, tcp_ready, quic_ready, quic_alpn, quic_error,
	public_ipv4, public_ipv6,
	config_version, config_applied_version, config_synced_at, config_sync_error,
	enroll_token_prefix, enroll_expires_at, enrolled_at,
	version, commit_hash, build_time, go_version, runtime_mode, os, arch, work_state,
	update_state, update_progress, update_target_version, update_message,
	telemetry_json, display_fields_json,
	last_heartbeat_at, last_error, created_at, updated_at`

func (s *Service) GetDisplayConfig(ctx context.Context) (DisplayTelemetryFields, error) {
	def := DefaultDisplayTelemetryFields()
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM feature_flags WHERE key = ?`, displayTelemetryFlagKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return def, nil
		}
		return def, err
	}
	cfg := def
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return def, nil
	}
	return cfg, nil
}

func (s *Service) SaveDisplayConfig(ctx context.Context, cfg DisplayTelemetryFields) (DisplayTelemetryFields, error) {
	_, _ = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS feature_flags (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return DisplayTelemetryFields{}, err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO feature_flags (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, displayTelemetryFlagKey, string(raw)); err != nil {
		return DisplayTelemetryFields{}, err
	}
	return cfg, nil
}

type CreateNodeInput struct {
	Name                   string                  `json:"name"`
	Region                 string                  `json:"region"`
	ProbeHost              string                  `json:"probe_host"`
	ProbeHostV4            string                  `json:"probe_host_v4"`
	ProbeHostV6            string                  `json:"probe_host_v6"`
	ProbePort              int                     `json:"probe_port"`
	Protocols              []string                `json:"protocols"`
	HeartbeatSec           int                     `json:"heartbeat_sec"`
	TelemetrySampleSec     int                     `json:"telemetry_sample_sec,omitempty"`
	TelemetryReportSec     int                     `json:"telemetry_report_sec,omitempty"`
	LightReportSec         int                     `json:"light_report_sec,omitempty"`
	MaxBandwidthMB         int                     `json:"max_bandwidth_mb"`
	MaxConcurrency         int                     `json:"max_concurrency"`
	AutoUpdate             *bool                   `json:"auto_update,omitempty"`
	UpdateCheckIntervalMin int                     `json:"update_check_interval_min,omitempty"`
	UpdateChannel          string                  `json:"update_channel,omitempty"`
	UpdatePinnedVersion    string                  `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     string                  `json:"update_download_base,omitempty"`
	DisplayFields          *DisplayTelemetryFields `json:"display_fields,omitempty"`
}

func (s *Service) CreateNode(ctx context.Context, origin string, input CreateNodeInput) (CreatedNode, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 64 {
		return CreatedNode{}, ErrBadInput
	}
	port, hb, bw, conc := clampDefaults(input.ProbePort, input.HeartbeatSec, input.MaxBandwidthMB, input.MaxConcurrency)
	telSample, telReport, lightReport := clampFreqDefaults(input.TelemetrySampleSec, input.TelemetryReportSec, input.LightReportSec)
	protocols := sanitizeProtocols(input.Protocols)
	protocolsJSON, _ := json.Marshal(protocols)
	autoUpdate := 1
	if input.AutoUpdate != nil && !*input.AutoUpdate {
		autoUpdate = 0
	}
	updInterval := clampUpdateInterval(input.UpdateCheckIntervalMin)
	updChannel := sanitizeUpdateChannel(input.UpdateChannel)
	updPinned := strings.TrimSpace(input.UpdatePinnedVersion)
	updBase := strings.TrimRight(strings.TrimSpace(input.UpdateDownloadBase), "/")
	displayFieldsJSON := ""
	if input.DisplayFields != nil {
		if b, err := json.Marshal(input.DisplayFields); err == nil {
			displayFieldsJSON = string(b)
		}
	}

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
			name, region, probe_host, probe_host_v4, probe_host_v6, probe_port, protocols_json,
			heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, max_bandwidth_mb, max_concurrency,
			auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base,
			config_version, display_fields_json, enroll_token_hash, enroll_token_prefix, enroll_expires_at,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?)
	`, name, strings.TrimSpace(input.Region), strings.TrimSpace(input.ProbeHost),
		strings.TrimSpace(input.ProbeHostV4), strings.TrimSpace(input.ProbeHostV6), port, string(protocolsJSON),
		hb, telSample, telReport, lightReport, bw, conc, autoUpdate, updInterval, updChannel, updPinned, updBase,
		displayFieldsJSON, tokenHash, tokenPrefix, expiresAt, nowStr, nowStr)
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

func (s *Service) GetNodeByName(ctx context.Context, name string) (Node, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes WHERE name = ?`, strings.TrimSpace(name))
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
	defaults, _ := s.GetDisplayConfig(ctx)
	quicSummaries := s.recentQUICSummaries(ctx)
	for i := range items {
		if qs, ok := quicSummaries[items[i].ID]; ok {
			items[i].QUICSummary = qs
		}
	}
	return NodeListView{
		Items:                items,
		StateOptions:         StateOptions(),
		WorkStateOptions:     WorkStateOptions(),
		ProtocolOptions:      NodeProtocolOptions(),
		UpdateChannelOptions: UpdateChannelOptions(),
		DisplayDefaults:      defaults,
	}, nil
}

func (s *Service) ListPublicNodes(ctx context.Context) (PublicNodeListView, error) {
	view, err := s.ListNodes(ctx)
	if err != nil {
		return PublicNodeListView{}, err
	}
	globalFields := view.DisplayDefaults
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
		effectiveFields := globalFields
		if n.DisplayFields != nil {
			effectiveFields = *n.DisplayFields
		}
		var pubTel *PublicTelemetry
		if n.State == StateOnline || n.State == StateDegraded || n.State == StateUpdating {
			pubTel = FilterPublicTelemetry(n.Telemetry, effectiveFields)
		}
		pubNode := PublicNode{
			Name:            n.Name,
			Region:          n.Region,
			State:           n.State,
			StateLabel:      n.StateLabel,
			StateTone:       n.StateTone,
			WorkState:       n.WorkState,
			WorkStateLabel:  n.WorkStateLabel,
			WorkStateTone:   n.WorkStateTone,
			Protocols:       n.Protocols,
			Telemetry:       pubTel,
			LastHeartbeatAt: n.LastHeartbeatAt,
		}
		if effectiveFields.System {
			pubNode.OS = n.OS
			if n.Telemetry != nil && n.Telemetry.OSName != "" {
				pubNode.OSName = n.Telemetry.OSName
			}
			pubNode.Arch = n.Arch
			pubNode.RuntimeMode = n.RuntimeMode
		}
		items = append(items, pubNode)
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
		DisplayFields: globalFields,
	}, nil
}

type UpdateNodeInput struct {
	Name                   *string                 `json:"name,omitempty"`
	Region                 *string                 `json:"region,omitempty"`
	ProbeHost              *string                 `json:"probe_host,omitempty"`
	ProbeHostV4            *string                 `json:"probe_host_v4,omitempty"`
	ProbeHostV6            *string                 `json:"probe_host_v6,omitempty"`
	ProbePort              *int                    `json:"probe_port,omitempty"`
	Protocols              []string                `json:"protocols,omitempty"`
	HeartbeatSec           *int                    `json:"heartbeat_sec,omitempty"`
	TelemetrySampleSec     *int                    `json:"telemetry_sample_sec,omitempty"`
	TelemetryReportSec     *int                    `json:"telemetry_report_sec,omitempty"`
	LightReportSec         *int                    `json:"light_report_sec,omitempty"`
	MaxBandwidthMB         *int                    `json:"max_bandwidth_mb,omitempty"`
	MaxConcurrency         *int                    `json:"max_concurrency,omitempty"`
	AutoUpdate             *bool                   `json:"auto_update,omitempty"`
	UpdateCheckIntervalMin *int                    `json:"update_check_interval_min,omitempty"`
	UpdateChannel          *string                 `json:"update_channel,omitempty"`
	UpdatePinnedVersion    *string                 `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     *string                 `json:"update_download_base,omitempty"`
	Paused                 *bool                   `json:"paused,omitempty"`
	Disabled               *bool                   `json:"disabled,omitempty"`
	DisplayFields          *DisplayTelemetryFields `json:"display_fields,omitempty"`
	ResetDisplayFields     bool                    `json:"reset_display_fields,omitempty"`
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
	hostV4 := cur.ProbeHostV4
	if input.ProbeHostV4 != nil {
		hostV4 = strings.TrimSpace(*input.ProbeHostV4)
	}
	hostV6 := cur.ProbeHostV6
	if input.ProbeHostV6 != nil {
		hostV6 = strings.TrimSpace(*input.ProbeHostV6)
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
	telSample, telReport, lightReport := cur.TelemetrySampleSec, cur.TelemetryReportSec, cur.LightReportSec
	if input.TelemetrySampleSec != nil {
		telSample = *input.TelemetrySampleSec
	}
	if input.TelemetryReportSec != nil {
		telReport = *input.TelemetryReportSec
	}
	if input.LightReportSec != nil {
		lightReport = *input.LightReportSec
	}
	telSample, telReport, lightReport = clampFreqDefaults(telSample, telReport, lightReport)

	protocols := cur.Protocols
	if len(input.Protocols) > 0 {
		protocols = sanitizeProtocols(input.Protocols)
	}
	protocolsJSON, _ := json.Marshal(protocols)

	autoUpdate := cur.AutoUpdate
	if input.AutoUpdate != nil {
		autoUpdate = *input.AutoUpdate
	}
	updInterval := cur.UpdateCheckIntervalMin
	if input.UpdateCheckIntervalMin != nil {
		updInterval = clampUpdateInterval(*input.UpdateCheckIntervalMin)
	}
	updChannel := cur.UpdateChannel
	if input.UpdateChannel != nil {
		updChannel = sanitizeUpdateChannel(*input.UpdateChannel)
	}
	updPinned := cur.UpdatePinnedVersion
	if input.UpdatePinnedVersion != nil {
		updPinned = strings.TrimSpace(*input.UpdatePinnedVersion)
	}
	updBase := cur.UpdateDownloadBase
	if input.UpdateDownloadBase != nil {
		updBase = strings.TrimRight(strings.TrimSpace(*input.UpdateDownloadBase), "/")
	}
	paused := cur.Paused
	if input.Paused != nil {
		paused = *input.Paused
	}
	disabled := cur.Disabled
	if input.Disabled != nil {
		disabled = *input.Disabled
	}
	autoInt, pausedInt, disabledInt := boolToInt(autoUpdate), boolToInt(paused), boolToInt(disabled)
	displayFieldsJSON := ""
	if !input.ResetDisplayFields {
		if input.DisplayFields != nil {
			if b, err := json.Marshal(input.DisplayFields); err == nil {
				displayFieldsJSON = string(b)
			}
		} else if cur.DisplayFields != nil {
			if b, err := json.Marshal(cur.DisplayFields); err == nil {
				displayFieldsJSON = string(b)
			}
		}
	}
	nextConfigVersion := cur.ConfigVersion + 1
	if nextConfigVersion <= 0 {
		nextConfigVersion = 1
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			name = ?, region = ?, probe_host = ?, probe_host_v4 = ?, probe_host_v6 = ?, probe_port = ?, protocols_json = ?,
			heartbeat_sec = ?, telemetry_sample_sec = ?, telemetry_report_sec = ?, light_report_sec = ?, max_bandwidth_mb = ?, max_concurrency = ?,
			auto_update = ?, update_check_interval_min = ?, update_channel = ?, update_pinned_version = ?, update_download_base = ?,
			config_version = ?, config_sync_error = '',
			paused = ?, disabled = ?, display_fields_json = ?, updated_at = ?
		WHERE id = ?
	`, name, region, host, hostV4, hostV6, port, string(protocolsJSON), hb, telSample, telReport, lightReport, bw, conc,
		autoInt, updInterval, updChannel, updPinned, updBase,
		nextConfigVersion, pausedInt, disabledInt, displayFieldsJSON, nowStr, id)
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

func (s *Service) Enroll(ctx context.Context, origin string, input EnrollInput) (EnrollResult, error) {
	trimmed := strings.TrimSpace(input.Token)
	if !strings.HasPrefix(trimmed, "mst_") || len(trimmed) < 16 {
		return EnrollResult{}, ErrInvalidToken
	}
	wantHash := hashToken(trimmed)
	var id int64
	var name, storedHash, expiresAt, protocolsJSON, updChannel, updPinned, updBase string
	var port, hb, telSample, telReport, lightReport, bw, conc, autoUpdate, updInterval, configVer, paused, disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, enroll_token_hash, enroll_expires_at, probe_port, protocols_json,
		       heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, max_bandwidth_mb, max_concurrency,
		       auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base,
		       config_version, paused, disabled
		FROM agent_nodes WHERE enroll_token_hash = ?
	`, wantHash).Scan(&id, &name, &storedHash, &expiresAt, &port, &protocolsJSON, &hb, &telSample, &telReport, &lightReport, &bw, &conc,
		&autoUpdate, &updInterval, &updChannel, &updPinned, &updBase, &configVer, &paused, &disabled)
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
	var rawProtos []string
	_ = json.Unmarshal([]byte(protocolsJSON), &rawProtos)
	protocols := sanitizeProtocols(rawProtos)
	telSample, telReport, lightReport = clampFreqDefaults(telSample, telReport, lightReport)
	return EnrollResult{
		BackendURL:             strings.TrimRight(strings.TrimSpace(origin), "/"),
		NodeID:                 id,
		Name:                   name,
		Credential:             cred,
		ConfigVersion:          configVer,
		ProbePort:              port,
		Protocols:              protocols,
		HeartbeatSec:           hb,
		TelemetrySampleSec:     telSample,
		TelemetryReportSec:     telReport,
		LightReportSec:         lightReport,
		MaxBandwidthMB:         bw,
		MaxConcurrency:         conc,
		AutoUpdate:             autoUpdate != 0,
		UpdateCheckIntervalMin: clampUpdateInterval(updInterval),
		UpdateChannel:          sanitizeUpdateChannel(updChannel),
		UpdatePinnedVersion:    updPinned,
		UpdateDownloadBase:     updBase,
		Paused:                 paused != 0,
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
