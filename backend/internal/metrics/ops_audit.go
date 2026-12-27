package metrics

import (
	"context"
	"encoding/json"
	"sort"
	"time"
)

type OpsEvent struct {
	ID              int64          `json:"id"`
	NodeID          int64          `json:"node_id"`
	TS              int64          `json:"ts"`
	ActorKey        string         `json:"actor_key,omitempty"`
	Action          string         `json:"action"` // pkg_upgrade | shell_exec | shell_reboot
	Target          string         `json:"target,omitempty"`
	DryRun          bool           `json:"dry_run,omitempty"`
	OK              bool           `json:"ok"`
	ExitCode        int            `json:"exit_code"`
	DurationMS      int64          `json:"duration_ms"`
	RebootTriggered bool           `json:"reboot_triggered,omitempty"`
	Summary         string         `json:"summary,omitempty"`
	Detail          map[string]any `json:"detail,omitempty"`
}

type AuthMinute struct {
	NodeID      int64          `json:"node_id,omitempty"`
	TS          int64          `json:"ts"`
	SSHFailed   int            `json:"ssh_failed"`
	SSHAccepted int            `json:"ssh_accepted"`
	SudoCount   int            `json:"sudo_count"`
	TopIPs      map[string]int `json:"top_ips,omitempty"`
	TopUsers    map[string]int `json:"top_users,omitempty"`
}

type DriftEvent struct {
	ID      int64  `json:"id,omitempty"`
	NodeID  int64  `json:"node_id,omitempty"`
	TS      int64  `json:"ts"`
	Kind    string `json:"kind"` // port | service | file_hash
	Subject string `json:"subject"`
	Action  string `json:"action"` // added | removed | changed
	OldVal  string `json:"old_val,omitempty"`
	NewVal  string `json:"new_val,omitempty"`
}

