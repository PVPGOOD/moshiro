package console

import (
	"database/sql"
	"errors"
	"time"
)

const sessionSchema = `
CREATE TABLE IF NOT EXISTS sessions (
    token TEXT PRIMARY KEY,
    data BLOB NOT NULL,
    expiry REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_expiry ON sessions(expiry);`

// sqliteSessionStore adapts SQLite to scs.Store so remembered sessions survive restarts.
type sqliteSessionStore struct {
	db *sql.DB
}

func (s sqliteSessionStore) Find(token string) ([]byte, bool, error) {
	var data []byte
	now := float64(time.Now().UnixNano()) / 1e9
	err := s.db.QueryRow(`SELECT data FROM sessions WHERE token = ? AND expiry > ?`, token, now).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s sqliteSessionStore) Commit(token string, data []byte, expiry time.Time) error {
	now := float64(time.Now().UnixNano()) / 1e9
	exp := float64(expiry.UnixNano()) / 1e9
	_, err := s.db.Exec(`
		INSERT INTO sessions (token, data, expiry) VALUES (?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET data = excluded.data, expiry = excluded.expiry`,
		token, data, exp)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expiry <= ?`, now)
	return nil
}

func (s sqliteSessionStore) Delete(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}
