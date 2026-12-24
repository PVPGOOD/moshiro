package updater

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestBackupAndRollbackSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "moshiro.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('before');`); err != nil {
		t.Fatalf("seed db: %v", err)
	}
	_ = db.Close()

	if err := BackupSQLite(context.Background(), dbPath); err != nil {
		t.Fatalf("backup sqlite: %v", err)
	}
	if !HasDBBackup(dbPath) {
		t.Fatalf("expected backup file to exist")
	}

	db, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	if _, err := db.Exec(`UPDATE t SET v = 'after'`); err != nil {
		t.Fatalf("mutate db: %v", err)
	}
	_ = db.Close()

	if err := RollbackSQLite(dbPath); err != nil {
		t.Fatalf("rollback sqlite: %v", err)
	}
	db, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open restored db: %v", err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow(`SELECT v FROM t`).Scan(&got); err != nil {
		t.Fatalf("query restored db: %v", err)
	}
	if got != "before" {
		t.Fatalf("expected 'before' after rollback, got %q", got)
	}
}