type KernelEvent struct {
	ID       int64  `json:"id,omitempty"`
	NodeID   int64  `json:"node_id,omitempty"`
	TS       int64  `json:"ts"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type PkgInventory struct {
	ID                   int64             `json:"id,omitempty"`
	NodeID               int64             `json:"node_id,omitempty"`
	TS                   int64             `json:"ts"`
	PkgManager           string            `json:"pkg_manager"`
	DistroID             string            `json:"distro_id,omitempty"`
	DistroVersion        string            `json:"distro_version,omitempty"`
	RebootRequired       bool              `json:"reboot_required"`
	RebootPackages       []string          `json:"reboot_packages,omitempty"`
	PendingSecurityCount int               `json:"pending_security_count"`
	Versions             map[string]string `json:"versions"`
}

type AuditTimelineItem struct {
	TS       int64          `json:"ts"`
	Source   string         `json:"source"` // ops | auth | drift | kernel | anomaly
	Kind     string         `json:"kind"`
	Severity string         `json:"severity"`
	Summary  string         `json:"summary"`
	Detail   map[string]any `json:"detail,omitempty"`
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) RecordOpsEvent(ctx context.Context, ev OpsEvent) (int64, error) {
	if s == nil || ev.NodeID <= 0 || ev.Action == "" {
		return 0, nil
	}
	if ev.TS <= 0 {
		ev.TS = time.Now().UTC().Unix()
	}
	detailJSON := "{}"
	if len(ev.Detail) > 0 {
		if b, err := json.Marshal(ev.Detail); err == nil {
			detailJSON = string(b)
		}
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO node_ops_events (
			node_id, ts, actor_key, action, target, dry_run, ok, exit_code, duration_ms, reboot_triggered, summary, detail_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, ev.NodeID, ev.TS, ev.ActorKey, ev.Action, ev.Target, boolInt(ev.DryRun), boolInt(ev.OK), ev.ExitCode, ev.DurationMS, boolInt(ev.RebootTriggered), ev.Summary, detailJSON)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) QueryOpsEvents(ctx context.Context, nodeID, fromTS, toTS int64, action string, limit int) ([]OpsEvent, error) {
	if s == nil {
		return []OpsEvent{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, node_id, ts, actor_key, action, target, dry_run, ok, exit_code, duration_ms, reboot_triggered, summary, detail_json
		FROM node_ops_events WHERE ts >= ? AND ts <= ?`
	args := []any{fromTS, toTS}
	if nodeID > 0 {
		q += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	if action != "" {
		q += ` AND action = ?`
		args = append(args, action)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OpsEvent{}
	for rows.Next() {
		var ev OpsEvent
		var dryRun, okInt, rebootInt int
		var detailJSON string
		if err := rows.Scan(&ev.ID, &ev.NodeID, &ev.TS, &ev.ActorKey, &ev.Action, &ev.Target, &dryRun, &okInt, &ev.ExitCode, &ev.DurationMS, &rebootInt, &ev.Summary, &detailJSON); err != nil {
			return nil, err
		}
		ev.DryRun = dryRun != 0
		ev.OK = okInt != 0
		ev.RebootTriggered = rebootInt != 0
		if detailJSON != "" && detailJSON != "{}" {
			_ = json.Unmarshal([]byte(detailJSON), &ev.Detail)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) RecordAuthMinutes(ctx context.Context, nodeID int64, items []AuthMinute) error {
	if s == nil || nodeID <= 0 || len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO node_auth_minutely (node_id, bucket_ts, ssh_failed, ssh_accepted, sudo_count, top_ips_json, top_users_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, bucket_ts) DO UPDATE SET
			ssh_failed = ssh_failed + excluded.ssh_failed,
			ssh_accepted = ssh_accepted + excluded.ssh_accepted,
			sudo_count = sudo_count + excluded.sudo_count,
			top_ips_json = CASE WHEN excluded.top_ips_json <> '{}' THEN excluded.top_ips_json ELSE top_ips_json END,
			top_users_json = CASE WHEN excluded.top_users_json <> '{}' THEN excluded.top_users_json ELSE top_users_json END
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		bts := truncateMinute(it.TS)
		ipsJSON, usersJSON := "{}", "{}"
		if len(it.TopIPs) > 0 {
			if b, err := json.Marshal(it.TopIPs); err == nil {
				ipsJSON = string(b)
			}
		}
		if len(it.TopUsers) > 0 {
			if b, err := json.Marshal(it.TopUsers); err == nil {
				usersJSON = string(b)
			}
		}
		if _, err := stmt.ExecContext(ctx, nodeID, bts, it.SSHFailed, it.SSHAccepted, it.SudoCount, ipsJSON, usersJSON); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) QueryAuthMinutely(ctx context.Context, nodeID, fromTS, toTS, stepSec int64) ([]AuthMinute, error) {
	if s == nil || nodeID <= 0 {
		return []AuthMinute{}, nil
	}
	if stepSec < MinuteSeconds {
		stepSec = MinuteSeconds
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, ssh_failed, ssh_accepted, sudo_count, top_ips_json, top_users_json
		FROM node_auth_minutely
		WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, nodeID, truncateMinute(fromTS), toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byTS := make(map[int64]*AuthMinute)
	for rows.Next() {
		var ts int64
		var failed, accepted, sudoCnt int
		var ipsJSON, usersJSON string
		if err := rows.Scan(&ts, &failed, &accepted, &sudoCnt, &ipsJSON, &usersJSON); err != nil {
			return nil, err
		}
		k := ts - (ts % stepSec)
		a := byTS[k]
		if a == nil {
			a = &AuthMinute{NodeID: nodeID, TS: k}
			byTS[k] = a
		}
		a.SSHFailed += failed
		a.SSHAccepted += accepted
		a.SudoCount += sudoCnt
		if ipsJSON != "" && ipsJSON != "{}" {
			var m map[string]int
			if json.Unmarshal([]byte(ipsJSON), &m) == nil && len(m) > 0 {
				if a.TopIPs == nil {
					a.TopIPs = make(map[string]int)
				}
				for ip, c := range m {
					a.TopIPs[ip] += c
				}
			}
		}
		if usersJSON != "" && usersJSON != "{}" {
			var m map[string]int
			if json.Unmarshal([]byte(usersJSON), &m) == nil && len(m) > 0 {
				if a.TopUsers == nil {
					a.TopUsers = make(map[string]int)
				}
				for u, c := range m {
					a.TopUsers[u] += c
				}
			}
		}
	}
	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]AuthMinute, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byTS[k])
	}
	return out, rows.Err()
}

func (s *Store) RecordDriftEvents(ctx context.Context, nodeID int64, items []DriftEvent) error {
	if s == nil || nodeID <= 0 || len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO node_drift_events (node_id, ts, kind, subject, action, old_val, new_val)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		ts := it.TS
		if ts <= 0 {
			ts = time.Now().UTC().Unix()
		}
		if _, err := stmt.ExecContext(ctx, nodeID, ts, it.Kind, it.Subject, it.Action, it.OldVal, it.NewVal); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) QueryDriftEvents(ctx context.Context, nodeID, fromTS, toTS int64, kind string, limit int) ([]DriftEvent, error) {
	if s == nil {
		return []DriftEvent{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT id, node_id, ts, kind, subject, action, old_val, new_val
		FROM node_drift_events WHERE ts >= ? AND ts <= ?`
	args := []any{fromTS, toTS}
	if nodeID > 0 {
		q += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DriftEvent{}
	for rows.Next() {
		var ev DriftEvent
		if err := rows.Scan(&ev.ID, &ev.NodeID, &ev.TS, &ev.Kind, &ev.Subject, &ev.Action, &ev.OldVal, &ev.NewVal); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) RecordKernelEvents(ctx context.Context, nodeID int64, items []KernelEvent) error {
	if s == nil || nodeID <= 0 || len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO node_kernel_events (node_id, ts, kind, severity, message)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		ts := it.TS
		if ts <= 0 {
			ts = time.Now().UTC().Unix()
		}
		if _, err := stmt.ExecContext(ctx, nodeID, ts, it.Kind, it.Severity, it.Message); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) QueryKernelEvents(ctx context.Context, nodeID, fromTS, toTS int64, kind string, limit int) ([]KernelEvent, error) {
	if s == nil {
		return []KernelEvent{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT id, node_id, ts, kind, severity, message
		FROM node_kernel_events WHERE ts >= ? AND ts <= ?`
	args := []any{fromTS, toTS}
	if nodeID > 0 {
		q += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KernelEvent{}
	for rows.Next() {
		var ev KernelEvent
		if err := rows.Scan(&ev.ID, &ev.NodeID, &ev.TS, &ev.Kind, &ev.Severity, &ev.Message); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) RecordPkgInventory(ctx context.Context, inv PkgInventory) error {
	if s == nil || inv.NodeID <= 0 {
		return nil
	}
	if inv.TS <= 0 {
		inv.TS = time.Now().UTC().Unix()
	}
	rpJSON, vJSON := "[]", "{}"
	if len(inv.RebootPackages) > 0 {
		if b, err := json.Marshal(inv.RebootPackages); err == nil {
			rpJSON = string(b)
		}
	}
	if len(inv.Versions) > 0 {
		if b, err := json.Marshal(inv.Versions); err == nil {
			vJSON = string(b)
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO node_pkg_inventory (
			node_id, ts, pkg_manager, distro_id, distro_version, reboot_required, reboot_packages_json, pending_security_count, versions_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, inv.NodeID, inv.TS, inv.PkgManager, inv.DistroID, inv.DistroVersion, boolInt(inv.RebootRequired), rpJSON, inv.PendingSecurityCount, vJSON)
	return err
}

func (s *Store) QueryPkgInventory(ctx context.Context, nodeID, fromTS, toTS int64, limit int) ([]PkgInventory, error) {
	if s == nil {
		return []PkgInventory{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, node_id, ts, pkg_manager, distro_id, distro_version, reboot_required, reboot_packages_json, pending_security_count, versions_json
		FROM node_pkg_inventory WHERE ts >= ? AND ts <= ?`
	args := []any{fromTS, toTS}
	if nodeID > 0 {
		q += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PkgInventory{}
	for rows.Next() {
		var inv PkgInventory
		var rInt int
		var rpJSON, vJSON string
		if err := rows.Scan(&inv.ID, &inv.NodeID, &inv.TS, &inv.PkgManager, &inv.DistroID, &inv.DistroVersion, &rInt, &rpJSON, &inv.PendingSecurityCount, &vJSON); err != nil {
			return nil, err
		}
		inv.RebootRequired = rInt != 0
		if rpJSON != "" && rpJSON != "[]" {
			_ = json.Unmarshal([]byte(rpJSON), &inv.RebootPackages)
		}
		if vJSON != "" {
			_ = json.Unmarshal([]byte(vJSON), &inv.Versions)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// QueryAuditTimeline merges ops events, auth spikes, drift events, kernel anomalies, and resource anomalies
// into one chronological minute-level timeline for single-call retrospective auditing.
func (s *Store) QueryAuditTimeline(ctx context.Context, nodeID, fromTS, toTS int64, limit int) ([]AuditTimelineItem, error) {
	if s == nil || nodeID <= 0 {
		return []AuditTimelineItem{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	items := []AuditTimelineItem{}

	if ops, err := s.QueryOpsEvents(ctx, nodeID, fromTS, toTS, "", limit); err == nil {
		for _, ev := range ops {
			sev := "info"
			if !ev.OK {
				sev = "warning"
			}
			if ev.RebootTriggered {
				sev = "warning"
			}
			items = append(items, AuditTimelineItem{
				TS:       ev.TS,
				Source:   "ops",
				Kind:     ev.Action,
				Severity: sev,
				Summary:  ev.Summary,
				Detail: map[string]any{
					"actor_key":        ev.ActorKey,
					"target":           ev.Target,
					"dry_run":          ev.DryRun,
					"ok":               ev.OK,
					"exit_code":        ev.ExitCode,
					"duration_ms":      ev.DurationMS,
					"reboot_triggered": ev.RebootTriggered,
				},
			})
		}
	}
	if auth, err := s.QueryAuthMinutely(ctx, nodeID, fromTS, toTS, MinuteSeconds); err == nil {
		for _, m := range auth {
			if m.SSHFailed == 0 && m.SSHAccepted == 0 && m.SudoCount == 0 {
				continue
			}
			sev := "info"
			if m.SSHFailed >= 10 {
				sev = "warning"
			}
			items = append(items, AuditTimelineItem{
				TS:       m.TS,
				Source:   "auth",
				Kind:     "auth_minute",
				Severity: sev,
				Summary:  "SSH/sudo 认证活动",
				Detail: map[string]any{
					"ssh_failed":   m.SSHFailed,
					"ssh_accepted": m.SSHAccepted,
					"sudo_count":   m.SudoCount,
					"top_ips":      m.TopIPs,
					"top_users":    m.TopUsers,
				},
			})
		}
	}
	if drifts, err := s.QueryDriftEvents(ctx, nodeID, fromTS, toTS, "", limit); err == nil {
		for _, d := range drifts {
			sev := "info"
			if d.Kind == "file_hash" || (d.Kind == "port" && d.Action == "added") {
				sev = "warning"
			}
			items = append(items, AuditTimelineItem{
				TS:       d.TS,
				Source:   "drift",
				Kind:     d.Kind + "_" + d.Action,
				Severity: sev,
				Summary:  d.Subject,
				Detail: map[string]any{
					"old_val": d.OldVal,
					"new_val": d.NewVal,
				},
			})
		}
	}
	if kevs, err := s.QueryKernelEvents(ctx, nodeID, fromTS, toTS, "", limit); err == nil {
		for _, k := range kevs {
			items = append(items, AuditTimelineItem{
				TS:       k.TS,
				Source:   "kernel",
				Kind:     k.Kind,
				Severity: k.Severity,
				Summary:  k.Message,
			})
		}
	}
	if anoms, err := s.QueryAnomalyEvents(ctx, nodeID, fromTS, toTS, "", limit); err == nil {
		for _, a := range anoms {
			items = append(items, AuditTimelineItem{
				TS:       a.TS,
				Source:   "anomaly",
				Kind:     a.Kind,
				Severity: a.Severity,
				Summary:  a.Reason,
				Detail: map[string]any{
					"peak_value": a.PeakValue,
					"cpu_pct":    a.CPUPct,
					"mem_pct":    a.MemPct,
				},
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].TS > items[j].TS })
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}
