package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"moshiro/backend/internal/metrics"
	"moshiro/internal/update"
)

type HelloPayload struct {
	Version              string     `json:"version"`
	Commit               string     `json:"commit"`
	BuildTime            string     `json:"build_time"`
	GoVersion            string     `json:"go_version"`
	RuntimeMode          string     `json:"runtime_mode"`
	OS                   string     `json:"os"`
	Arch                 string     `json:"arch"`
	Protocols            []string   `json:"protocols"`
	ProbePort            int        `json:"probe_port"`
	ProbeReady           bool       `json:"probe_ready"`
	TCPReady             bool       `json:"tcp_ready"`
	QUICReady            bool       `json:"quic_ready"`
	QUICALPN             string     `json:"quic_alpn,omitempty"`
	QUICError            string     `json:"quic_error,omitempty"`
	PublicIPv4           string     `json:"public_ipv4,omitempty"`
	PublicIPv6           string     `json:"public_ipv6,omitempty"`
	ConfigAppliedVersion int        `json:"config_applied_version,omitempty"`
	Telemetry            *Telemetry `json:"telemetry,omitempty"`
}

type ConfigAckPayload struct {
	ConfigVersion int    `json:"config_version"`
	ProbePort     int    `json:"probe_port"`
	ProbeReady    bool   `json:"probe_ready"`
	TCPReady      bool   `json:"tcp_ready"`
	QUICReady     bool   `json:"quic_ready"`
	QUICALPN      string `json:"quic_alpn,omitempty"`
	QUICError     string `json:"quic_error,omitempty"`
	Error         string `json:"error,omitempty"`
}

type UpdateStatusPayload struct {
	State         string `json:"state"`
	Progress      int    `json:"progress"`
	TargetVersion string `json:"target_version,omitempty"`
	Message       string `json:"message,omitempty"`
}

func (s *Service) RecordHello(ctx context.Context, id int64, p HelloPayload) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	tcpReady := p.TCPReady || (p.ProbeReady && !p.QUICReady && p.QUICError == "")
	quicReady := p.QUICReady
	pubV4 := sanitizePublicIP(p.PublicIPv4, false)
	pubV6 := sanitizePublicIP(p.PublicIPv6, true)
	var telemetryJSON any
	if p.Telemetry != nil {
		if pubV4 == "" {
			pubV4 = sanitizePublicIP(p.Telemetry.PublicIPv4, false)
		}
		if pubV6 == "" {
			pubV6 = sanitizePublicIP(p.Telemetry.PublicIPv6, true)
		}
		if pubV4 != "" {
			p.Telemetry.PublicIPv4 = pubV4
			p.Telemetry.HasIPv4 = true
		}
		if pubV6 != "" {
			p.Telemetry.PublicIPv6 = pubV6
			p.Telemetry.HasIPv6 = true
		}
		if p.Telemetry.Health != nil {
			nowUnix := time.Now().UTC().Unix()
			hs := p.Telemetry.Health.ToSample(id, nowUnix)
			ev := p.Telemetry.Health.evaluate(hs)
			p.Telemetry.Health.ApplyOversell(ev)
			hs.OversellScore = ev.Score
			hs.OversellLevel = ev.Level
			if s.metrics != nil {
				_ = s.metrics.RecordHealthSample(ctx, hs)
				_ = s.metrics.RecordHealthRawBatch(ctx, []metrics.HealthSample{hs})
			}
		}
		if b, err := json.Marshal(p.Telemetry); err == nil {
			telemetryJSON = string(b)
		}
	}
	ver, mode := strings.TrimSpace(p.Version), strings.TrimSpace(p.RuntimeMode)
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var state, target, channel, step string
		var waitingForEnroll bool
		err := tx.QueryRowContext(ctx, `
			UPDATE agent_nodes SET
				version = ?, commit_hash = ?, build_time = ?, go_version = ?, runtime_mode = ?,
				os = ?, arch = ?, probe_ready = ?, tcp_ready = ?, quic_ready = ?, quic_alpn = ?, quic_error = ?,
				public_ipv4 = COALESCE(NULLIF(?, ''), public_ipv4),
				public_ipv6 = COALESCE(NULLIF(?, ''), public_ipv6),
				config_applied_version = CASE WHEN ? BETWEEN config_applied_version AND config_version AND config_sync_error = '' THEN ? ELSE config_applied_version END,
				work_state = 'idle', last_error = '', telemetry_json = COALESCE(?, telemetry_json), last_heartbeat_at = ?, updated_at = ?
			WHERE id = ? AND disabled = 0
			RETURNING update_state, update_target_version, update_channel, install_step, enroll_token_hash<>''
		`, ver, strings.TrimSpace(p.Commit), strings.TrimSpace(p.BuildTime), strings.TrimSpace(p.GoVersion), mode,
			strings.TrimSpace(p.OS), strings.TrimSpace(p.Arch), boolToInt(p.ProbeReady), boolToInt(tcpReady), boolToInt(quicReady), strings.TrimSpace(p.QUICALPN), strings.TrimSpace(p.QUICError),
			pubV4, pubV6, p.ConfigAppliedVersion, p.ConfigAppliedVersion, telemetryJSON, nowStr, nowStr, id).Scan(&state, &target, &channel, &step, &waitingForEnroll)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// A reconnect from the existing installation cannot finish a newly issued install.
		if !waitingForEnroll && p.ProbeReady && (IsActiveInstallStep(step) || step == "") {
			_, err = tx.ExecContext(ctx, `UPDATE agent_nodes SET
				install_step = 'healthy', install_progress = 100, install_message = '节点已上线就绪', install_error = '',
				install_updated_at = ?, install_deadline_at = '', install_report_hash = '', install_report_expires_at = '' WHERE id = ?`, nowStr, id)
			if err != nil {
				return err
			}
		}
		if next, ok := reconcileUpdate(ver, mode, channel, state, target); ok {
			_, err = tx.ExecContext(ctx, `UPDATE agent_nodes SET update_state=?,update_progress=?,update_target_version=?,update_message=? WHERE id=?`, next.State, next.Progress, next.TargetVersion, next.Message, id)
		}
		return err
	})
}

