package updater

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	backendUpdateLogFile = ".moshiro-update.log"
	podmanUpdateLogFile  = ".podman-update.log"
	maxUpdateLogBytes    = 256 * 1024
	keepUpdateLogBytes   = 128 * 1024
	defaultMaxLogLines   = 200
)

// LogView represents persisted backend and host container updater logs for admin diagnostics.
type LogView struct {
	Lines     []string `json:"lines"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

func resolveLogDir(dbPath, binaryPath string) string {
	if dbPath != "" {
		return filepath.Dir(dbPath)
	}
	if binaryPath != "" {
		return filepath.Dir(binaryPath)
	}
	return ""
}

// AppendBootLog records startup/boot-guard update events before the Service is constructed.
func AppendBootLog(dbPath, binaryPath, level, message string) {
	dir := resolveLogDir(dbPath, binaryPath)
	appendLogEntry(dir, "backend", level, message)
}

func (s *Service) dataDir() string {
	return resolveLogDir(s.cfg.DBPath, s.cfg.BinaryPath)
}

func (s *Service) logf(level, message string) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	appendLogEntry(s.dataDir(), "backend", level, message)
}

func appendLogEntry(dir, source, level, message string) {
	msg := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(message, "\r", " "), "\n", " "))
	if msg == "" {
		return
	}
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl == "" {
		lvl = "INFO"
	}
	switch lvl {
	case "ERROR":
		slog.Error(msg, "component", "updater", "source", source)
	case "WARN":
		slog.Warn(msg, "component", "updater", "source", source)
	default:
		slog.Info(msg, "component", "updater", "source", source)
	}
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	logPath := filepath.Join(dir, backendUpdateLogFile)
	line := "[" + time.Now().UTC().Format(time.RFC3339) + "] [" + source + "] [" + lvl + "] " + msg + "\n"
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
	trimLogFile(logPath)
}

func trimLogFile(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= maxUpdateLogBytes {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) <= keepUpdateLogBytes {
		return
	}
	tail := raw[len(raw)-keepUpdateLogBytes:]
	if idx := strings.IndexByte(string(tail), '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	_ = os.WriteFile(path, tail, 0o644)
}

func (s *Service) hasLogs() bool {
	dir := s.dataDir()
	if dir == "" {
		return false
	}
	for _, name := range []string{backendUpdateLogFile, podmanUpdateLogFile} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

// Logs returns the merged chronological tail of backend and container host update logs.
func (s *Service) Logs(maxLines int) LogView {
	if maxLines <= 0 {
		maxLines = defaultMaxLogLines
	}
	if maxLines > 1000 {
		maxLines = 1000
	}
	dir := s.dataDir()
	if dir == "" {
		return LogView{Lines: []string{}}
	}
	type logEntry struct {
		ts   time.Time
		ok   bool
		seq  int
		text string
	}
	var entries []logEntry
	var newest time.Time
	seq := 0
	for _, name := range []string{backendUpdateLogFile, podmanUpdateLogFile} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			continue
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			ts, ok := parseLogTimestamp(trimmed)
			entries = append(entries, logEntry{ts: ts, ok: ok, seq: seq, text: trimmed})
			seq++
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].ok && entries[j].ok && !entries[i].ts.Equal(entries[j].ts) {
			return entries[i].ts.Before(entries[j].ts)
		}
		return entries[i].seq < entries[j].seq
	})
	if len(entries) > maxLines {
		entries = entries[len(entries)-maxLines:]
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.text)
	}
	view := LogView{Lines: lines}
	if !newest.IsZero() {
		view.UpdatedAt = newest.UTC().Format(time.RFC3339)
	}
	return view
}

func parseLogTimestamp(line string) (time.Time, bool) {
	if !strings.HasPrefix(line, "[") {
		return time.Time{}, false
	}
	end := strings.IndexByte(line, ']')
	if end <= 1 {
		return time.Time{}, false
	}
	raw := line[1:end]
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts, true
	}
	return time.Time{}, false
}
