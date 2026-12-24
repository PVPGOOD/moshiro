package console

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"moshiro/backend/internal/logging"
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
	"system_initialized":    "系统初始化",
	"registered":            "注册账号",
	"login":                 "登录",
	"member_created":        "新增用户",
	"member_deleted":        "删除用户",
	"password_changed":      "修改密码",
	"profile_updated":       "更新资料",
	"update_applied":        "执行更新",
	"update_rolled_back":    "回滚版本",
	"agent_updates_paused":  "暂停 Agent 更新",
	"agent_updates_resumed": "恢复 Agent 更新",
	"role_changed":          "变更角色",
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
	Actor       string `json:"actor"`
	Target      string `json:"target"`
	Detail      string `json:"detail"`
	CreatedAt   string `json:"created_at"`
	RequestID   string `json:"request_id,omitempty"`
}

type auditLog struct{ db *sql.DB }

func (a auditLog) Record(ctx context.Context, tx *sql.Tx, event auditEvent) error {
	if event.RequestID == "" {
		event.RequestID = logging.RequestID(ctx)
	}
	writer := a.db.ExecContext
	if tx != nil {
		writer = tx.ExecContext
	}
	_, err := writer(ctx, `INSERT INTO audit_events (action, actor, target, detail, request_id) VALUES (?, ?, ?, ?, ?)`,
		event.Action, event.Actor, event.Target, event.Detail, event.RequestID)
	return err
}

type auditPage struct {
	Events     []auditEvent `json:"events"`
	NextBefore int64        `json:"next_before,omitempty"`
}

func (a auditLog) List(ctx context.Context, before int64) (auditPage, error) {
	const pageSize = 50
	rows, err := a.db.QueryContext(ctx, `
		SELECT id, action, actor, target, detail, created_at, request_id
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
		if err := rows.Scan(&event.ID, &event.Action, &event.Actor, &event.Target, &event.Detail, &event.CreatedAt, &event.RequestID); err != nil {
			return auditPage{}, err
		}
		event.ActionLabel = actionLabel(event.Action, event.Detail)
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
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;` + memberSchema + auditSchema + system.Schema + sessionSchema); err != nil {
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
	return tx.Commit()
}