// Compare only stable tags. Development builds do not establish that a release was installed.
var releaseVersion = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

func newerRelease(candidate, current string) bool {
	return releaseVersion.MatchString(candidate) && releaseVersion.MatchString(current) && update.CompareVersions(candidate, current) > 0
}

func reconcileUpdate(version, mode, channel, state, target string) (UpdateStatusPayload, bool) {
	switch state {
	case "failed", "checking", "downloading", "applying", "succeeded", "up_to_date":
	default:
		return UpdateStatusPayload{}, false
	}
	if mode == "container" && state == "failed" {
		return UpdateStatusPayload{State: "up_to_date", Progress: 100, Message: "容器模式由宿主机自动更新管理"}, true
	}
	exact := version != "" && target != "" && strings.TrimPrefix(version, "v") == strings.TrimPrefix(target, "v")
	reached := exact || channel != UpdateChannelPinned && newerRelease(version, target)
	if reached {
		if state == "succeeded" && exact {
			return UpdateStatusPayload{State: "succeeded", Progress: 100, TargetVersion: version, Message: "已运行更新版本"}, true
		}
		if state == "up_to_date" && version == target {
			return UpdateStatusPayload{}, false
		}
		return UpdateStatusPayload{State: "up_to_date", Progress: 100, TargetVersion: version, Message: "已运行目标版本或更高版本"}, true
	}
	if (newerRelease(target, version) || channel == UpdateChannelPinned && newerRelease(version, target)) && (state == "succeeded" || state == "up_to_date") {
		return UpdateStatusPayload{State: "failed", TargetVersion: target, Message: "重连后运行版本与更新目标不符，请检查重启或回滚记录"}, true
	}
	if state == "checking" || state == "downloading" || state == "applying" {
		return UpdateStatusPayload{State: "idle"}, true
	}
	return UpdateStatusPayload{}, false
}

func (s *Service) RecordHeartbeat(ctx context.Context, id int64, workState string, probeReady bool, lastError string, telemetry *Telemetry) error {
	return s.RecordHeartbeatPayload(ctx, id, HeartbeatPayload{
		WorkState:  workState,
		ProbeReady: probeReady,
		TCPReady:   probeReady,
		QUICReady:  probeReady,
		LastError:  lastError,
		Telemetry:  telemetry,
	})
}

