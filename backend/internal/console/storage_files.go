package console

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"moshiro/backend/internal/asn"
)

const (
	ManagedStateManaged   = "managed"
	ManagedStateLegacy    = "legacy"
	ManagedStateUnmanaged = "unmanaged"
)

type storageFileEntry struct {
	Path          string `json:"path"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	ManagedState  string `json:"managed_state"`
	ManagedLabel  string `json:"managed_label"`
	SourceCode    string `json:"source_code,omitempty"`
	Deletable     bool   `json:"deletable"`
	Bytes         int64  `json:"bytes"`
	ModifiedAt    string `json:"modified_at,omitempty"`
}

type storageCategoryEntry struct {
	Code    string  `json:"code"`
	Label   string  `json:"label"`
	Bytes   int64   `json:"bytes"`
	Percent float64 `json:"percent"`
}

func storageCategoryLabel(code string) string {
	switch code {
	case "db":
		return "数据库"
	case "wal":
		return "WAL 日志"
	case "shm":
		return "共享内存"
	case "backup":
		return "备份快照"
	case "asn_cache":
		return "IP/ASN 缓存"
	case "update_cache":
		return "更新与前端缓存"
	case "log":
		return "运行日志"
	default:
		return "其他"
	}
}

func managedStateLabel(code string) string {
	switch code {
	case ManagedStateManaged:
		return "托管中"
	case ManagedStateLegacy:
		return "遗留"
	default:
		return "未托管"
	}
}

func classifyDataFile(rel string) string {
	lower := strings.ToLower(rel)
	switch {
	case strings.HasSuffix(lower, ".db-wal"):
		return "wal"
	case strings.HasSuffix(lower, ".db-shm"):
		return "shm"
	case strings.Contains(lower, "backup") || strings.HasSuffix(lower, ".prev") || strings.HasSuffix(lower, ".bak.db"):
		return "backup"
	case strings.HasPrefix(lower, "web-staging/") || strings.HasPrefix(lower, "web-overlay/") || strings.HasPrefix(lower, ".update-") || strings.Contains(lower, "update-release-notes"):
		return "update_cache"
	case strings.HasSuffix(lower, ".db"):
		return "db"
	case strings.HasSuffix(lower, ".mmdb") || strings.HasSuffix(lower, ".csv") || strings.HasSuffix(lower, ".tsv") || strings.HasSuffix(lower, ".gz") || strings.HasSuffix(lower, ".bz2") || strings.HasSuffix(lower, ".xdb"):
		return "asn_cache"
	case strings.HasSuffix(lower, ".log"):
		return "log"
	default:
		return "other"
	}
}

func (c *Console) activeDBFileNames() map[string]bool {
	names := make(map[string]bool)
	add := func(p string) {
		if p == "" {
			return
		}
		b := filepath.Base(p)
		names[b] = true
		names[b+"-wal"] = true
		names[b+"-shm"] = true
	}
	add(c.dbPath)
	if ms := c.agents.Metrics(); ms != nil {
		add(ms.Path())
	}
	if c.traffic != nil {
		add(c.traffic.Path())
	}
	return names
}

func (c *Console) classifyOwnership(rel string, activeDBs map[string]bool) (state, sourceCode string, deletable bool) {
	slash := filepath.ToSlash(rel)
	base := filepath.Base(slash)
	lower := strings.ToLower(base)

	// Active SQLite DB files & sidecars are strictly managed and non-deletable.
	if activeDBs[base] && !strings.Contains(slash, "/") {
		return ManagedStateManaged, "", false
	}
	// Active IP/ASN cache manifest.
	if !strings.Contains(slash, "/") {
		if code := asn.SourceCodeForFile(base); code != "" {
			return ManagedStateManaged, code, true
		}
	}
	// Managed backups produced by updater or migrate command.
	if strings.HasPrefix(strings.ToLower(slash), "backups/") && strings.HasSuffix(lower, ".bak.db") {
		return ManagedStateManaged, "", true
	}
	if strings.HasSuffix(lower, ".prev") {
		return ManagedStateManaged, "", true
	}

	// Managed updater/web-overlay cache and release notes cache.
	if strings.HasPrefix(strings.ToLower(slash), "web-overlay/") || strings.HasPrefix(lower, ".update-") {
		return ManagedStateManaged, "", true
	}
	// Interrupted updater staging or leftover temp downloads are legacy and safe to clean.
	if strings.HasPrefix(strings.ToLower(slash), "web-staging/") {
		return ManagedStateLegacy, "", true
	}
	// Known legacy / orphaned leftovers (deprecated ip2region, interrupted downloads, stale .failed/.tmp).
	if strings.Contains(lower, "ip2region") ||
		strings.HasSuffix(lower, ".xdb") ||
		strings.HasSuffix(lower, ".tmp") ||
		strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".failed") {
		return ManagedStateLegacy, "", true
	}
	cat := classifyDataFile(slash)
	if cat == "asn_cache" || cat == "db" || cat == "wal" || cat == "shm" {
		return ManagedStateLegacy, "", true
	}
	return ManagedStateUnmanaged, "", true
}

func (c *Console) scanDataFiles(filterState string) (files []storageFileEntry, totalBytes int64, byCategory map[string]int64) {
	dataDir := filepath.Dir(c.dbPath)
	if dataDir == "" {
		dataDir = "data"
	}
	activeDBs := c.activeDBFileNames()
	byCategory = make(map[string]int64)
	files = make([]storageFileEntry, 0, 16)
	want := strings.ToLower(strings.TrimSpace(filterState))
	_ = filepath.WalkDir(dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		rel, _ := filepath.Rel(dataDir, p)
		slash := filepath.ToSlash(rel)
		cat := classifyDataFile(slash)
		state, srcCode, deletable := c.classifyOwnership(slash, activeDBs)
		sz := info.Size()
		totalBytes += sz
		byCategory[cat] += sz
		if want != "" && want != "all" && state != want {
			return nil
		}
		files = append(files, storageFileEntry{
			Path:          slash,
			Category:      cat,
			CategoryLabel: storageCategoryLabel(cat),
			ManagedState:  state,
			ManagedLabel:  managedStateLabel(state),
			SourceCode:    srcCode,
			Deletable:     deletable,
			Bytes:         sz,
			ModifiedAt:    info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Bytes > files[j].Bytes })
	return files, totalBytes, byCategory
}

func (c *Console) safeDataFilePath(rel string) (absTarget, cleanRel string, err error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) || filepath.IsAbs(trimmed) {
		return "", "", errors.New("invalid relative file path")
	}
	dataDir := filepath.Dir(c.dbPath)
	if dataDir == "" {
		dataDir = "data"
	}
	absRoot, err := filepath.Abs(dataDir)
	if err != nil {
		return "", "", err
	}
	clean := filepath.Clean(filepath.FromSlash(trimmed))
	if clean == "." || strings.HasPrefix(clean, "..") {
		return "", "", errors.New("path escapes data directory")
	}
	target := filepath.Join(absRoot, clean)
	absTarget, err = filepath.Abs(target)
	if err != nil || !strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) {
		return "", "", errors.New("path escapes data directory")
	}
	return absTarget, filepath.ToSlash(clean), nil
}

func (c *Console) deleteDataFile(_ context.Context, rel string, dryRun bool) (storageFileEntry, error) {
	absTarget, cleanRel, err := c.safeDataFilePath(rel)
	if err != nil {
		return storageFileEntry{}, err
	}
	activeDBs := c.activeDBFileNames()
	state, srcCode, deletable := c.classifyOwnership(cleanRel, activeDBs)
	if !deletable {
		return storageFileEntry{}, errors.New("active database file cannot be deleted")
	}
	st, err := os.Stat(absTarget)
	if err != nil {
		return storageFileEntry{}, err
	}
	if st.IsDir() {
		return storageFileEntry{}, errors.New("cannot delete directory")
	}
	entry := storageFileEntry{
		Path:          cleanRel,
		Category:      classifyDataFile(cleanRel),
		CategoryLabel: storageCategoryLabel(classifyDataFile(cleanRel)),
		ManagedState:  state,
		ManagedLabel:  managedStateLabel(state),
		SourceCode:    srcCode,
		Deletable:     deletable,
		Bytes:         st.Size(),
		ModifiedAt:    st.ModTime().UTC().Format(time.RFC3339),
	}
	if dryRun {
		return entry, nil
	}
	if srcCode != "" {
		if db := c.agentHub.ASNDB(); db != nil {
			if err := db.RemoveSourceFile(srcCode); err != nil {
				return entry, err
			}
			return entry, nil
		}
	}
	if err := os.Remove(absTarget); err != nil {
		return entry, err
	}
	return entry, nil
}

func (c *Console) cleanLegacyFiles(ctx context.Context, dryRun bool) (removed []storageFileEntry, totalBytes int64, err error) {
	files, _, _ := c.scanDataFiles(ManagedStateLegacy)
	removed = make([]storageFileEntry, 0, len(files))
	for _, f := range files {
		if !f.Deletable {
			continue
		}
		if dryRun {
			removed = append(removed, f)
			totalBytes += f.Bytes
			continue
		}
		entry, derr := c.deleteDataFile(ctx, f.Path, false)
		if derr != nil {
			return removed, totalBytes, derr
		}
		removed = append(removed, entry)
		totalBytes += entry.Bytes
	}
	return removed, totalBytes, nil
}
