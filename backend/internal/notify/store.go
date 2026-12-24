package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultCooldown    = 15 * time.Second
	defaultCountWindow = 5 * time.Minute
)

type throttleEntry struct {
	lastSent   time.Time
	suppressed int
	hits       []time.Time
}

const Schema = `
CREATE TABLE IF NOT EXISTS notify_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 0,
	provider TEXT NOT NULL DEFAULT 'generic',
	url TEXT NOT NULL DEFAULT '',
	secret TEXT NOT NULL DEFAULT '',
	events_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
INSERT OR IGNORE INTO notify_settings (id, enabled, provider, url, secret, events_json)
VALUES (1, 0, 'generic', '', '', '["sensitive_request_blocked","update_applied","update_rolled_back"]');
`

type Service struct {
	db          *sql.DB
	client      *http.Client
	mu          sync.RWMutex
	cached      Config
	adminOrigin string
	throttle    map[string]*throttleEntry
	cooldown    time.Duration
}

// SetAdminOrigin caches the admin origin so audit callbacks never need to query SQLite inside a transaction.
func (s *Service) SetAdminOrigin(origin string) {
	s.mu.Lock()
	s.adminOrigin = strings.TrimRight(strings.TrimSpace(origin), "/")
	s.mu.Unlock()
}

func (s *Service) AdminOrigin() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.adminOrigin
}

func Open(ctx context.Context, db *sql.DB) (*Service, error) {
	s := &Service{
		db:       db,
		client:   &http.Client{Timeout: 10 * time.Second},
		throttle: make(map[string]*throttleEntry),
		cooldown: defaultCooldown,
	}
	cfg, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	s.cached = cfg
	return s, nil
}

func (s *Service) load(ctx context.Context) (Config, error) {
	var cfg Config
	var enabled int
	var eventsJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, provider, url, secret, events_json, updated_at
		FROM notify_settings WHERE id = 1
	`).Scan(&enabled, &cfg.Provider, &cfg.URL, &cfg.Secret, &eventsJSON, &cfg.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Config{Provider: ProviderGeneric, Events: []string{}}, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg.Enabled = enabled != 0
	cfg.HasSecret = cfg.Secret != ""
	if cfg.Provider == "" {
		cfg.Provider = ProviderGeneric
	}
	_ = json.Unmarshal([]byte(eventsJSON), &cfg.Events)
	if cfg.Events == nil {
		cfg.Events = []string{}
	}
	return cfg, nil
}

func (s *Service) Get() Config {
	s.mu.RLock()
	cfg := s.cached
	cfg.Events = append([]string(nil), cfg.Events...)
	s.mu.RUnlock()
	cfg.HasSecret = cfg.Secret != ""
	return cfg
}

func (s *Service) View() ConfigView {
	pending := s.Pending()
	return ConfigView{
		Config:       s.Get(),
		Providers:    ProviderOptions(),
		EventOptions: EventOptions(),
		PendingCount: len(pending),
		Pending:      pending,
	}
}

func (s *Service) Pending() []PendingEntry {
	windowStart := time.Now().Add(-defaultCountWindow)
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PendingEntry, 0, len(s.throttle))
	for key, entry := range s.throttle {
		if entry.lastSent.Before(windowStart) {
			continue
		}
		parts := strings.SplitN(key, "|", 3)
		ev, ip, target := key, "", ""
		if len(parts) == 3 {
			ev, ip, target = parts[0], parts[1], parts[2]
		}
		count5m := 0
		for _, ts := range entry.hits {
			if !ts.Before(windowStart) {
				count5m++
			}
		}
		out = append(out, PendingEntry{
			Event:      ev,
			IP:         ip,
			Target:     target,
			Suppressed: entry.suppressed,
			Total5m:    count5m,
			LastSent:   entry.lastSent.UTC().Format(time.RFC3339),
		})
	}
	return out
}

func (s *Service) ClearPending() ConfigView {
	s.mu.Lock()
	s.throttle = make(map[string]*throttleEntry)
	s.mu.Unlock()
	return s.View()
}

type UpdateInput struct {
	Enabled     bool     `json:"enabled"`
	Provider    string   `json:"provider"`
	URL         string   `json:"url"`
	Secret      *string  `json:"secret,omitempty"`
	ClearSecret bool     `json:"clear_secret,omitempty"`
	Events      []string `json:"events"`
}

func (s *Service) Save(ctx context.Context, input UpdateInput) (ConfigView, error) {
	provider := strings.TrimSpace(input.Provider)
	if provider != ProviderGeneric && provider != ProviderShiroBot {
		return ConfigView{}, errors.New("unsupported provider")
	}
	rawURL := strings.TrimSpace(input.URL)
	if err := ValidateURL(rawURL); err != nil {
		return ConfigView{}, err
	}

	s.mu.RLock()
	secret := s.cached.Secret
	s.mu.RUnlock()
	if input.ClearSecret {
		secret = ""
	} else if input.Secret != nil && strings.TrimSpace(*input.Secret) != "" {
		secret = strings.TrimSpace(*input.Secret)
	}

	validEvents := make(map[string]bool)
	for _, opt := range EventOptions() {
		validEvents[opt.Code] = true
	}
	events := make([]string, 0, len(input.Events))
	seen := make(map[string]bool)
	for _, code := range input.Events {
		if validEvents[code] && !seen[code] {
			seen[code] = true
			events = append(events, code)
		}
	}
	eventsJSON, _ := json.Marshal(events)
	now := time.Now().UTC().Format(time.RFC3339)
	enabledInt := 0
	if input.Enabled {
		enabledInt = 1
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE notify_settings
		SET enabled = ?, provider = ?, url = ?, secret = ?, events_json = ?, updated_at = ?
		WHERE id = 1
	`, enabledInt, provider, rawURL, secret, string(eventsJSON), now); err != nil {
		return ConfigView{}, err
	}
	next := Config{
		Enabled:   input.Enabled,
		Provider:  provider,
		URL:       rawURL,
		Secret:    secret,
		HasSecret: secret != "",
		Events:    events,
		UpdatedAt: now,
	}
	s.mu.Lock()
	s.cached = next
	s.mu.Unlock()
	return s.View(), nil
}

