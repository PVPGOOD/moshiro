package console

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/notify"
	"moshiro/backend/internal/system"

	_ "modernc.org/sqlite"
)

const auditSchema = `
CREATE TABLE IF NOT EXISTS audit_events (
    id INTEGER PRIMARY KEY,
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);`

var auditActionLabels = map[string]string{
	"system_initialized":          "系统初始化",
	"registered":                  "注册成功",
	"register_failed":             "注册失败",
	"login":                       "登录成功",
	"login_failed":                "登录失败",
	"member_created":              "新增用户",
	"member_deleted":              "删除用户",
	"password_changed":            "修改密码",
	"profile_updated":             "更新资料",
	"update_applied":              "执行更新",
	"sensitive_request_blocked":   "敏感请求拦截",
	"update_rolled_back":          "回滚版本",
	"agent_updates_paused":        "暂停 Agent 更新",
	"agent_updates_resumed":       "恢复 Agent 更新",
	"notify_updated":              "更新通知配置",
	"traffic_day_deleted":         "删除流量日志",
	"traffic_logs_deleted":        "清理流量记录",
	"traffic_ip_auto_banned":      "自动封禁 IP",
	"traffic_ip_banned":           "封禁 IP",
	"traffic_ip_unbanned":         "解封 IP",
	"traffic_ban_policy_updated":  "更新封禁规则",
	"metrics_day_deleted":         "清空指标数据",
	"storage_compacted":           "压缩回收数据库",
	"storage_pruned":              "清理过期存储",
	"asn_cache_refreshed":         "刷新 IP/ASN 缓存",
	"storage_file_deleted":        "删除数据文件",
	"storage_legacy_cleaned":      "清理遗留文件",
	"mcp_asn_cache_refresh":       "MCP 刷新 IP/ASN 缓存",
	"mcp_storage_file_deleted":    "MCP 删除数据文件",
	"mcp_storage_legacy_cleaned":  "MCP 清理遗留文件",
	"mcp_audit_pruned":            "MCP 清理审计噪音",
	"api_key_created":             "创建 API Key",
	"api_key_updated":             "更新 API Key",
	"api_key_revoked":             "吊销 API Key",
	"mcp_config_updated":          "更新 MCP 开关",
	"mcp_tool_called":             "MCP 调用",
	"mcp_telemetry_write":         "写入节点遥测",
	"mcp_telemetry_deleted":       "删除节点遥测",
	"mcp_proc_pruned":             "清理进程快照",
	"mcp_collect_policy_updated":  "更新采集策略",
	"mcp_traffic_quota_set":       "更新流量配额",
	"mcp_traffic_footprint_reset": "重置流量核算",
	"mcp_storage_policy_set":      "更新存储策略",
	"mcp_storage_pruned":          "清理过期存储",
	"mcp_storage_compacted":       "压缩回收数据库",
	"mcp_migrate_run":             "执行遗留一键迁移",
	"agent_created":               "创建节点",
	"agent_enrolled":              "节点认领成功",
	"agent_updated":               "更新节点配置",
	"agent_token_rotated":         "重签节点令牌",
	"agent_deleted":               "删除节点",
	"agent_update_triggered":      "触发节点更新",
	"agent_update_all_triggered":  "批量触发节点更新",
	"agent_display_updated":       "更新访客展示配置",
	"agent_task_created":          "创建互测任务",
	"agent_task_updated":          "更新互测任务",
	"agent_task_run":              "触发互测任务",
	"agent_task_deleted":          "删除互测任务",
	"agent_diag_run":              "执行即时诊断",
	"agent_diag_task_created":     "创建单测任务",
	"agent_diag_task_updated":     "更新单测任务",
	"agent_diag_task_run":         "触发单测任务",
	"agent_diag_task_deleted":     "删除单测任务",
	"role_changed":                "变更角色",
}

func actionTone(action string) string {
	switch action {
	case "login", "registered", "system_initialized", "agent_enrolled":
		return "success"
	case "login_failed", "sensitive_request_blocked", "member_deleted", "update_rolled_back", "api_key_revoked", "agent_deleted", "traffic_ip_banned":
		return "danger"
	case "register_failed", "update_applied", "password_changed", "notify_updated", "traffic_day_deleted", "traffic_logs_deleted", "traffic_ip_auto_banned", "traffic_ban_policy_updated", "metrics_day_deleted", "api_key_created", "api_key_updated", "mcp_config_updated", "agent_created", "agent_updated", "agent_token_rotated", "agent_task_deleted":
		return "warning"
	default:
		return "info"
	}
}

