package agent

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"moshiro/internal/update"
)

func computeNodeState(n *Node, enrolled bool, now time.Time) {
	n.Enrolled = enrolled
	switch {
	case n.Disabled:
		n.State = StateDisabled
	case !enrolled:
		n.State = StatePending
	case n.LastHeartbeatAt == "":
		n.State = StateOffline
	default:
		t, err := time.Parse(time.RFC3339, n.LastHeartbeatAt)
		if err != nil || now.Sub(t) > max(offlineThreshold, 2*time.Duration(n.TelemetryReportSec)*time.Second) {
			n.State = StateOffline
		} else if n.WorkState == WorkUpdating {
			n.State = StateUpdating
		} else if n.LastError != "" || !n.ProbeReady {
			n.State = StateDegraded
		} else {
			n.State = StateOnline
		}
	}
	if n.State == StateOffline || n.State == StateDisabled || n.State == StatePending {
		if n.WorkState == WorkUpdating || n.WorkState == WorkProbing {
			n.WorkState = WorkIdle
		}
		switch n.UpdateState {
		case "checking", "downloading", "applying":
			n.UpdateState = "idle"
			n.UpdateProgress = 0
			n.UpdateMessage = ""
			n.UpdateTargetVersion = ""
		}
	}
	n.StateLabel, n.StateTone = stateMeta(n.State)
	if n.Paused && n.WorkState == WorkIdle {
		n.WorkState = WorkPaused
	}
	n.WorkStateLabel, n.WorkStateTone = workStateMeta(n.WorkState)
	n.UpdateStateLabel, n.UpdateStateTone = UpdateStateMeta(n.UpdateState)
	n.UpdateMessage = cleanUpdateMessage(n.UpdateMessage)

	// Install step state machine with timeout fallback (single source of truth).
	if n.State == StateOnline && n.TokenExpiresAt == "" && (IsActiveInstallStep(n.InstallStep) || n.InstallStep == "") {
		n.InstallMessage = "节点已上线就绪"
		n.InstallStep = InstallStepHealthy
		if n.InstallProgress < 100 {
			n.InstallProgress = 100
		}
		n.InstallError = ""
		n.InstallDeadlineAt = ""
	} else if !enrolled && n.InstallStep == "" {
		n.InstallStep = InstallStepPending
	}
	if IsActiveInstallStep(n.InstallStep) {
		dlRaw := n.InstallDeadlineAt
		if dlRaw == "" {
			dlRaw = n.TokenExpiresAt
		}
		if dlRaw != "" {
			if dl, err := time.Parse(time.RFC3339, dlRaw); err == nil && now.After(dl) {
				n.InstallStep = InstallStepTimeout
				if n.InstallError == "" {
					n.InstallError = "超过 15 分钟未完成安装或未收到节点上线回报，请检查网络/环境并重新签发令牌。"
				}
				n.InstallMessage = "安装超时"
			}
		}
	}
	if n.InstallStep != "" {
		n.InstallStepLabel, n.InstallStepTone = InstallStepMeta(n.InstallStep)
	}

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
	var autoUpdate, paused, disabled, probeReady, tcpReady, quicReady, cpuFreqOn int
	err := scanner.Scan(
		&n.ID, &n.Name, &n.Region, &n.ProbeHost, &n.ProbeHostV4, &n.ProbeHostV6, &n.ProbePort, &protocolsJSON,
		&n.HeartbeatSec, &n.TelemetrySampleSec, &n.TelemetryReportSec, &n.LightReportSec, &cpuFreqOn, &n.ProcLive, &n.ProcCmd, &n.ProcHistory, &n.ProcSampleSec, &n.ProcTopK, &n.HealthProbeSec, &n.MaxBandwidthMB, &n.MaxConcurrency,
		&autoUpdate, &n.UpdateCheckIntervalMin, &n.UpdateChannel, &n.UpdatePinnedVersion, &n.UpdateDownloadBase, &n.GitHubMirror,
		&paused, &disabled, &probeReady, &tcpReady, &quicReady, &n.QUICALPN, &n.QUICError,
		&n.PublicIPv4, &n.PublicIPv6,
		&n.ConfigVersion, &n.ConfigAppliedVersion, &n.ConfigSyncedAt, &n.ConfigSyncError,
		&n.TokenPrefix, &n.TokenExpiresAt, &enrolledAt,
		&n.Version, &n.Commit, &n.BuildTime, &n.GoVersion, &n.RuntimeMode, &n.OS, &n.Arch, &n.WorkState,
		&n.UpdateState, &n.UpdateProgress, &n.UpdateTargetVersion, &n.UpdateMessage,
		&n.InstallStep, &n.InstallProgress, &n.InstallMessage, &n.InstallError, &n.InstallUpdatedAt, &n.InstallDeadlineAt,
		&telemetryJSON, &displayFieldsJSON,
		&n.LastHeartbeatAt, &n.LastError, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return Node{}, err
	}
	n.TelemetrySampleSec, n.TelemetryReportSec, n.LightReportSec = clampFreqDefaults(n.TelemetrySampleSec, n.TelemetryReportSec, n.LightReportSec)
	n.CPUFreqEnabled = cpuFreqOn != 0
	if n.ProcSampleSec < 0 {
		n.ProcSampleSec = 60
	}
	if n.ProcTopK <= 0 {
		n.ProcTopK = 10
	}
	if n.HealthProbeSec < 0 {
		n.HealthProbeSec = 300
	}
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
	heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, cpu_freq_enabled,proc_live,proc_cmd,proc_history, proc_sample_sec, proc_top_k, health_probe_sec, max_bandwidth_mb, max_concurrency,
	auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base, github_mirror,
	paused, disabled, probe_ready, tcp_ready, quic_ready, quic_alpn, quic_error,
	public_ipv4, public_ipv6,
	config_version, config_applied_version, config_synced_at, config_sync_error,
	enroll_token_prefix, enroll_expires_at, enrolled_at,
	version, commit_hash, build_time, go_version, runtime_mode, os, arch, work_state,
	update_state, update_progress, update_target_version, update_message,
	install_step, install_progress, install_message, install_error, install_updated_at, install_deadline_at,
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
	GitHubMirror           string                  `json:"github_mirror,omitempty"`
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
	mirror, ok := update.MirrorSetting(input.GitHubMirror)
	if !ok || strings.HasPrefix(mirror, "http://") {
		return CreatedNode{}, ErrBadInput
	}
	updBase := strings.TrimRight(strings.TrimSpace(input.UpdateDownloadBase), "/")
	displayFieldsJSON := ""
	if input.DisplayFields != nil {
		if b, err := json.Marshal(input.DisplayFields); err == nil {
			displayFieldsJSON = string(b)
		}
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expiresAt := now.Add(tokenTTL).Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CreatedNode{}, err
	}
	defer tx.Rollback()
	links, err := reserveInstallLinks(ctx, tx, nowStr, expiresAt)
	if err != nil {
		return CreatedNode{}, err
	}
	token := links.token
	tokenHash := hashToken(token)
	tokenPrefix := token[:10]
	res, err := tx.ExecContext(ctx, `
		INSERT INTO agent_nodes (
			name, region, probe_host, probe_host_v4, probe_host_v6, probe_port, protocols_json,
			heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, cpu_freq_enabled, proc_sample_sec, proc_top_k, health_probe_sec, max_bandwidth_mb, max_concurrency,
			auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base, github_mirror,
			config_version, display_fields_json, enroll_token_hash, enroll_token_prefix, enroll_expires_at,
			install_step, install_progress, install_message, install_error, install_updated_at, install_deadline_at,
			install_report_hash, install_report_expires_at,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 60, 10, 300, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, 0, '等待执行安装脚本', '', ?, ?, ?, ?, ?, ?)
	`, name, strings.TrimSpace(input.Region), strings.TrimSpace(input.ProbeHost),
		strings.TrimSpace(input.ProbeHostV4), strings.TrimSpace(input.ProbeHostV6), port, string(protocolsJSON),
		hb, telSample, telReport, lightReport, bw, conc, autoUpdate, updInterval, updChannel, updPinned, updBase, mirror,
		displayFieldsJSON, tokenHash, tokenPrefix, expiresAt,
		InstallStepPending, nowStr, expiresAt, tokenHash, expiresAt,
		nowStr, nowStr)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return CreatedNode{}, ErrConflict
		}
		return CreatedNode{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return CreatedNode{}, err
	}
	node, err := s.GetNode(ctx, id)
	if err != nil {
		return CreatedNode{}, err
	}
	cmds := BuildInstallCommands(origin, token, links.shell, links.windows)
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

