package system

import (
	"context"
	"database/sql"
	"errors"
)

// System lifecycle states. Additional states (updating, maintenance, degraded)
// are reserved for operational workflows.
const (
	StateInitializing = "initializing"
	StateHealthy      = "healthy"
	StateUpdating     = "updating"
	StateMaintenance  = "maintenance"
	StateDegraded     = "degraded"
)

const Schema = `
CREATE TABLE IF NOT EXISTS system_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    state TEXT NOT NULL DEFAULT 'initializing',
    admin_origin TEXT NOT NULL DEFAULT '',
    display_origin TEXT NOT NULL DEFAULT '',
    initialized_at TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);`

var ErrAlreadyInitialized = errors.New("system is already initialized")

var stateLabels = map[string]string{
	StateInitializing: "等待管理员完成首次设置",
	StateHealthy:      "正常",
	StateUpdating:     "更新中",
	StateMaintenance:  "维护中",
	StateDegraded:     "降级",
}

// StateLabel returns the canonical display label for a system lifecycle state.
func StateLabel(state string) string {
	if label, ok := stateLabels[state]; ok {
		return label
	}
	return state
}

type Status struct {
	State         string `json:"state"`
	StateLabel    string `json:"state_label"`
	AdminOrigin   string `json:"admin_origin,omitempty"`
	DisplayOrigin string `json:"display_origin,omitempty"`
	InitializedAt string `json:"initialized_at,omitempty"`
}

type Store struct {
	db *sql.DB
}

func (s Store) EnsureDefault(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO system_state (id, state) VALUES (1, ?)`, StateInitializing)
	return err
}

func (s Store) Load(ctx context.Context) (Status, error) {
	var st Status
	err := s.db.QueryRowContext(ctx, `
		SELECT state, admin_origin, display_origin, initialized_at
		FROM system_state WHERE id = 1`).Scan(&st.State, &st.AdminOrigin, &st.DisplayOrigin, &st.InitializedAt)
	st.StateLabel = StateLabel(st.State)
	return st, err
}

func (s Store) CompleteInitialization(ctx context.Context, tx *sql.Tx, adminOrigin, displayOrigin string) error {
	result, err := tx.ExecContext(ctx, `
		UPDATE system_state
		SET state = ?, admin_origin = ?, display_origin = ?,
		    initialized_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'),
		    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		WHERE id = 1 AND state = ?`,
		StateHealthy, adminOrigin, displayOrigin, StateInitializing)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrAlreadyInitialized
	}
	return nil
}
