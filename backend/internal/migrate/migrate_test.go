package migrate

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestLegacyMigrationDryRunBackupAndIdempotency(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	metricsPath := filepath.Join(dir, "metrics.db")
	trafficPath := filepath.Join(dir, "traffic.db")

	// Create legacy moshiro.db without new collection columns and with auto_vacuum=0.
	mainDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mainDB.Exec(`
		CREATE TABLE agent_nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			telemetry_sample_sec INTEGER NOT NULL DEFAULT 0,
			telemetry_report_sec INTEGER NOT NULL DEFAULT 0,
			light_report_sec INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO agent_nodes (name, telemetry_sample_sec, telemetry_report_sec, light_report_sec) VALUES ('old-node', 0, 0, 0);
		CREATE TABLE agent_probe_results (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			rtt_samples_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		);
		INSERT INTO agent_probe_results (rtt_samples_json, created_at) VALUES ('[1,2,3]', '2020-01-01T00:00:00Z');
	`); err != nil {
		t.Fatal(err)
	}
	_ = mainDB.Close()

	// Create legacy metrics.db without cpu_freq columns or chunk tables, containing old minutely rows.
	mdb, err := sql.Open("sqlite", metricsPath)
	if err != nil {
		t.Fatal(err)
	}
	oldTS := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Hour).Unix()
	if _, err := mdb.Exec(`
		CREATE TABLE node_telemetry_minutely (
			node_id INTEGER NOT NULL,
			bucket_ts INTEGER NOT NULL,
			sample_count INTEGER NOT NULL DEFAULT 1,
			cpu_sum REAL NOT NULL DEFAULT 0,
			cpu_min REAL NOT NULL DEFAULT 0,
			cpu_max REAL NOT NULL DEFAULT 0,
			mem_sum REAL NOT NULL DEFAULT 0,
			mem_min REAL NOT NULL DEFAULT 0,
			mem_max REAL NOT NULL DEFAULT 0,
			disk_sum REAL NOT NULL DEFAULT 0,
			disk_min REAL NOT NULL DEFAULT 0,
			disk_max REAL NOT NULL DEFAULT 0,
			proc_sum INTEGER NOT NULL DEFAULT 0,
			proc_max INTEGER NOT NULL DEFAULT 0,
			net_rx_sum REAL NOT NULL DEFAULT 0,
			net_rx_max REAL NOT NULL DEFAULT 0,
			net_tx_sum REAL NOT NULL DEFAULT 0,
			net_tx_max REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (node_id, bucket_ts)
		);
		INSERT INTO node_telemetry_minutely VALUES (1, ?, 10, 200, 15, 25, 400, 39, 41, 500, 50, 50, 1000, 100, 10240, 2048, 5120, 1024);
	`, oldTS); err != nil {
		t.Fatal(err)
	}
	_ = mdb.Close()

	// Create legacy traffic.db without req_bytes.
	tdb, err := sql.Open("sqlite", trafficPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Exec(`CREATE TABLE traffic_events (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, bytes INTEGER NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	_ = tdb.Close()

	ctx := context.Background()
	cfg := Config{
		DBPath:        dbPath,
		MetricsDBPath: metricsPath,
		TrafficDBPath: trafficPath,
		Backup:        true,
		AllowVacuum:   true,
		PruneLegacy:   true,
	}

	// 1. Dry-run must plan steps without mutating.
	plan, err := Inspect(ctx, cfg)
	if err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	if !plan.DryRun || len(plan.Steps) < 4 {
		t.Fatalf("expected planned migration steps, got %+v", plan)
	}
	if len(plan.Backups) != 0 {
		t.Fatalf("dry-run should not create backups")
	}

	// 2. Full migration run.
	rep, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("migrate run failed: %v (report=%+v)", err, rep)
	}
	if len(rep.Backups) != 3 {
		t.Fatalf("expected 3 backups, got %v", rep.Backups)
	}
	for _, h := range rep.Databases {
		if h.AutoVacuum != 2 {
			t.Fatalf("expected %s auto_vacuum=2, got %d", h.Target, h.AutoVacuum)
		}
	}

	// Verify legacy minutely row was sealed into compressed chunk and deleted from hot table.
	mdbCheck, _ := sql.Open("sqlite", metricsPath)
	defer mdbCheck.Close()
	var hotCnt, chunkCnt int
	_ = mdbCheck.QueryRow(`SELECT COUNT(*) FROM node_telemetry_minutely`).Scan(&hotCnt)
	_ = mdbCheck.QueryRow(`SELECT COUNT(*) FROM telemetry_minutely_chunks`).Scan(&chunkCnt)
	if hotCnt != 0 || chunkCnt != 1 {
		t.Fatalf("expected hot=0 chunk=1 after seal, got hot=%d chunk=%d", hotCnt, chunkCnt)
	}

	// Verify legacy probe row was pruned.
	mainCheck, _ := sql.Open("sqlite", dbPath)
	defer mainCheck.Close()
	var probeCnt, cpuFreqCol int
	_ = mainCheck.QueryRow(`SELECT COUNT(*) FROM agent_probe_results`).Scan(&probeCnt)
	_ = mainCheck.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('agent_nodes') WHERE name='cpu_freq_enabled'`).Scan(&cpuFreqCol)
	if probeCnt != 0 || cpuFreqCol != 1 {
		t.Fatalf("expected probeCnt=0 cpuFreqCol=1, got probe=%d col=%d", probeCnt, cpuFreqCol)
	}

	// 3. Re-running migration must be idempotent.
	rep2, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("second migrate run failed: %v", err)
	}
	for _, s := range rep2.Steps {
		if s.Status == "error" {
			t.Fatalf("unexpected error on idempotent re-run: %+v", s)
		}
	}
}
