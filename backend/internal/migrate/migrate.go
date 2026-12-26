package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"moshiro/backend/internal/metrics"
)

const migrationTableSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	id TEXT PRIMARY KEY,
	target TEXT NOT NULL,
	applied_at TEXT NOT NULL,
	detail TEXT NOT NULL DEFAULT ''
);`

// Config controls legacy one-click migration inspection and execution.
type Config struct {
	DBPath          string
	TrafficDBPath   string
	MetricsDBPath   string
	BackupDir       string
	Backup          bool
	DryRun          bool
	AllowVacuum     bool
	PruneLegacy     bool
	ProbeDetailDays int
	RTTSamplesDays  int
	DiagDetailDays  int
}

func normalizeConfig(cfg Config) Config {
	def := metrics.DefaultStoragePolicy()
	if cfg.ProbeDetailDays <= 0 {
		cfg.ProbeDetailDays = def.ProbeDetailDays
	}
	if cfg.RTTSamplesDays <= 0 {
		cfg.RTTSamplesDays = def.RTTSamplesDays
	}
	if cfg.DiagDetailDays <= 0 {
		cfg.DiagDetailDays = def.ProbeDetailDays
	}
	if cfg.BackupDir == "" && cfg.DBPath != "" {
		cfg.BackupDir = filepath.Join(filepath.Dir(cfg.DBPath), "backups")
	}
	return cfg
}

// DBHealth describes the legacy migration status and physical footprint of one SQLite database.
type DBHealth struct {
	Target           string `json:"target"`
	Path             string `json:"path"`
	Exists           bool   `json:"exists"`
	DBBytes          int64  `json:"db_bytes"`
	WALBytes         int64  `json:"wal_bytes"`
	SHMBytes         int64  `json:"shm_bytes"`
	TotalBytes       int64  `json:"total_bytes"`
	AutoVacuum       int    `json:"auto_vacuum"`
	JournalMode      string `json:"journal_mode"`
	PageSize         int64  `json:"page_size"`
	PageCount        int64  `json:"page_count"`
	FreelistCount    int64  `json:"freelist_count"`
	ReclaimableBytes int64  `json:"reclaimable_bytes"`
}

// StepResult records the plan or execution outcome of one idempotent migration step.
type StepResult struct {
	ID          string `json:"id"`
	Target      string `json:"target"`
	Description string `json:"description"`
	NeedsVacuum bool   `json:"needs_vacuum,omitempty"`
	Status      string `json:"status"` // planned | applied | skipped | error
	Detail      string `json:"detail,omitempty"`
}

// Report summarizes dry-run inspection or applied migration results across all databases and config defaults.
type Report struct {
	DryRun         bool         `json:"dry_run"`
	StartedAt      string       `json:"started_at"`
	FinishedAt     string       `json:"finished_at"`
	Backups        []string     `json:"backups,omitempty"`
	BeforeBytes    int64        `json:"before_bytes"`
	AfterBytes     int64        `json:"after_bytes"`
	ReclaimedBytes int64        `json:"reclaimed_bytes"`
	Databases      []DBHealth   `json:"databases"`
	Steps          []StepResult `json:"steps"`
}

// Inspect scans all configured SQLite databases and returns pending idempotent migrations without mutating data.
func Inspect(ctx context.Context, cfg Config) (Report, error) {
	cfg = normalizeConfig(cfg)
	cfg.DryRun = true
	return Run(ctx, cfg)
}

// Run executes idempotent legacy database and config migrations with optional WAL-safe backup and dry-run preview.
func Run(ctx context.Context, cfg Config) (Report, error) {
	cfg = normalizeConfig(cfg)
	now := time.Now().UTC()
	rep := Report{
		DryRun:    cfg.DryRun,
		StartedAt: now.Format(time.RFC3339),
		Databases: []DBHealth{},
		Steps:     []StepResult{},
	}
	dbs := []struct{ target, path string }{
		{"moshiro", cfg.DBPath},
		{"metrics", cfg.MetricsDBPath},
		{"traffic", cfg.TrafficDBPath},
	}
	for _, item := range dbs {
		h := inspectHealth(ctx, item.target, item.path)
		rep.BeforeBytes += h.TotalBytes
		rep.Databases = append(rep.Databases, h)
	}
	if !cfg.DryRun && cfg.Backup {
		for _, item := range dbs {
			if !fileExists(item.path) {
				continue
			}
			bp, err := BackupDB(ctx, item.target, item.path, cfg.BackupDir)
			if err != nil {
				return rep, fmt.Errorf("backup %s failed: %w", item.target, err)
			}
			if bp != "" {
				rep.Backups = append(rep.Backups, bp)
			}
		}
	}
	var mainDB *sql.DB
	if fileExists(cfg.DBPath) {
		var err error
		if cfg.DryRun {
			mainDB, err = openSQLiteReadOnly(cfg.DBPath)
		} else {
			mainDB, err = openSQLite(cfg.DBPath)
		}
		if err != nil {
			return rep, err
		}
		defer mainDB.Close()
		if !cfg.DryRun {
			_, _ = mainDB.ExecContext(ctx, migrationTableSQL)
		}
	}
	record := func(id, target, detail string) {
		if mainDB == nil || cfg.DryRun {
			return
		}
		_, _ = mainDB.ExecContext(ctx, `
			INSERT OR REPLACE INTO schema_migrations (id, target, applied_at, detail)
			VALUES (?, ?, ?, ?)
		`, id, target, time.Now().UTC().Format(time.RFC3339), detail)
	}

	rep.Steps = append(rep.Steps, stepAgentCollectColumns(ctx, mainDB, cfg, record)...)
	rep.Steps = append(rep.Steps, stepPruneLegacyResults(ctx, mainDB, now, cfg, record)...)
	rep.Steps = append(rep.Steps, stepTrafficReqBytes(ctx, cfg, record)...)
	rep.Steps = append(rep.Steps, stepMetricsSchemaAndSeal(ctx, now, cfg, record)...)
	for _, item := range dbs {
		if sr := stepIncrementalVacuum(ctx, item.target, item.path, cfg, record); sr != nil {
			rep.Steps = append(rep.Steps, *sr)
		}
	}

	rep.Databases = rep.Databases[:0]
	for _, item := range dbs {
		h := inspectHealth(ctx, item.target, item.path)
		rep.AfterBytes += h.TotalBytes
		rep.Databases = append(rep.Databases, h)
	}
	rep.ReclaimedBytes = rep.BeforeBytes - rep.AfterBytes
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339)

	for _, s := range rep.Steps {
		if s.Status == "error" {
			return rep, errors.New("one or more migration steps failed")
		}
	}
	return rep, nil
}