func (s *Service) RecordHeartbeatPayload(ctx context.Context, id int64, p HeartbeatPayload) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	ws := strings.TrimSpace(p.WorkState)
	if ws != WorkIdle && ws != WorkProbing && ws != WorkUpdating && ws != WorkPaused {
		ws = WorkIdle
	}
	tcpReady := p.TCPReady || (p.ProbeReady && !p.QUICReady && p.QUICError == "")
	quicReady := p.QUICReady
	pubV4 := sanitizePublicIP(p.PublicIPv4, false)
	pubV6 := sanitizePublicIP(p.PublicIPv6, true)
	var telemetryJSON any
	if p.Telemetry != nil {
		if pubV4 == "" {
			pubV4 = sanitizePublicIP(p.Telemetry.PublicIPv4, false)
		}
		if pubV6 == "" {
			pubV6 = sanitizePublicIP(p.Telemetry.PublicIPv6, true)
		}
		if pubV4 != "" {
			p.Telemetry.PublicIPv4 = pubV4
			p.Telemetry.HasIPv4 = true
		}
		if pubV6 != "" {
			p.Telemetry.PublicIPv6 = pubV6
			p.Telemetry.HasIPv6 = true
		}
		if len(p.TelemetryBatch) > 0 {
			batch := p.TelemetryBatch
			if len(batch) > 60 {
				batch = batch[len(batch)-60:]
			}
			if s.metrics != nil {
				samples := make([]metrics.TelemetrySample, 0, len(batch))
				healthRaw := make([]metrics.HealthSample, 0, len(batch))
				for i := range batch {
					tk := &batch[i]
					ts := tk.TS
					if ts <= 0 {
						ts = time.Now().UTC().Unix()
						tk.TS = ts
					}
					samples = append(samples, metrics.TelemetrySample{
						NodeID:           id,
						TS:               ts,
						CPUPercent:       tk.CPUPercent,
						CPUUserPct:       tk.CPUUserPct,
						CPUSysPct:        tk.CPUSysPct,
						CPUSoftIRQPct:    tk.CPUSoftIRQPct,
						CPUIOWaitPct:     tk.CPUIOWaitPct,
						CPUStealPct:      tk.CPUStealPct,
						CPUFreqMHz:       tk.CPUFreqMHz,
						MemPercent:       tk.MemPercent,
						DiskPercent:      tk.DiskPercent,
						ProcessCount:     tk.ProcessCount,
						NetRxBytesPerSec: tk.NetRxBytesPerSec,
						NetTxBytesPerSec: tk.NetTxBytesPerSec,
					})
					hasHealthTick := tk.CPUStealPct > 0 || tk.CPUIOWaitPct > 0 ||
						tk.PSICPUSome10 > 0 || tk.PSIMemSome10 > 0 || tk.PSIIOSome10 > 0 ||
						tk.DiskReadBps > 0 || tk.DiskWriteBps > 0 || tk.DiskReadIOPS > 0 || tk.DiskWriteIOPS > 0 ||
						tk.DiskAwaitMS > 0 || tk.DiskUtilPct > 0 ||
						tk.CPUSchedP99 > 0 || tk.MemLatNS > 0 || tk.DiskFsyncMS > 0 ||
						p.Telemetry.Health != nil
					if hasHealthTick {
						hs := metrics.HealthSample{
							NodeID:         id,
							TS:             ts,
							CPUStealPct:    tk.CPUStealPct,
							CPUIOWaitPct:   tk.CPUIOWaitPct,
							CPUSchedP99:    tk.CPUSchedP99,
							PSICPUSome10:   tk.PSICPUSome10,
							PSIMemSome10:   tk.PSIMemSome10,
							PSIMemFull10:   tk.PSIMemFull10,
							PSIIOSome10:    tk.PSIIOSome10,
							PSIIOFull10:    tk.PSIIOFull10,
							MemLatNS:       tk.MemLatNS,
							MemSwapPct:     tk.MemSwapPct,
							DiskReadBps:    tk.DiskReadBps,
							DiskWriteBps:   tk.DiskWriteBps,
							DiskReadIOPS:   tk.DiskReadIOPS,
							DiskWriteIOPS:  tk.DiskWriteIOPS,
							DiskAwaitMS:    tk.DiskAwaitMS,
							DiskUtilPct:    tk.DiskUtilPct,
							DiskReadLatMS:  tk.DiskReadLatMS,
							DiskWriteLatMS: tk.DiskWriteLatMS,
							DiskFsyncMS:    tk.DiskFsyncMS,
						}
						// Carry forward latest snapshot health values when an older agent sends ticks without health fields.
						if p.Telemetry.Health != nil && tk.CPUSchedP99 == 0 && tk.MemLatNS == 0 && tk.DiskFsyncMS == 0 &&
							tk.PSICPUSome10 == 0 && tk.PSIMemSome10 == 0 && tk.PSIIOSome10 == 0 &&
							tk.DiskReadBps == 0 && tk.DiskWriteBps == 0 && tk.DiskAwaitMS == 0 && tk.DiskUtilPct == 0 {
							fb := p.Telemetry.Health.ToSample(id, ts)
							hs.CPUSchedJitter = fb.CPUSchedJitter
							hs.CPUSchedP99 = fb.CPUSchedP99
							hs.PSICPUSome10 = fb.PSICPUSome10
							hs.PSIMemSome10 = fb.PSIMemSome10
							hs.PSIMemFull10 = fb.PSIMemFull10
							hs.PSIIOSome10 = fb.PSIIOSome10
							hs.PSIIOFull10 = fb.PSIIOFull10
							hs.MemLatNS = fb.MemLatNS
							hs.MemSwapPct = fb.MemSwapPct
							hs.MemPgMajFaultPS = fb.MemPgMajFaultPS
							hs.MemSwapInPS = fb.MemSwapInPS
							hs.MemSwapOutPS = fb.MemSwapOutPS
							hs.DiskReadBps = fb.DiskReadBps
							hs.DiskWriteBps = fb.DiskWriteBps
							hs.DiskReadIOPS = fb.DiskReadIOPS
							hs.DiskWriteIOPS = fb.DiskWriteIOPS
							hs.DiskAwaitMS = fb.DiskAwaitMS
							hs.DiskUtilPct = fb.DiskUtilPct
							hs.DiskReadLatMS = fb.DiskReadLatMS
							hs.DiskWriteLatMS = fb.DiskWriteLatMS
							hs.DiskFsyncMS = fb.DiskFsyncMS
							tk.CPUSchedP99 = hs.CPUSchedP99
							tk.MemLatNS = hs.MemLatNS
							tk.DiskAwaitMS = hs.DiskAwaitMS
							tk.DiskUtilPct = hs.DiskUtilPct
							tk.DiskFsyncMS = hs.DiskFsyncMS
						}
						ev := p.Telemetry.Health.evaluate(hs)
						hs.OversellScore = ev.Score
						hs.OversellLevel = ev.Level
						tk.OversellScore = ev.Score
						healthRaw = append(healthRaw, hs)
					}
				}
				if err := s.metrics.RecordTelemetryBatch(ctx, samples); err != nil {
					slog.Error("遥测批次写入失败", "node_id", id, "err", err)
				}
				if len(healthRaw) > 0 {
					if err := s.metrics.RecordHealthRawBatch(ctx, healthRaw); err != nil {
						slog.Error("健康指标批次写入失败", "node_id", id, "err", err)
					}
				}
				var hostRxSum, hostTxSum int64
				for _, tk := range batch {
					hostRxSum += int64(tk.NetRxBytesPerSec)
					hostTxSum += int64(tk.NetTxBytesPerSec)
				}
				if hostRxSum > 0 || hostTxSum > 0 {
					s.metrics.BufferTraffic(metrics.TrafficDelta{
						NodeID:      id,
						TS:          time.Now().UTC().Unix(),
						HostRxDelta: hostRxSum,
						HostTxDelta: hostTxSum,
					})
				}
			}
			p.Telemetry.RecentTicks = batch[max(0, len(batch)-10):]
		} else if s.metrics != nil {
			_ = s.metrics.RecordTelemetry(ctx, metrics.TelemetrySample{
				NodeID:           id,
				TS:               time.Now().UTC().Unix(),
				CPUPercent:       p.Telemetry.CPUPercent,
				CPUFreqMHz:       p.Telemetry.CPUFreqMHz,
				MemPercent:       p.Telemetry.MemPercent,
				DiskPercent:      p.Telemetry.DiskPercent,
				ProcessCount:     p.Telemetry.ProcessCount,
				NetRxBytesPerSec: p.Telemetry.NetRxBytesPerSec,
				NetTxBytesPerSec: p.Telemetry.NetTxBytesPerSec,
			})
		}
		if p.Telemetry.Health != nil {
			nowUnix := time.Now().UTC().Unix()
			hs := p.Telemetry.Health.ToSample(id, nowUnix)
			ev := p.Telemetry.Health.evaluate(hs)
			p.Telemetry.Health.ApplyOversell(ev)
			hs.OversellScore = ev.Score
			hs.OversellLevel = ev.Level
			if s.metrics != nil {
				_ = s.metrics.RecordHealthSample(ctx, hs)
				if len(p.TelemetryBatch) == 0 {
					_ = s.metrics.RecordHealthRawBatch(ctx, []metrics.HealthSample{hs})
				}
			}
		}
		if b, err := json.Marshal(p.Telemetry); err == nil {
			telemetryJSON = string(b)
		}
	}
	return s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
		UPDATE agent_nodes SET
			work_state = ?, probe_ready = ?, tcp_ready = ?, quic_ready = ?,
			quic_alpn = ?,
			quic_error = ?,
			public_ipv4 = CASE WHEN ? <> '' THEN ? ELSE public_ipv4 END,
			public_ipv6 = CASE WHEN ? <> '' THEN ? ELSE public_ipv6 END,
			config_applied_version = CASE WHEN ? BETWEEN config_applied_version AND config_version AND config_sync_error = '' THEN ? ELSE config_applied_version END,
			telemetry_json = COALESCE(?,telemetry_json), last_heartbeat_at = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND disabled = 0
	`, ws, boolToInt(p.ProbeReady), boolToInt(tcpReady), boolToInt(quicReady),
			strings.TrimSpace(p.QUICALPN), strings.TrimSpace(p.QUICError),
			pubV4, pubV4, pubV6, pubV6, p.ConfigAppliedVersion, p.ConfigAppliedVersion,
			telemetryJSON, nowStr, strings.TrimSpace(p.LastError), nowStr, id)
		return err
	})
}

func (s *Service) RecordConfigAck(ctx context.Context, id int64, p ConfigAckPayload) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			config_applied_version = CASE WHEN ? = '' THEN config_version ELSE config_applied_version END,
			config_synced_at = ?,
			config_sync_error = ?,
			probe_ready = ?,
			tcp_ready = ?,
			quic_ready = ?,
			quic_alpn = ?,
			quic_error = ?,
			last_heartbeat_at = ?,
			updated_at = ?
		WHERE id = ? AND config_version = ? AND disabled = 0
	`, strings.TrimSpace(p.Error), nowStr, strings.TrimSpace(p.Error),
		boolToInt(p.ProbeReady), boolToInt(p.TCPReady), boolToInt(p.QUICReady),
		strings.TrimSpace(p.QUICALPN), strings.TrimSpace(p.QUICError),
		nowStr, nowStr, id, p.ConfigVersion)
	return err
}