func (s *Service) listNodeRows(ctx context.Context) ([]Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	items := []Node{}
	for rows.Next() {
		n, err := scanNode(rows, now)
		if err != nil {
			return nil, err
		}
		items = append(items, n)
	}
	return items, rows.Err()
}

func (s *Service) ListNodes(ctx context.Context) (NodeListView, error) {
	items, err := s.listNodeRows(ctx)
	if err != nil {
		return NodeListView{}, err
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
	CPUFreqEnabled         *bool                   `json:"cpu_freq_enabled,omitempty"`
	ProcLive               *bool                   `json:"proc_live"`
	ProcCmd                *bool                   `json:"proc_cmd"`
	ProcHistory            *bool                   `json:"proc_history"`
	ProcSampleSec          *int                    `json:"proc_sample_sec,omitempty"`
	ProcTopK               *int                    `json:"proc_top_k,omitempty"`
	HealthProbeSec         *int                    `json:"health_probe_sec,omitempty"`
	MaxBandwidthMB         *int                    `json:"max_bandwidth_mb,omitempty"`
	MaxConcurrency         *int                    `json:"max_concurrency,omitempty"`
	AutoUpdate             *bool                   `json:"auto_update,omitempty"`
	UpdateCheckIntervalMin *int                    `json:"update_check_interval_min,omitempty"`
	UpdateChannel          *string                 `json:"update_channel,omitempty"`
	UpdatePinnedVersion    *string                 `json:"update_pinned_version,omitempty"`
	GitHubMirror           *string                 `json:"github_mirror,omitempty"`
	UpdateDownloadBase     *string                 `json:"update_download_base,omitempty"`
	Paused                 *bool                   `json:"paused,omitempty"`
	Disabled               *bool                   `json:"disabled,omitempty"`
	DisplayFields          *DisplayTelemetryFields `json:"display_fields,omitempty"`
	ResetDisplayFields     bool                    `json:"reset_display_fields,omitempty"`
}

func (s *Service) UpdateNode(ctx context.Context, id int64, input UpdateNodeInput) (Node, error) {
	return s.UpdateNodeAndSync(ctx, id, input, nil)
}

func (s *Service) UpdateNodeAndSync(ctx context.Context, id int64, input UpdateNodeInput, hub *Hub) (Node, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	cur, err := scanNode(tx.QueryRowContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes WHERE id = ?`, id), time.Now().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	if err != nil {
		return Node{}, err
	}
	next := cur
	if input.Name != nil {
		next.Name = strings.TrimSpace(*input.Name)
		if next.Name == "" || len(next.Name) > 64 {
			return Node{}, ErrBadInput
		}
	}
	if input.Region != nil {
		next.Region = strings.TrimSpace(*input.Region)
	}
	if input.ProbeHost != nil {
		next.ProbeHost = strings.TrimSpace(*input.ProbeHost)
	}
	if input.ProbeHostV4 != nil {
		next.ProbeHostV4 = strings.TrimSpace(*input.ProbeHostV4)
	}
	if input.ProbeHostV6 != nil {
		next.ProbeHostV6 = strings.TrimSpace(*input.ProbeHostV6)
	}
	if input.ProbePort != nil {
		next.ProbePort = *input.ProbePort
	}
	if input.HeartbeatSec != nil {
		next.HeartbeatSec = *input.HeartbeatSec
	}
	if input.MaxBandwidthMB != nil {
		next.MaxBandwidthMB = *input.MaxBandwidthMB
	}
	if input.MaxConcurrency != nil {
		next.MaxConcurrency = *input.MaxConcurrency
	}
	next.ProbePort, next.HeartbeatSec, next.MaxBandwidthMB, next.MaxConcurrency = clampDefaults(next.ProbePort, next.HeartbeatSec, next.MaxBandwidthMB, next.MaxConcurrency)
	if input.TelemetrySampleSec != nil {
		next.TelemetrySampleSec = *input.TelemetrySampleSec
	}
	if input.TelemetryReportSec != nil {
		next.TelemetryReportSec = *input.TelemetryReportSec
	}
	if input.LightReportSec != nil {
		next.LightReportSec = *input.LightReportSec
	}
	next.TelemetrySampleSec, next.TelemetryReportSec, next.LightReportSec = clampFreqDefaults(next.TelemetrySampleSec, next.TelemetryReportSec, next.LightReportSec)
	if input.CPUFreqEnabled != nil {
		next.CPUFreqEnabled = *input.CPUFreqEnabled
	}
	if input.ProcLive != nil {
		next.ProcLive = *input.ProcLive
	}
	if input.ProcCmd != nil {
		next.ProcCmd = *input.ProcCmd
	}
	if !next.ProcLive {
		next.ProcCmd = false
	}
	if input.ProcHistory != nil {
		next.ProcHistory = *input.ProcHistory
	}
	if input.ProcSampleSec != nil {
		next.ProcSampleSec = *input.ProcSampleSec
		if next.ProcSampleSec < 0 {
			next.ProcSampleSec = 0
		} else if next.ProcSampleSec > 3600 {
			next.ProcSampleSec = 3600
		}
	}
	if next.ProcSampleSec == 0 {
		next.ProcHistory = false
	}
	if input.ProcTopK != nil {
		next.ProcTopK = *input.ProcTopK
		if next.ProcTopK < 1 {
			next.ProcTopK = 1
		} else if next.ProcTopK > 50 {
			next.ProcTopK = 50
		}
	}
	if input.HealthProbeSec != nil {
		next.HealthProbeSec = *input.HealthProbeSec
		if next.HealthProbeSec < 0 {
			next.HealthProbeSec = 0
		} else if next.HealthProbeSec > 0 && next.HealthProbeSec < 30 {
			next.HealthProbeSec = 30
		} else if next.HealthProbeSec > 3600 {
			next.HealthProbeSec = 3600
		}
	}

	if len(input.Protocols) > 0 {
		next.Protocols = sanitizeProtocols(input.Protocols)
	}
	protocolsJSON, _ := json.Marshal(next.Protocols)

	if input.AutoUpdate != nil {
		next.AutoUpdate = *input.AutoUpdate
	}
	if input.UpdateCheckIntervalMin != nil {
		next.UpdateCheckIntervalMin = clampUpdateInterval(*input.UpdateCheckIntervalMin)
	}
	if input.UpdateChannel != nil {
		next.UpdateChannel = sanitizeUpdateChannel(*input.UpdateChannel)
	}
	if input.UpdatePinnedVersion != nil {
		next.UpdatePinnedVersion = strings.TrimSpace(*input.UpdatePinnedVersion)
	}
	if input.GitHubMirror != nil {
		mirror, ok := update.MirrorSetting(*input.GitHubMirror)
		if !ok || strings.HasPrefix(mirror, "http://") {
			return Node{}, ErrBadInput
		}
		next.GitHubMirror = mirror
	}
	if input.UpdateDownloadBase != nil {
		next.UpdateDownloadBase = strings.TrimRight(strings.TrimSpace(*input.UpdateDownloadBase), "/")
	}
	if input.Paused != nil {
		next.Paused = *input.Paused
	}
	if input.Disabled != nil {
		next.Disabled = *input.Disabled
	}
	autoInt, pausedInt, disabledInt := boolToInt(next.AutoUpdate), boolToInt(next.Paused), boolToInt(next.Disabled)
	if input.ResetDisplayFields {
		next.DisplayFields = nil
	} else if input.DisplayFields != nil {
		next.DisplayFields = input.DisplayFields
	}
	if reflect.DeepEqual(cur, next) {
		return cur, nil
	}
	displayFieldsJSON := ""
	if next.DisplayFields != nil {
		b, err := json.Marshal(next.DisplayFields)
		if err != nil {
			return Node{}, err
		}
		displayFieldsJSON = string(b)
	}
	if !reflect.DeepEqual(nodeConfig(cur), nodeConfig(next)) {
		next.ConfigVersion++
		next.ConfigSyncError = ""
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err = tx.ExecContext(ctx, `
		UPDATE agent_nodes SET
			name = ?, region = ?, probe_host = ?, probe_host_v4 = ?, probe_host_v6 = ?, probe_port = ?, protocols_json = ?,
			heartbeat_sec = ?, telemetry_sample_sec = ?, telemetry_report_sec = ?, light_report_sec = ?, cpu_freq_enabled = ?,proc_live=?,proc_cmd=?,proc_history=?, proc_sample_sec = ?, proc_top_k = ?, health_probe_sec = ?, max_bandwidth_mb = ?, max_concurrency = ?,
			auto_update = ?, update_check_interval_min = ?, update_channel = ?, update_pinned_version = ?, update_download_base = ?, github_mirror = ?,
			config_version = ?, config_sync_error = ?,
			paused = ?, disabled = ?, display_fields_json = ?, updated_at = ?
		WHERE id = ?
	`, next.Name, next.Region, next.ProbeHost, next.ProbeHostV4, next.ProbeHostV6, next.ProbePort, string(protocolsJSON),
		next.HeartbeatSec, next.TelemetrySampleSec, next.TelemetryReportSec, next.LightReportSec, boolToInt(next.CPUFreqEnabled), next.ProcLive, next.ProcCmd, next.ProcHistory,
		next.ProcSampleSec, next.ProcTopK, next.HealthProbeSec, next.MaxBandwidthMB, next.MaxConcurrency,
		autoInt, next.UpdateCheckIntervalMin, next.UpdateChannel, next.UpdatePinnedVersion, next.UpdateDownloadBase, next.GitHubMirror,
		next.ConfigVersion, next.ConfigSyncError, pausedInt, disabledInt, displayFieldsJSON, nowStr, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Node{}, ErrConflict
		}
		return Node{}, err
	}
	updated, err := scanNode(tx.QueryRowContext(ctx, `SELECT `+selectNodeCols+` FROM agent_nodes WHERE id = ?`, id), time.Now().UTC())
	if err != nil {
		return Node{}, err
	}
	if err = tx.Commit(); err != nil {
		return Node{}, err
	}
	if hub != nil {
		hub.syncNodeEdit(ctx, cur, updated)
	}
	return updated, nil
}

func (s *Service) RotateToken(ctx context.Context, origin string, id int64) (CreatedNode, error) {
	if _, err := s.GetNode(ctx, id); err != nil {
		return CreatedNode{}, err
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expiresAt := now.Add(tokenTTL).Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CreatedNode{}, err
	}
	defer tx.Rollback()
	links, err := reserveInstallLinks(ctx, tx, nowStr, expiresAt)
	if err != nil {
		return CreatedNode{}, err
	}
	token := links.token
	tokenHash := hashToken(token)
	tokenPrefix := token[:10]
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_nodes SET
			enroll_token_hash = ?, enroll_token_prefix = ?, enroll_expires_at = ?,
			install_step = ?, install_progress = 0, install_message = '等待执行安装脚本', install_error = '',
			install_updated_at = ?, install_deadline_at = ?, install_report_hash = ?, install_report_expires_at = ?,
			updated_at = ?
		WHERE id = ?
	`, tokenHash, tokenPrefix, expiresAt, InstallStepPending, nowStr, expiresAt, tokenHash, expiresAt, nowStr, id); err != nil {
		return CreatedNode{}, err
	}
	if err := tx.Commit(); err != nil {
		return CreatedNode{}, err
	}
	node, err := s.GetNode(ctx, id)
	if err != nil {
		return CreatedNode{}, err
	}
	cmds := BuildInstallCommands(origin, token, links.shell, links.windows)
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

type InstallStatusInput struct {
	Step     string `json:"step"`
	Progress int    `json:"progress"`
	Message  string `json:"message"`
	Error    string `json:"error"`
}

func sanitizeInstallStep(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case InstallStepPending, InstallStepPreflight, InstallStepDownloading, InstallStepInstalling,
		InstallStepEnrolling, InstallStepStarting, InstallStepHealthy, InstallStepTimeout,
		InstallStepEnvError, InstallStepFailed, InstallStepRolledBack:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

// RecordInstallStatus updates non-privileged install step progress using the 15-minute install token.
func (s *Service) RecordInstallStatus(ctx context.Context, token string, input InstallStatusInput) error {
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, "mst_") || len(trimmed) < 16 {
		return ErrInvalidToken
	}
	step := sanitizeInstallStep(input.Step)
	if step == "" {
		return ErrBadInput
	}
	wantHash := hashToken(trimmed)
	var id int64
	var storedHash, expiresAt string
	var disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, install_report_hash, install_report_expires_at, disabled
		FROM agent_nodes WHERE install_report_hash = ?
	`, wantHash).Scan(&id, &storedHash, &expiresAt, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidToken
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		return ErrInvalidToken
	}
	if disabled != 0 {
		return ErrDisabled
	}
	now := time.Now().UTC()
	if t, err := time.Parse(time.RFC3339, expiresAt); err != nil || !now.Before(t) {
		return ErrInvalidToken
	}
	prog := input.Progress
	if prog < 0 {
		prog = 0
	} else if prog > 100 {
		prog = 100
	}
	if step == InstallStepHealthy {
		prog = 100
	}
	msg := strings.TrimSpace(input.Message)
	if len(msg) > 240 {
		msg = msg[:240]
	}
	errMsg := strings.TrimSpace(input.Error)
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	nowStr := now.Format(time.RFC3339)
	var res sql.Result
	if step == InstallStepHealthy {
		res, err = s.db.ExecContext(ctx, `
			UPDATE agent_nodes SET
				install_step = ?, install_progress = ?, install_message = ?, install_error = '',
				install_updated_at = ?, install_deadline_at = '',
				install_report_hash = '', install_report_expires_at = '',
				updated_at = ?
			WHERE id = ? AND install_report_hash=? AND disabled=0 AND enroll_token_hash=''
		`, step, prog, msg, nowStr, nowStr, id, wantHash)
	} else {
		res, err = s.db.ExecContext(ctx, `
			UPDATE agent_nodes SET
				install_step = ?, install_progress = ?, install_message = ?, install_error = ?,
				install_updated_at = ?, updated_at = ?
			WHERE id = ? AND install_report_hash=? AND disabled=0
		`, step, prog, msg, errMsg, nowStr, nowStr, id, wantHash)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrInvalidToken
	}
	return err
}

func (s *Service) HasToken(ctx context.Context, token string) (bool, error) {
	_, ok, err := s.InstallMirror(ctx, token)
	return ok, err
}

func (s *Service) InstallMirror(ctx context.Context, token string) (string, bool, error) {
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, "mst_") || len(trimmed) < 16 {
		return "", false, nil
	}
	var expiresAt, mirror string
	var disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT enroll_expires_at, disabled, github_mirror FROM agent_nodes WHERE enroll_token_hash = ?
	`, hashToken(trimmed)).Scan(&expiresAt, &disabled, &mirror)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if disabled != 0 {
		return "", false, nil
	}
	if t, err := time.Parse(time.RFC3339, expiresAt); err != nil || !time.Now().UTC().Before(t) {
		return "", false, nil
	}
	return mirror, true, nil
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
	var port, hb, telSample, telReport, lightReport, cpuFreqOn, procSampleSec, procTopK, healthProbeSec, bw, conc, autoUpdate, updInterval, configVer, paused, disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, enroll_token_hash, enroll_expires_at, probe_port, protocols_json,
		       heartbeat_sec, telemetry_sample_sec, telemetry_report_sec, light_report_sec, cpu_freq_enabled, proc_sample_sec, proc_top_k, health_probe_sec, max_bandwidth_mb, max_concurrency,
		       auto_update, update_check_interval_min, update_channel, update_pinned_version, update_download_base,
		       config_version, paused, disabled
		FROM agent_nodes WHERE enroll_token_hash = ?
	`, wantHash).Scan(&id, &name, &storedHash, &expiresAt, &port, &protocolsJSON, &hb, &telSample, &telReport, &lightReport, &cpuFreqOn, &procSampleSec, &procTopK, &healthProbeSec, &bw, &conc,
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
	if t, err := time.Parse(time.RFC3339, expiresAt); err != nil || !now.Before(t) {
		return EnrollResult{}, ErrInvalidToken
	}
	credHex, err := randomHex(24)
	if err != nil {
		return EnrollResult{}, err
	}
	cred := "msa_" + credHex
	nowStr := now.Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			enroll_token_hash = '', enroll_token_prefix = '', enroll_expires_at = '',
			cred_hash = ?, enrolled_at = ?, os = ?, arch = ?, version = ?, commit_hash = ?,
			update_state = 'idle', update_progress = 0, update_target_version = '', update_message = '',
			work_state = 'idle', last_heartbeat_at = '', last_error = '', probe_ready = 0, tcp_ready = 0, quic_ready = 0, quic_alpn = '', quic_error = '',
			config_applied_version = 0, config_sync_error = '', config_synced_at = '', telemetry_json = '', build_time = '', go_version = '', runtime_mode = '', public_ipv4 = '', public_ipv6 = '',
			install_step = ?, install_progress = 75, install_message = '节点已完成认领，等待启动服务', install_error = '',
			install_updated_at = ?, updated_at = ?
		WHERE id = ? AND enroll_token_hash = ? AND disabled = 0 AND enroll_expires_at > ?
	`, hashToken(cred), nowStr, strings.TrimSpace(input.OS), strings.TrimSpace(input.Arch),
		strings.TrimSpace(input.Version), strings.TrimSpace(input.Commit), InstallStepEnrolling, nowStr, nowStr, id, wantHash, nowStr)
	if err != nil {
		return EnrollResult{}, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return EnrollResult{}, err
	} else if n != 1 {
		return EnrollResult{}, ErrInvalidToken
	}
	var rawProtos []string
	_ = json.Unmarshal([]byte(protocolsJSON), &rawProtos)
	protocols := sanitizeProtocols(rawProtos)
	telSample, telReport, lightReport = clampFreqDefaults(telSample, telReport, lightReport)
	cpuFreqBool := cpuFreqOn != 0
	hp := healthProbeSec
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
		CPUFreqEnabled:         &cpuFreqBool,
		ProcSampleSec:          procSampleSec,
		ProcTopK:               procTopK,
		HealthProbeSec:         &hp,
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
	var storedHash, installStep string
	var disabled int
	err := s.db.QueryRowContext(ctx, `SELECT id, cred_hash, disabled, install_step FROM agent_nodes WHERE cred_hash = ?`, wantHash).
		Scan(&id, &storedHash, &disabled, &installStep)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrUnauthorized
	}
	if err != nil {
		return Node{}, err
	}
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		return Node{}, ErrUnauthorized
	}
	if installStep == InstallStepUninstalling || installStep == InstallStepUninstalled {
		return Node{}, ErrRevoked
	}
	if disabled != 0 {
		return Node{}, ErrDisabled
	}
	return s.GetNode(ctx, id)
}