func actionLabel(action, detail string) string {
	if action == "role_changed" {
		return "设为" + roleLabel(detail)
	}
	if label, ok := auditActionLabels[action]; ok {
		return label
	}
	return action
}

type auditEvent struct {
	ID          int64  `json:"id"`
	Action      string `json:"action"`
	ActionLabel string `json:"action_label"`
	ActionTone  string `json:"action_tone"`
	Actor       string `json:"actor"`
	Target      string `json:"target"`
	Detail      string `json:"detail"`
	IP          string `json:"ip,omitempty"`
	UA          string `json:"ua,omitempty"`
	CreatedAt   string `json:"created_at"`
	RequestID   string `json:"request_id,omitempty"`
}

type auditLog struct {
	db       *sql.DB
	onRecord func(auditEvent)
}

func (a auditLog) Record(ctx context.Context, tx *sql.Tx, event auditEvent) error {
	if event.RequestID == "" {
		event.RequestID = logging.RequestID(ctx)
	}
	if event.IP == "" || event.UA == "" {
		ip, ua := logging.Client(ctx)
		if event.IP == "" {
			event.IP = ip
		}
		if event.UA == "" {
			event.UA = ua
		}
	}
	writer := a.db.ExecContext
	if tx != nil {
		writer = tx.ExecContext
	}
	_, err := writer(ctx, `INSERT INTO audit_events (action, actor, target, detail, request_id, ip, ua) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		event.Action, event.Actor, event.Target, event.Detail, event.RequestID, event.IP, event.UA)
	if err == nil && a.onRecord != nil {
		event.ActionLabel = actionLabel(event.Action, event.Detail)
		event.ActionTone = actionTone(event.Action)
		a.onRecord(event)
	}
	return err
}

type auditPage struct {
	Events     []auditEvent `json:"events"`
	NextBefore int64        `json:"next_before,omitempty"`
}

func (a auditLog) List(ctx context.Context, before int64) (auditPage, error) {
	const pageSize = 50
	rows, err := a.db.QueryContext(ctx, `
		SELECT id, action, actor, target, detail, created_at, request_id, ip, ua
		FROM audit_events
		WHERE ? = 0 OR id < ?
		ORDER BY id DESC LIMIT ?`, before, before, pageSize+1)
	if err != nil {
		return auditPage{}, err
	}
	defer rows.Close()
	events := []auditEvent{}
	for rows.Next() {
		var event auditEvent
		if err := rows.Scan(&event.ID, &event.Action, &event.Actor, &event.Target, &event.Detail, &event.CreatedAt, &event.RequestID, &event.IP, &event.UA); err != nil {
			return auditPage{}, err
		}
		event.ActionLabel = actionLabel(event.Action, event.Detail)
		event.ActionTone = actionTone(event.Action)
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return auditPage{}, err
	}
	if len(events) > pageSize {
		return auditPage{Events: events[:pageSize], NextBefore: events[pageSize-1].ID}, nil
	}
	return auditPage{Events: events}, nil
}

func (a auditLog) Count(ctx context.Context) (int, error) {
	var count int
	err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events`).Scan(&count)
	return count, err
}

