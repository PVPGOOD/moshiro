package metrics

import (
	"context"
	"database/sql"
	"os"
	"sort"
)

// TableStorage reports per-table size estimates inside one SQLite database.
type TableStorage struct {
	Name      string `json:"name"`
	Rows      int64  `json:"rows"`
	Bytes     int64  `json:"bytes"`
	Estimated bool   `json:"estimated,omitempty"`
}

// DBStorageReport summarizes physical disk usage, SQLite pragma health, and table breakdown.
type DBStorageReport struct {
	Label            string         `json:"label"`
	Path             string         `json:"path"`
	DBBytes          int64          `json:"db_bytes"`
	WALBytes         int64          `json:"wal_bytes"`
	SHMBytes         int64          `json:"shm_bytes"`
	TotalBytes       int64          `json:"total_bytes"`
	PageSize         int64          `json:"page_size"`
	PageCount        int64          `json:"page_count"`
	FreelistCount    int64          `json:"freelist_count"`
	ReclaimableBytes int64          `json:"reclaimable_bytes"`
	AutoVacuum       int            `json:"auto_vacuum"`
	JournalMode      string         `json:"journal_mode"`
	Tables           []TableStorage `json:"tables"`
}

func fileSizeOrZero(p string) int64 {
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return st.Size()
	}
	return 0
}

// InspectDB reports physical file sizes, freelist overhead, and table-level sizes for any SQLite database.
func InspectDB(ctx context.Context, db *sql.DB, label, path string) DBStorageReport {
	rep := DBStorageReport{
		Label:  label,
		Path:   path,
		Tables: []TableStorage{},
	}
	if path != "" && path != ":memory:" {
		rep.DBBytes = fileSizeOrZero(path)
		rep.WALBytes = fileSizeOrZero(path + "-wal")
		rep.SHMBytes = fileSizeOrZero(path + "-shm")
		rep.TotalBytes = rep.DBBytes + rep.WALBytes + rep.SHMBytes
	}
	if db == nil {
		return rep
	}
	_ = db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&rep.PageSize)
	_ = db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&rep.PageCount)
	_ = db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&rep.FreelistCount)
	_ = db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&rep.AutoVacuum)
	_ = db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&rep.JournalMode)
	rep.ReclaimableBytes = rep.FreelistCount * rep.PageSize

	tableRows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return rep
	}
	var names []string
	for tableRows.Next() {
		var name string
		if tableRows.Scan(&name) == nil && name != "" {
			names = append(names, name)
		}
	}
	tableRows.Close()

	// Prefer exact SQLite dbstat virtual table when compiled in.
	sizeByTable := make(map[string]int64)
	hasDBStat := false
	if dRows, derr := db.QueryContext(ctx, `SELECT name, SUM(pgsize) FROM dbstat GROUP BY name`); derr == nil {
		hasDBStat = true
		for dRows.Next() {
			var name string
			var sz int64
			if dRows.Scan(&name, &sz) == nil {
				sizeByTable[name] = sz
			}
		}
		dRows.Close()
	}

	var totalRows int64
	rowCounts := make(map[string]int64, len(names))
	for _, name := range names {
		var cnt int64
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+name+`"`).Scan(&cnt)
		rowCounts[name] = cnt
		totalRows += cnt
	}

	usedBytes := (rep.PageCount - rep.FreelistCount) * rep.PageSize
	for _, name := range names {
		ts := TableStorage{Name: name, Rows: rowCounts[name]}
		if hasDBStat {
			ts.Bytes = sizeByTable[name]
		} else if totalRows > 0 && usedBytes > 0 {
			ts.Bytes = usedBytes * ts.Rows / totalRows
			ts.Estimated = true
		}
		rep.Tables = append(rep.Tables, ts)
	}
	sort.Slice(rep.Tables, func(i, j int) bool { return rep.Tables[i].Bytes > rep.Tables[j].Bytes })
	return rep
}

// StoragePolicy defines configurable retention, compression, and WAL guardrails persisted in metrics.db.
type StoragePolicy struct {
	RawRetentionMin      int    `json:"raw_retention_min"`
	MinutelyHotHours     int    `json:"minutely_hot_hours"`
	MetricsRetentionDays int    `json:"metrics_retention_days"`
	ProcRetentionDays    int    `json:"proc_retention_days"`
	ProbeDetailDays      int    `json:"probe_detail_days"`
	RTTSamplesDays       int    `json:"rtt_samples_days"`
	TrafficRetentionDays int    `json:"traffic_retention_days"`
	Codec                string `json:"codec"` // zlib | raw
	JournalSizeLimitMB   int    `json:"journal_size_limit_mb"`
	DiskWarnPercent      int    `json:"disk_warn_percent"`
	MaxDataDirMB         int64  `json:"max_data_dir_mb"`
	UpdatedAt            string `json:"updated_at,omitempty"`
}

func DefaultStoragePolicy() StoragePolicy {
	return StoragePolicy{
		RawRetentionMin:      120,
		MinutelyHotHours:     48,
		MetricsRetentionDays: RetentionDays,
		ProcRetentionDays:    90,
		ProbeDetailDays:      30,
		RTTSamplesDays:       7,
		TrafficRetentionDays: 30,
		Codec:                "zlib",
		JournalSizeLimitMB:   4,
		DiskWarnPercent:      85,
		MaxDataDirMB:         0,
	}
}

func clampStoragePolicy(p StoragePolicy) StoragePolicy {
	def := DefaultStoragePolicy()
	if p.RawRetentionMin < 15 || p.RawRetentionMin > 1440 {
		p.RawRetentionMin = def.RawRetentionMin
	}
	if p.MinutelyHotHours < 6 || p.MinutelyHotHours > 168 {
		p.MinutelyHotHours = def.MinutelyHotHours
	}
	if p.MetricsRetentionDays < 7 || p.MetricsRetentionDays > 365 {
		p.MetricsRetentionDays = def.MetricsRetentionDays
	}
	if p.ProcRetentionDays < 7 || p.ProcRetentionDays > 365 {
		p.ProcRetentionDays = def.ProcRetentionDays
	}
	if p.ProbeDetailDays < 1 || p.ProbeDetailDays > 365 {
		p.ProbeDetailDays = def.ProbeDetailDays
	}
	if p.RTTSamplesDays < 0 || p.RTTSamplesDays > 90 {
		p.RTTSamplesDays = def.RTTSamplesDays
	}
	if p.TrafficRetentionDays < 1 || p.TrafficRetentionDays > 365 {
		p.TrafficRetentionDays = def.TrafficRetentionDays
	}
	if p.Codec != "raw" {
		p.Codec = "zlib"
	}
	if p.JournalSizeLimitMB < 1 || p.JournalSizeLimitMB > 64 {
		p.JournalSizeLimitMB = def.JournalSizeLimitMB
	}
	if p.DiskWarnPercent < 50 || p.DiskWarnPercent > 99 {
		p.DiskWarnPercent = def.DiskWarnPercent
	}
	if p.MaxDataDirMB < 0 {
		p.MaxDataDirMB = 0
	}
	return p
}
