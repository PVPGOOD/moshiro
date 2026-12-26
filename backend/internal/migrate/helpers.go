package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func fileSize(p string) int64 {
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return st.Size()
	}
	return 0
}

func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA busy_timeout = 5000;`)
	return db, nil
}

func tableExists(ctx context.Context, db *sql.DB, table string) bool {
	var cnt int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&cnt)
	return cnt > 0
}

func columnExists(ctx context.Context, db *sql.DB, table, column string) bool {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info("`+table+`")`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil && name == column {
			return true
		}
	}
	return false
}

func openSQLiteReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	q := u.Query()
	q.Set("mode", "ro")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func inspectHealth(ctx context.Context, target, path string) DBHealth {
	h := DBHealth{Target: target, Path: path, Exists: fileExists(path)}
	if !h.Exists {
		return h
	}
	h.DBBytes = fileSize(path)
	h.WALBytes = fileSize(path + "-wal")
	h.SHMBytes = fileSize(path + "-shm")
	h.TotalBytes = h.DBBytes + h.WALBytes + h.SHMBytes

	db, err := openSQLiteReadOnly(path)
	if err != nil {
		return h
	}
	defer db.Close()
	_ = db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&h.AutoVacuum)
	_ = db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&h.JournalMode)
	_ = db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&h.PageSize)
	_ = db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&h.PageCount)
	_ = db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&h.FreelistCount)
	h.ReclaimableBytes = h.FreelistCount * h.PageSize
	return h
}

// BackupDB creates an online WAL-safe snapshot via VACUUM INTO inside backupDir.
func BackupDB(ctx context.Context, target, dbPath, backupDir string) (string, error) {
	if !fileExists(dbPath) {
		return "", nil
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.bak.db", target, ts))
	tmp := outPath + ".tmp"
	_ = os.Remove(tmp)

	db, err := openSQLite(dbPath)
	if err != nil {
		return "", err
	}
	defer db.Close()

	absTmp, err := filepath.Abs(tmp)
	if err != nil {
		return "", err
	}
	escaped := strings.ReplaceAll(absTmp, "'", "''")
	if _, err := db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Remove(outPath)
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return outPath, nil
}