func openStore(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA journal_size_limit = 4194304; PRAGMA foreign_keys = ON;` + memberSchema + auditSchema + system.Schema + sessionSchema + notify.Schema + apikey.Schema + agent.Schema + agent.ResultsSchema + agent.DiagSchema); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateStore(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrateStore(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version < 1 {
		if _, err := tx.Exec(`
			ALTER TABLE audit_events ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
			PRAGMA user_version = 1;`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(`
			ALTER TABLE members ADD COLUMN email TEXT NOT NULL DEFAULT '';
			ALTER TABLE members ADD COLUMN email_verified_at TEXT NOT NULL DEFAULT '';
			CREATE UNIQUE INDEX IF NOT EXISTS idx_members_email ON members(email) WHERE email <> '';
			INSERT OR IGNORE INTO system_state (id, state) VALUES (1, 'initializing');
			PRAGMA user_version = 2;`); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.Exec(sessionSchema + `PRAGMA user_version = 3;`); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.Exec(`
			ALTER TABLE audit_events ADD COLUMN ip TEXT NOT NULL DEFAULT '';
			ALTER TABLE audit_events ADD COLUMN ua TEXT NOT NULL DEFAULT '';
			PRAGMA user_version = 4;`); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err := tx.Exec(notify.Schema + `PRAGMA user_version = 5;`); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err := tx.Exec(apikey.Schema + `PRAGMA user_version = 6;`); err != nil {
			return err
		}
	}
	if version < 7 {
		if _, err := tx.Exec(agent.Schema + agent.ResultsSchema + `PRAGMA user_version = 7;`); err != nil {
			return err
		}
	}
	if version < 8 {
		existing := make(map[string]bool)
		rows, err := tx.Query(`PRAGMA table_info(agent_nodes)`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			existing[name] = true
		}
		rows.Close()
		for _, col := range []string{"build_time", "go_version", "runtime_mode"} {
			if !existing[col] {
				if _, err := tx.Exec(`ALTER TABLE agent_nodes ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 8;`); err != nil {
			return err
		}
	}
	if version < 9 {
		addCols := func(table string, cols map[string]string) error {
			existing := make(map[string]bool)
			rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var cid int
				var name, ctype string
				var notnull, pk int
				var dflt sql.NullString
				if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
					rows.Close()
					return err
				}
				existing[name] = true
			}
			rows.Close()
			for col, def := range cols {
				if !existing[col] {
					if _, err := tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + col + ` ` + def); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := addCols("agent_nodes", map[string]string{
			"auto_update":           "INTEGER NOT NULL DEFAULT 1",
			"probe_ready":           "INTEGER NOT NULL DEFAULT 0",
			"update_state":          "TEXT NOT NULL DEFAULT ''",
			"update_progress":       "INTEGER NOT NULL DEFAULT 0",
			"update_target_version": "TEXT NOT NULL DEFAULT ''",
			"update_message":        "TEXT NOT NULL DEFAULT ''",
			"telemetry_json":        "TEXT NOT NULL DEFAULT ''",
			"display_fields_json":   "TEXT NOT NULL DEFAULT ''",
		}); err != nil {
			return err
		}
		// Rebuild agent_probe_results to add rich H1/H2/H3 columns and UNIQUE(attempt_id, protocol, direction).
		if _, err := tx.Exec(`
			DROP TABLE IF EXISTS agent_probe_results;
		` + agent.ResultsSchema + `
			PRAGMA user_version = 9;
		`); err != nil {
			return err
		}
	}
	if version < 10 {
		hasIPFamily := false
		rows, err := tx.Query(`PRAGMA table_info(agent_tasks)`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			if name == "ip_family" {
				hasIPFamily = true
			}
		}
		rows.Close()
		if !hasIPFamily {
			if _, err := tx.Exec(`ALTER TABLE agent_tasks ADD COLUMN ip_family TEXT NOT NULL DEFAULT 'auto'`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(agent.DiagSchema + `PRAGMA user_version = 10;`); err != nil {
			return err
		}
	}
	if version < 11 {
		existing := make(map[string]bool)
		rows, err := tx.Query(`PRAGMA table_info(agent_nodes)`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			existing[name] = true
		}
		rows.Close()
		newCols := map[string]string{
			"probe_host_v4":             "TEXT NOT NULL DEFAULT ''",
			"probe_host_v6":             "TEXT NOT NULL DEFAULT ''",
			"config_version":            "INTEGER NOT NULL DEFAULT 1",
			"config_applied_version":    "INTEGER NOT NULL DEFAULT 0",
			"config_synced_at":          "TEXT NOT NULL DEFAULT ''",
			"config_sync_error":         "TEXT NOT NULL DEFAULT ''",
			"update_check_interval_min": "INTEGER NOT NULL DEFAULT 360",
			"update_channel":            "TEXT NOT NULL DEFAULT 'stable'",
			"update_pinned_version":     "TEXT NOT NULL DEFAULT ''",
			"update_download_base":      "TEXT NOT NULL DEFAULT ''",
			"tcp_ready":                 "INTEGER NOT NULL DEFAULT 0",
			"quic_ready":                "INTEGER NOT NULL DEFAULT 0",
			"quic_alpn":                 "TEXT NOT NULL DEFAULT ''",
			"quic_error":                "TEXT NOT NULL DEFAULT ''",
			"public_ipv4":               "TEXT NOT NULL DEFAULT ''",
			"public_ipv6":               "TEXT NOT NULL DEFAULT ''",
		}
		for col, def := range newCols {
			if !existing[col] {
				if _, err := tx.Exec(`ALTER TABLE agent_nodes ADD COLUMN ` + col + ` ` + def); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 11;`); err != nil {
			return err
		}
	}
	if version < 12 {
		addCols := func(table string, cols map[string]string) error {
			existing := make(map[string]bool)
			rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var cid int
				var name, ctype string
				var notnull, pk int
				var dflt sql.NullString
				if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
					rows.Close()
					return err
				}
				existing[name] = true
			}
			rows.Close()
			for col, def := range cols {
				if !existing[col] {
					if _, err := tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + col + ` ` + def); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := addCols("agent_nodes", map[string]string{
			"telemetry_sample_sec": "INTEGER NOT NULL DEFAULT 1",
			"telemetry_report_sec": "INTEGER NOT NULL DEFAULT 3",
			"light_report_sec":     "INTEGER NOT NULL DEFAULT 3",
		}); err != nil {
			return err
		}
		if err := addCols("agent_tasks", map[string]string{
			"light_enabled":       "INTEGER NOT NULL DEFAULT 1",
			"light_interval_sec":  "INTEGER NOT NULL DEFAULT 1",
			"light_payload_bytes": "INTEGER NOT NULL DEFAULT 64",
			"bulk_enabled":        "INTEGER NOT NULL DEFAULT 1",
			"task_token":          "TEXT NOT NULL DEFAULT ''",
		}); err != nil {
			return err
		}
		// Migrate legacy H1/H2/H3 mutual protocol defaults to clean TCP + QUIC.
		_, _ = tx.Exec(`UPDATE agent_nodes SET protocols_json = '["tcp","tls","quic"]' WHERE protocols_json LIKE '%h1%' OR protocols_json LIKE '%h2%' OR protocols_json LIKE '%h3%'`)
		_, _ = tx.Exec(`UPDATE agent_tasks SET protocol = 'tcp_quic' WHERE protocol IN ('all', 'h1', 'h2', 'h3')`)
		if _, err := tx.Exec(`PRAGMA user_version = 12;`); err != nil {
			return err
		}
	}
	if version < 13 {
		existing := make(map[string]bool)
		rows, err := tx.Query(`PRAGMA table_info(agent_nodes)`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			existing[name] = true
		}
		rows.Close()
		cols := map[string]string{
			"install_step":              "TEXT NOT NULL DEFAULT ''",
			"install_progress":          "INTEGER NOT NULL DEFAULT 0",
			"install_message":           "TEXT NOT NULL DEFAULT ''",
			"install_error":             "TEXT NOT NULL DEFAULT ''",
			"install_updated_at":        "TEXT NOT NULL DEFAULT ''",
			"install_deadline_at":       "TEXT NOT NULL DEFAULT ''",
			"install_report_hash":       "TEXT NOT NULL DEFAULT ''",
			"install_report_expires_at": "TEXT NOT NULL DEFAULT ''",
		}
		for col, def := range cols {
			if !existing[col] {
				if _, err := tx.Exec(`ALTER TABLE agent_nodes ADD COLUMN ` + col + ` ` + def); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 13;`); err != nil {
			return err
		}
	}
	if version < 14 {
		existing := make(map[string]bool)
		rows, err := tx.Query(`PRAGMA table_info(agent_nodes)`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			existing[name] = true
		}
		rows.Close()
		cols := map[string]string{
			"cpu_freq_enabled": "INTEGER NOT NULL DEFAULT 1",
			"proc_sample_sec":  "INTEGER NOT NULL DEFAULT 60",
			"proc_top_k":       "INTEGER NOT NULL DEFAULT 10",
		}
		for col, def := range cols {
			if !existing[col] {
				if _, err := tx.Exec(`ALTER TABLE agent_nodes ADD COLUMN ` + col + ` ` + def); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 14;`); err != nil {
			return err
		}
	}
	if version < 15 {
		rows, err := tx.Query(`PRAGMA table_info(agent_nodes)`)
		if err != nil {
			return err
		}
		hasCol := false
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			if name == "health_probe_sec" {
				hasCol = true
			}
		}
		rows.Close()
		if !hasCol {
			if _, err := tx.Exec(`ALTER TABLE agent_nodes ADD COLUMN health_probe_sec INTEGER NOT NULL DEFAULT 300`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`PRAGMA user_version = 15;`); err != nil {
			return err
		}
	}
	if version < 16 {
		for _, col := range []string{"proc_live", "proc_cmd", "proc_history"} {
			var exists bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('agent_nodes') WHERE name=?)", col).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if _, err := tx.Exec("ALTER TABLE agent_nodes ADD COLUMN " + col + " INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec("PRAGMA user_version = 16"); err != nil {
			return err
		}
	}
	if version < 17 {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('agent_nodes') WHERE name='github_mirror')").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec("ALTER TABLE agent_nodes ADD COLUMN github_mirror TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("PRAGMA user_version = 17"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