const uninstallTimeout = 2 * time.Minute

// BeginUninstall moves a node into uninstalling state, clears enrollment/report tokens,
// and sets a timeout deadline after which SweepExpiredUninstalls finalizes removal.
func (s *Service) BeginUninstall(ctx context.Context, id int64) (Node, error) {
	node, err := s.GetNode(ctx, id)
	if err != nil {
		return Node{}, err
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	deadline := now.Add(uninstallTimeout).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			disabled = 1,
			enroll_token_hash = '', enroll_token_prefix = '', enroll_expires_at = '',
			install_report_hash = '', install_report_expires_at = '',
			install_step = ?, install_progress = 0, install_message = '正在卸载并吊销凭据', install_error = '',
			install_updated_at = ?, install_deadline_at = ?, updated_at = ?
		WHERE id = ?
	`, InstallStepUninstalling, nowStr, deadline, nowStr, id); err != nil {
		return Node{}, err
	}
	node.InstallStep = InstallStepUninstalling
	node.InstallStepLabel, node.InstallStepTone = InstallStepMeta(InstallStepUninstalling)
	node.InstallDeadlineAt = deadline
	return node, nil
}

// FinalizeUninstall deletes a node whose uninstall was acknowledged or timed out.
func (s *Service) FinalizeUninstall(ctx context.Context, id int64) error {
	return s.DeleteNode(ctx, id)
}

// SweepExpiredUninstalls removes nodes stuck in uninstalling past their timeout deadline.
func (s *Service) SweepExpiredUninstalls(ctx context.Context) int {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM agent_nodes
		WHERE install_step = ? AND install_deadline_at <> '' AND install_deadline_at <= ?
	`, InstallStepUninstalling, nowStr)
	if err != nil {
		return 0
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	removed := 0
	for _, id := range ids {
		if err := s.DeleteNode(ctx, id); err == nil {
			removed++
		}
	}
	return removed
}