var updateURL = regexp.MustCompile(`(?i)https?://[^\s"']+`)

func cleanUpdateMessage(message string) string {
	text := updateURL.ReplaceAllStringFunc(strings.TrimSpace(message), func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "[URL]"
		}
		if strings.HasSuffix(u.Path, "/SHA256SUMS") {
			return u.Hostname() + "/SHA256SUMS"
		}
		return u.Hostname()
	})
	if len(text) > 512 {
		runes := []rune(text)
		return string(runes[:min(512, len(runes))])
	}
	return text
}

func (s *Service) RecordUpdateStatus(ctx context.Context, id int64, p UpdateStatusPayload) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	st := strings.TrimSpace(p.State)
	switch st {
	case "checking", "downloading", "applying", "failed", "succeeded", "up_to_date", "idle":
	default:
		return ErrBadInput
	}
	target := strings.TrimSpace(p.TargetVersion)
	prog := p.Progress
	if prog < 0 {
		prog = 0
	} else if prog > 100 {
		prog = 100
	}
	workState := WorkIdle
	if st == "checking" || st == "downloading" || st == "applying" {
		workState = WorkUpdating
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_nodes SET
			update_state = ?, update_progress = ?,
			update_target_version = CASE
				WHEN ? = 'failed' AND ? = '' AND update_state IN ('checking', 'downloading', 'applying') THEN update_target_version
				ELSE ? END,
			update_message = ?,
			work_state = ?, last_heartbeat_at = ?, updated_at = ?
		WHERE id = ? AND disabled = 0
	`, st, prog, st, target, target, cleanUpdateMessage(p.Message), workState, nowStr, nowStr, id)
	return err
}

func (s *Service) recentQUICSummaries(ctx context.Context) map[int64]*QUICHealthSummary {
	out := make(map[int64]*QUICHealthSummary)
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `
		SELECT source_agent_id, target_agent_id, success, connect_ms, rtt_ms, loss_rate, error_kind, created_at
		FROM agent_probe_results
		WHERE protocol = 'quic' AND created_at >= ?
		ORDER BY id DESC LIMIT 1000
	`, cutoff)
	if err == nil {
		defer rows.Close()
		type agg struct {
			runs      int
			okRuns    int
			hsSum     float64
			rttSum    float64
			rttCnt    int
			lossSum   float64
			lastErr   string
			lastProbe string
		}
		byNode := make(map[int64]*agg)
		add := func(nodeID int64, ok int, hs, rtt, loss float64, errKind, createdAt string) {
			if nodeID <= 0 {
				return
			}
			a := byNode[nodeID]
			if a == nil {
				a = &agg{}
				byNode[nodeID] = a
			}
			a.runs++
			if ok != 0 {
				a.okRuns++
				a.hsSum += hs
				if rtt > 0 {
					a.rttSum += rtt
					a.rttCnt++
				}
				a.lossSum += loss
			} else if a.lastErr == "" && errKind != "" && errKind != "ok" {
				a.lastErr = errKind
			}
			if a.lastProbe == "" {
				a.lastProbe = createdAt
			}
		}
		for rows.Next() {
			var srcID, dstID int64
			var ok int
			var hs, rtt, loss float64
			var errKind, createdAt string
			if rows.Scan(&srcID, &dstID, &ok, &hs, &rtt, &loss, &errKind, &createdAt) != nil {
				continue
			}
			add(srcID, ok, hs, rtt, loss, errKind, createdAt)
			if dstID != srcID {
				add(dstID, ok, hs, rtt, loss, errKind, createdAt)
			}
		}
		for nid, a := range byNode {
			sum := &QUICHealthSummary{
				Runs:          a.runs,
				LastErrorKind: a.lastErr,
				LastProbeAt:   a.lastProbe,
			}
			if a.runs > 0 {
				sum.SuccessRate = round2(float64(a.okRuns) * 100.0 / float64(a.runs))
			}
			if a.okRuns > 0 {
				sum.AvgHandshakeMS = round2(a.hsSum / float64(a.okRuns))
				sum.AvgLossRate = round4(a.lossSum / float64(a.okRuns))
			}
			if a.rttCnt > 0 {
				sum.AvgRTTMS = round2(a.rttSum / float64(a.rttCnt))
			}
			out[nid] = sum
		}
	}

	// Attach latest 24h PMTU QUIC 1200B status per node if available.
	pmtuRows, perr := s.db.QueryContext(ctx, `
		SELECT agent_id, detail_json
		FROM agent_diag_results
		WHERE kind = 'pmtu' AND created_at >= ?
		ORDER BY id DESC LIMIT 200
	`, cutoff)
	if perr == nil {
		defer pmtuRows.Close()
		seenPMTU := make(map[int64]bool)
		for pmtuRows.Next() {
			var aid int64
			var detailJSON string
			if pmtuRows.Scan(&aid, &detailJSON) != nil || aid <= 0 || seenPMTU[aid] {
				continue
			}
			var d map[string]map[string]any
			if json.Unmarshal([]byte(detailJSON), &d) == nil && d["pmtu"] != nil {
				if v, ok := d["pmtu"]["quic_1200_ok"].(bool); ok {
					seenPMTU[aid] = true
					sum := out[aid]
					if sum == nil {
						sum = &QUICHealthSummary{}
						out[aid] = sum
					}
					val := v
					sum.PMTU1200OK = &val
				}
			}
		}
	}
	return out
}

func (s *Service) GetAdminOverview(ctx context.Context, latestReleaseTag string) (AdminAgentOverview, error) {
	view, err := s.ListNodes(ctx)
	if err != nil {
		return AdminAgentOverview{}, err
	}
	ov := AdminAgentOverview{
		LatestReleaseTag: strings.TrimSpace(latestReleaseTag),
		Nodes:            make([]AdminAgentOverviewItem, 0, len(view.Items)),
	}
	for _, n := range view.Items {
		ov.Total++
		switch n.State {
		case StateOnline, StateUpdating:
			ov.Online++
		case StateDegraded:
			ov.Degraded++
		case StateOffline:
			ov.Offline++
		case StatePending:
			ov.Pending++
		}
		if n.QUICStatus == QUICStatusReady {
			ov.QUICReadyCount++
		}
		if n.PublicIPv4 != "" && n.PublicIPv6 != "" {
			ov.DualStackCount++
		}
		latest := ov.LatestReleaseTag
		if n.UpdateChannel == UpdateChannelPinned {
			latest = n.UpdatePinnedVersion
		}
		available := newerRelease(latest, n.Version)
		if available && n.UpdateState == "up_to_date" {
			n.UpdateState = "idle"
			n.UpdateStateLabel, n.UpdateStateTone = UpdateStateMeta(n.UpdateState)
			n.UpdateMessage = ""
		}
		ov.Nodes = append(ov.Nodes, AdminAgentOverviewItem{
			ID:                   n.ID,
			Name:                 n.Name,
			Region:               n.Region,
			OS:                   n.OS,
			Arch:                 n.Arch,
			State:                n.State,
			StateLabel:           n.StateLabel,
			StateTone:            n.StateTone,
			WorkState:            n.WorkState,
			WorkStateLabel:       n.WorkStateLabel,
			WorkStateTone:        n.WorkStateTone,
			Version:              n.Version,
			Commit:               n.Commit,
			UpdateAvailable:      available,
			AutoUpdate:           n.AutoUpdate,
			UpdateChannel:        n.UpdateChannel,
			UpdateState:          n.UpdateState,
			UpdateStateLabel:     n.UpdateStateLabel,
			UpdateStateTone:      n.UpdateStateTone,
			UpdateMessage:        n.UpdateMessage,
			UpdateTargetVersion:  n.UpdateTargetVersion,
			InstallStep:          n.InstallStep,
			InstallStepLabel:     n.InstallStepLabel,
			InstallStepTone:      n.InstallStepTone,
			InstallProgress:      n.InstallProgress,
			InstallMessage:       n.InstallMessage,
			InstallError:         n.InstallError,
			PublicIPv4:           n.PublicIPv4,
			PublicIPv6:           n.PublicIPv6,
			ProbePort:            n.ProbePort,
			TCPReady:             n.TCPReady,
			QUICReady:            n.QUICReady,
			QUICALPN:             n.QUICALPN,
			QUICError:            n.QUICError,
			QUICStatus:           n.QUICStatus,
			QUICStatusLabel:      n.QUICStatusLabel,
			QUICStatusTone:       n.QUICStatusTone,
			QUICSummary:          n.QUICSummary,
			ConfigVersion:        n.ConfigVersion,
			ConfigAppliedVersion: n.ConfigAppliedVersion,
			ConfigSyncState:      n.ConfigSyncState,
			ConfigSyncLabel:      n.ConfigSyncLabel,
			ConfigSyncTone:       n.ConfigSyncTone,
			ConfigSyncError:      n.ConfigSyncError,
			LastHeartbeatAt:      n.LastHeartbeatAt,
			LastError:            n.LastError,
		})
	}
	return ov, nil
}
