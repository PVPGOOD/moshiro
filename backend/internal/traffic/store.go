package traffic

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	defaultRetentionDays = 30
	defaultQueueSize     = 4096
	defaultFlushSize     = 100
	defaultFlushInterval = 500 * time.Millisecond
)

type Event struct {
	Ts        int64
	Method    string
	Path      string
	Kind      string
	Status    int
	LatencyMs int64
	Bytes     int64
	ReqBytes  int64
	IP        string
	Country   string
	UA        string
	RequestID string
}

type Store struct {
	db      *sql.DB
	path    string
	ch      chan Event
	flushCh chan chan struct{}
	done    chan struct{}
	stop    sync.Once
	closed  bool
	rules   []SensitiveRule
	onBytes func(ts, reqBytes, respBytes int64)
	bans    *banGuard
	mu      sync.RWMutex
}

// SetByteObserver registers a callback notified with ingress/egress bytes for every HTTP request.
func (s *Store) SetByteObserver(fn func(ts, reqBytes, respBytes int64)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onBytes = fn
	s.mu.Unlock()
}

// DB exposes the underlying SQLite handle for storage inspection.
func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// Path returns the configured SQLite database file path.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Compact reclaims free pages and truncates the WAL file.
func (s *Store) Compact(ctx context.Context, fullVacuum bool) error {
	if s == nil {
		return nil
	}
	if fullVacuum {
		_, _ = s.db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL`)
		if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
			return err
		}
	} else {
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(512)`)
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return nil
}

// PruneDays removes traffic events and minutely rollups older than retentionDays (returning affected event rows).
func (s *Store) PruneDays(ctx context.Context, retentionDays int, dryRun bool) (int64, error) {
	if s == nil || retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()
	var cnt int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_events WHERE ts < ?`, cutoff).Scan(&cnt)
	if dryRun {
		return cnt, nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM traffic_events WHERE ts < ?`, cutoff); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM traffic_rollup_minutely WHERE bucket_ts < ?`, cutoff); err != nil {
		return 0, err
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(256)`)
	return cnt, nil
}

// SetSensitiveRules installs the single-source sensitive endpoint definitions from the router.
func (s *Store) SetSensitiveRules(rules []SensitiveRule) {
	s.mu.Lock()
	s.rules = append([]SensitiveRule(nil), rules...)
	s.mu.Unlock()
}

func (s *Store) classifySensitive(method, normPath string) (ok bool, label string, tone string) {
	s.mu.RLock()
	rules := s.rules
	s.mu.RUnlock()
	for _, rule := range rules {
		if rule.Path == normPath && (rule.Method == "" || rule.Method == method) {
			return true, rule.Label, rule.Tone
		}
	}
	return false, "", ""
}

func (s *Store) sensitiveHint() string {
	s.mu.RLock()
	rules := s.rules
	s.mu.RUnlock()
	seen := make(map[string]bool)
	var out string
	for _, r := range rules {
		if r.Label == "" || seen[r.Label] {
			continue
		}
		seen[r.Label] = true
		if out != "" {
			out += " / "
		}
		out += r.Label
	}
	return out
}

func Open(path string) (*Store, error) {
	isNew := false
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); os.IsNotExist(err) || (err == nil && st.Size() == 0) {
		isNew = true
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if isNew {
		_, _ = db.Exec(`PRAGMA auto_vacuum = INCREMENTAL;`)
	}
	if _, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA journal_size_limit = 4194304;
		PRAGMA synchronous = NORMAL;
		PRAGMA busy_timeout = 5000;
		CREATE TABLE IF NOT EXISTS traffic_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			method TEXT NOT NULL,
			path TEXT NOT NULL,
			kind TEXT NOT NULL,
			status INTEGER NOT NULL,
			latency_ms INTEGER NOT NULL,
			bytes INTEGER NOT NULL,
			req_bytes INTEGER NOT NULL DEFAULT 0,
			ip TEXT NOT NULL,
			country TEXT NOT NULL DEFAULT '',
			ua TEXT NOT NULL DEFAULT '',
			request_id TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX IF NOT EXISTS idx_traffic_ts ON traffic_events(ts);
		CREATE INDEX IF NOT EXISTS idx_traffic_path ON traffic_events(path);
		CREATE INDEX IF NOT EXISTS idx_traffic_ip ON traffic_events(ip);
	` + rollupSchema + banSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	_, _ = db.Exec(`ALTER TABLE traffic_events ADD COLUMN req_bytes INTEGER NOT NULL DEFAULT 0`)
	s := &Store{
		db:      db,
		path:    path,
		ch:      make(chan Event, defaultQueueSize),
		flushCh: make(chan chan struct{}),
		done:    make(chan struct{}),
		bans:    newBanGuard(),
	}
	s.loadBanState()
	go s.runWriter()
	go s.pruneOld(defaultRetentionDays)
	return s, nil
}

func (s *Store) Record(ev Event) {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return
	}
	select {
	case s.ch <- ev:
	default:
	}
	s.mu.RUnlock()
}

func (s *Store) Flush() {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return
	}
	ack := make(chan struct{})
	s.flushCh <- ack
	s.mu.RUnlock()
	<-ack
}

func (s *Store) Close() error {
	var err error
	s.stop.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.ch)
		s.mu.Unlock()
		<-s.done
		err = s.db.Close()
	})
	return err
}

func (s *Store) runWriter() {
	defer close(s.done)
	ticker := time.NewTicker(defaultFlushInterval)
	defer ticker.Stop()
	banFlushTicker := time.NewTicker(30 * time.Second)
	defer banFlushTicker.Stop()
	pruneTicker := time.NewTicker(6 * time.Hour)
	defer pruneTicker.Stop()

	batch := make([]Event, 0, defaultFlushSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		_ = s.insertBatch(batch)
		batch = batch[:0]
	}

	for {
		select {
		case ev, ok := <-s.ch:
			if !ok {
				flush()
				s.flushBanStats()
				return
			}
			batch = append(batch, ev)
			if len(batch) >= defaultFlushSize {
				flush()
			}
		case ack := <-s.flushCh:
			for {
				select {
				case ev, ok := <-s.ch:
					if !ok {
						flush()
						s.flushBanStats()
						close(ack)
						return
					}
					batch = append(batch, ev)
				default:
					flush()
					s.flushBanStats()
					close(ack)
					goto next
				}
			}
		case <-ticker.C:
			flush()
		case <-banFlushTicker.C:
			s.flushBanStats()
		case <-pruneTicker.C:
			s.pruneOld(defaultRetentionDays)
		}
	next:
	}
}

func (s *Store) insertBatch(batch []Event) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := upsertRollups(ctx, tx, batch); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO traffic_events (ts, method, path, kind, status, latency_ms, bytes, req_bytes, ip, country, ua, request_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, ev := range batch {
		// Routine 2xx assets and health checks are folded into traffic_rollup_minutely only.
		if isLowSignalNoise(ev) {
			continue
		}
		if _, err := stmt.ExecContext(ctx, ev.Ts, ev.Method, ev.Path, ev.Kind, ev.Status, ev.LatencyMs, ev.Bytes, ev.ReqBytes, ev.IP, ev.Country, ev.UA, ev.RequestID); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) pruneOld(days int) {
	cutoff := time.Now().AddDate(0, 0, -days).Unix()
	_, _ = s.db.Exec(`DELETE FROM traffic_events WHERE ts < ?`, cutoff)
	_, _ = s.db.Exec(`DELETE FROM traffic_rollup_minutely WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.Exec(`PRAGMA incremental_vacuum(256)`)
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
}
