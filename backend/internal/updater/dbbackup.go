package updater

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

func dbBackupPath(dbPath string) string {
	return dbPath + ".prev"
}

// HasDBBackup reports whether a pre-update SQLite snapshot exists.
func HasDBBackup(dbPath string) bool {
	if dbPath == "" {
		return false
	}
	_, err := os.Stat(dbBackupPath(dbPath))
	return err == nil
}

// BackupSQLite creates an online, WAL-safe snapshot using VACUUM INTO at dbPath+".prev".
func BackupSQLite(ctx context.Context, dbPath string) error {
	if dbPath == "" {
		return nil
	}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	absDB, err := filepath.Abs(dbPath)
	if err != nil {
		return err
	}
	backup := dbBackupPath(absDB)
	tmp := backup + ".tmp"
	_ = os.Remove(tmp)

	db, err := sql.Open("sqlite", absDB)
	if err != nil {
		return err
	}
	defer db.Close()

	escaped := strings.ReplaceAll(tmp, "'", "''")
	if _, err := db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := db.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(backup)
	return os.Rename(tmp, backup)
}

// RollbackSQLite restores dbPath from dbPath+".prev" if present.
func RollbackSQLite(dbPath string) error {
	if dbPath == "" {
		return nil
	}
	backup := dbBackupPath(dbPath)
	if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	failed := dbPath + ".failed"
	_ = os.Remove(failed)
	if _, err := os.Stat(dbPath); err == nil {
		if err := os.Rename(dbPath, failed); err != nil {
			return err
		}
	}
	if err := os.Rename(backup, dbPath); err != nil {
		_ = os.Rename(failed, dbPath)
		return err
	}
	_ = os.Remove(failed)
	return nil
}