// allowDispatch sends the first occurrence immediately, suppresses duplicates
// inside the 15s cooldown window, and returns both suppressed count and total
// cumulative hits within the trailing 5-minute window.
func (s *Service) allowDispatch(msg Message, now time.Time) (allowed bool, suppressed int, total5m int) {
	if msg.Event == "test" || s.cooldown <= 0 {
		return true, 0, 1
	}
	key := msg.Event + "|" + msg.IP + "|" + msg.Target
	windowStart := now.Add(-defaultCountWindow)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.throttle) > 256 {
		for k, e := range s.throttle {
			if e.lastSent.Before(windowStart) {
				delete(s.throttle, k)
			}
		}
	}
	entry, ok := s.throttle[key]
	if !ok {
		s.throttle[key] = &throttleEntry{lastSent: now, hits: []time.Time{now}}
		return true, 0, 1
	}
	// Prune hits outside the 5-minute window and record the current occurrence.
	kept := entry.hits[:0]
	for _, ts := range entry.hits {
		if !ts.Before(windowStart) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	entry.hits = kept

	if now.Sub(entry.lastSent) < s.cooldown {
		entry.suppressed++
		return false, 0, len(entry.hits)
	}
	sup := entry.suppressed
	entry.suppressed = 0
	entry.lastSent = now
	return true, sup, len(entry.hits)
}

func (s *Service) DispatchAsync(msg Message) {
	cfg := s.Get()
	if !cfg.Subscribed(msg.Event) {
		return
	}
	if msg.AuditURL == "" {
		if origin := s.AdminOrigin(); origin != "" {
			msg.AuditURL = origin + "/audit"
			if msg.Event == "sensitive_request_blocked" || msg.Event == "login_failed" || msg.Event == "register_failed" {
				msg.AuditURL += "#sensitive"
			}
		}
	}
	allowed, suppressed, total5m := s.allowDispatch(msg, time.Now())
	if !allowed {
		return
	}
	var suffix string
	if suppressed > 0 {
		suffix = fmt.Sprintf("（15s 内已合并 %d 条，近 5 分钟累计 %d 次）", suppressed, total5m)
	} else if total5m > 1 {
		suffix = fmt.Sprintf("（近 5 分钟累计 %d 次）", total5m)
	}
	if suffix != "" {
		if msg.Detail != "" {
			msg.Detail += " " + suffix
		} else {
			msg.Detail = suffix
		}
	}
	if msg.CreatedAt == "" {
		msg.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := Send(ctx, s.client, cfg, msg); err != nil {
			slog.Warn("webhook notification failed", "provider", cfg.Provider, "event", msg.Event, "error", err)
		}
	}()
}

func (s *Service) SendTest(ctx context.Context, actor string) (int, error) {
	cfg := s.Get()
	msg := Message{
		Event:     "test",
		Label:     "测试通知",
		Title:     "测试通知",
		Actor:     actor,
		Detail:    "通知通道连通性测试成功",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	return Send(ctx, s.client, cfg, msg)
}
