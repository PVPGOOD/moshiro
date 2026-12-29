package traffic

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

const banSchema = `
CREATE TABLE IF NOT EXISTS traffic_ban_policy (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 1,
	max_404 INTEGER NOT NULL DEFAULT 20,
	window_sec INTEGER NOT NULL DEFAULT 60,
	ban_minutes INTEGER NOT NULL DEFAULT 60,
	include_static INTEGER NOT NULL DEFAULT 0,
	auth_ban_enabled INTEGER NOT NULL DEFAULT 1,
	max_auth_fail INTEGER NOT NULL DEFAULT 8,
	auth_window_sec INTEGER NOT NULL DEFAULT 300,
	scan_ban_enabled INTEGER NOT NULL DEFAULT 1,
	scan_max_hits INTEGER NOT NULL DEFAULT 2,
	scan_patterns TEXT NOT NULL DEFAULT '',
	whitelist TEXT NOT NULL DEFAULT '127.0.0.1/32,::1/128',
	updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS traffic_ip_bans (
	ip TEXT PRIMARY KEY,
	reason TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'auto',
	trigger_count INTEGER NOT NULL DEFAULT 0,
	blocked_count INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_traffic_ip_bans_exp ON traffic_ip_bans(expires_at);
`

const (
	BanSourceAuto     = "auto"
	BanSourceAutoAuth = "auto_auth"
	BanSourceAutoScan = "auto_scan"
	BanSourceManual   = "manual"
)

var banSourceLabels = map[string]string{
	BanSourceAuto:     "404 扫描",
	BanSourceAutoAuth: "登录爆破",
	BanSourceAutoScan: "脚本扫描",
	BanSourceManual:   "手动封禁",
}

func BanSourceLabel(source string) string {
	if label, ok := banSourceLabels[source]; ok {
		return label
	}
	return source
}

func BanSourceTone(source string) string {
	switch source {
	case BanSourceAuto:
		return "warning"
	case BanSourceAutoAuth, BanSourceAutoScan, BanSourceManual:
		return "danger"
	default:
		return "warning"
	}
}

func DefaultScanPatterns() []string {
	return []string{
		"/.env",
		"/.git",
		"/.svn",
		"/.hg",
		"/.ds_store",
		"/.htaccess",
		"/.htpasswd",
		"/wp-login.php",
		"/wp-admin",
		"/wp-content",
		"/wp-includes",
		"/xmlrpc.php",
		"/phpmyadmin",
		"/pma",
		"/adminer",
		"/phpinfo",
		"/cgi-bin",
		"/vendor/phpunit",
		"/actuator",
		"/boaform",
		"/druid",
		"/nacos",
		"/solr",
		"/eval-stdin",
		"/autodiscover",
		"../",
		".php",
		".asp",
		".aspx",
		".jsp",
		".cgi",
		".sql",
		".bak",
		".swp",
	}
}

// BanPolicy controls automatic 404, auth brute-force, and script-scan banning plus IP/CIDR exemptions.
type BanPolicy struct {
	Enabled        bool     `json:"enabled"`
	Max404         int      `json:"max_404"`
	WindowSec      int      `json:"window_sec"`
	BanMinutes     int      `json:"ban_minutes"`
	IncludeStatic  bool     `json:"include_static"`
	AuthBanEnabled bool     `json:"auth_ban_enabled"`
	MaxAuthFail    int      `json:"max_auth_fail"`
	AuthWindowSec  int      `json:"auth_window_sec"`
	ScanBanEnabled bool     `json:"scan_ban_enabled"`
	ScanMaxHits    int      `json:"scan_max_hits"`
	ScanPatterns   []string `json:"scan_patterns"`
	Whitelist      []string `json:"whitelist"`
	UpdatedAt      string   `json:"updated_at,omitempty"`
}

func DefaultBanPolicy() BanPolicy {
	return BanPolicy{
		Enabled:        true,
		Max404:         20,
		WindowSec:      60,
		BanMinutes:     60,
		IncludeStatic:  false,
		AuthBanEnabled: true,
		MaxAuthFail:    8,
		AuthWindowSec:  300,
		ScanBanEnabled: true,
		ScanMaxHits:    2,
		ScanPatterns:   DefaultScanPatterns(),
		Whitelist:      []string{"127.0.0.1/32", "::1/128"},
	}
}

// IPBan represents an automatic or manual IP block entry.
type IPBan struct {
	IP           string `json:"ip"`
	Reason       string `json:"reason"`
	Source       string `json:"source"`
	SourceLabel  string `json:"source_label"`
	SourceTone   string `json:"source_tone"`
	TriggerCount int64  `json:"trigger_count"`
	BlockedCount int64  `json:"blocked_count"`
	Active       bool   `json:"active"`
	CreatedAt    string `json:"created_at"`
	ExpiresAt    string `json:"expires_at,omitempty"`
}

type AddBanInput struct {
	IP         string
	Reason     string
	BanMinutes int
}

type IPBansResponse struct {
	Policy BanPolicy `json:"policy"`
	Items  []IPBan   `json:"items"`
	Total  int       `json:"total"`
}

type banEntry struct {
	ip           string
	reason       string
	source       string
	triggerCount int64
	blockedCount int64
	blockedDirty int64
	createdAt    int64
	expiresAt    int64
}

type hitWindow struct {
	count     int
	firstSeen time.Time
}

type banGuard struct {
	mu            sync.RWMutex
	policy        BanPolicy
	whitelistNets []*net.IPNet
	active        map[string]*banEntry
	tracker404    map[string]*hitWindow
	trackerAuth   map[string]*hitWindow
	trackerScan   map[string]*hitWindow
	nextGC        time.Time
	onAutoBan     func(IPBan)
}

func newBanGuard() *banGuard {
	def := DefaultBanPolicy()
	nets, _ := parseWhitelistNets(def.Whitelist)
	return &banGuard{
		policy:        def,
		whitelistNets: nets,
		active:        make(map[string]*banEntry),
		tracker404:    make(map[string]*hitWindow),
		trackerAuth:   make(map[string]*hitWindow),
		trackerScan:   make(map[string]*hitWindow),
		nextGC:        time.Now().Add(2 * time.Minute),
	}
}

func normalizeWhitelist(raw []string) ([]string, []*net.IPNet, error) {
	seen := make(map[string]bool)
	out := make([]string, 0, len(raw))
	nets := make([]*net.IPNet, 0, len(raw))
	for _, entry := range raw {
		item := strings.TrimSpace(entry)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			_, cidr, err := net.ParseCIDR(item)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid cidr: %s", item)
			}
			norm := cidr.String()
			if !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
				nets = append(nets, cidr)
			}
			continue
		}
		ip := net.ParseIP(item)
		if ip == nil {
			return nil, nil, fmt.Errorf("invalid cidr: %s", item)
		}
		bits := 128
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			bits = 32
		}
		cidr := &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}
		norm := cidr.String()
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
			nets = append(nets, cidr)
		}
	}
	return out, nets, nil
}

func normalizeScanPatterns(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		norm := strings.ToLower(strings.TrimSpace(item))
		if norm == "" || len(norm) > 128 || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if len(out) >= 200 {
			break
		}
	}
	return out
}

func parseWhitelistNets(entries []string) ([]*net.IPNet, error) {
	_, nets, err := normalizeWhitelist(entries)
	return nets, err
}

func validateBanPolicy(p BanPolicy) (BanPolicy, []*net.IPNet, error) {
	if p.Max404 < 3 || p.Max404 > 1000 {
		return p, nil, fmt.Errorf("invalid ban policy: max_404")
	}
	if p.WindowSec < 10 || p.WindowSec > 3600 {
		return p, nil, fmt.Errorf("invalid ban policy: window_sec")
	}
	if p.BanMinutes < 0 || p.BanMinutes > 525600 {
		return p, nil, fmt.Errorf("invalid ban policy: ban_minutes")
	}
	if p.MaxAuthFail < 3 || p.MaxAuthFail > 200 {
		return p, nil, fmt.Errorf("invalid ban policy: max_auth_fail")
	}
	if p.AuthWindowSec < 10 || p.AuthWindowSec > 7200 {
		return p, nil, fmt.Errorf("invalid ban policy: auth_window_sec")
	}
	if p.ScanMaxHits < 1 || p.ScanMaxHits > 50 {
		return p, nil, fmt.Errorf("invalid ban policy: scan_max_hits")
	}
	norm, nets, err := normalizeWhitelist(p.Whitelist)
	if err != nil {
		return p, nil, err
	}
	p.Whitelist = norm
	p.ScanPatterns = normalizeScanPatterns(p.ScanPatterns)
	return p, nets, nil
}

func toIPBanView(e *banEntry, nowUnix int64) IPBan {
	active := e.expiresAt == 0 || e.expiresAt > nowUnix
	view := IPBan{
		IP:           e.ip,
		Reason:       e.reason,
		Source:       e.source,
		SourceLabel:  BanSourceLabel(e.source),
		SourceTone:   BanSourceTone(e.source),
		TriggerCount: e.triggerCount,
		BlockedCount: e.blockedCount,
		Active:       active,
		CreatedAt:    time.Unix(e.createdAt, 0).UTC().Format(time.RFC3339),
	}
	if e.expiresAt > 0 {
		view.ExpiresAt = time.Unix(e.expiresAt, 0).UTC().Format(time.RFC3339)
	}
	return view
}

func (g *banGuard) isWhitelistedLocked(ipStr string) bool {
	if len(g.whitelistNets) == 0 {
		return false
	}
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	for _, n := range g.whitelistNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func matchScanPattern(rawPath string, patterns []string) (string, bool) {
	if rawPath == "" || len(patterns) == 0 {
		return "", false
	}
	lower := strings.ToLower(rawPath)
	ext := strings.ToLower(path.Ext(lower))
	for _, pat := range patterns {
		if strings.HasPrefix(pat, ".") && !strings.HasPrefix(pat, "./") && !strings.Contains(pat[1:], "/") {
			// Match either an exact dotfile segment (e.g. "/.env") or a file extension (e.g. ".php").
			if ext == pat || strings.Contains(lower, "/"+pat) {
				return pat, true
			}
			continue
		}
		if strings.Contains(lower, pat) {
			return pat, true
		}
	}
	return "", false
}

func isAuthEndpointPath(normPath string) bool {
	switch normPath {
	case "/api/v1/auth/login", "/api/v1/auth/register", "/api/v1/auth/initialize", "/api/v1/auth/password":
		return true
	default:
		return false
	}
}

func (s *Store) loadBanState() {
	if s.bans == nil {
		return
	}
	// Safe idempotent column upgrades for existing SQLite databases.
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN auth_ban_enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN max_auth_fail INTEGER NOT NULL DEFAULT 8`)
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN auth_window_sec INTEGER NOT NULL DEFAULT 300`)
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN scan_ban_enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN scan_max_hits INTEGER NOT NULL DEFAULT 2`)
	_, _ = s.db.Exec(`ALTER TABLE traffic_ban_policy ADD COLUMN scan_patterns TEXT NOT NULL DEFAULT ''`)

	now := time.Now().Unix()

	// Seed default policy row once if missing.
	def := DefaultBanPolicy()
	_, _ = s.db.Exec(`
		INSERT OR IGNORE INTO traffic_ban_policy (
			id, enabled, max_404, window_sec, ban_minutes, include_static,
			auth_ban_enabled, max_auth_fail, auth_window_sec,
			scan_ban_enabled, scan_max_hits, scan_patterns,
			whitelist, updated_at
		)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		boolToInt(def.Enabled), def.Max404, def.WindowSec, def.BanMinutes, boolToInt(def.IncludeStatic),
		boolToInt(def.AuthBanEnabled), def.MaxAuthFail, def.AuthWindowSec,
		boolToInt(def.ScanBanEnabled), def.ScanMaxHits, strings.Join(def.ScanPatterns, ","),
		strings.Join(def.Whitelist, ","), now,
	)

	var enabledInt, max404, windowSec, banMinutes, incStaticInt int
	var authEnabledInt, maxAuthFail, authWindowSec int
	var scanEnabledInt, scanMaxHits int
	var scanPatternsCSV, wlCSV string
	var updatedAt int64
	if err := s.db.QueryRow(`
		SELECT enabled, max_404, window_sec, ban_minutes, include_static,
			auth_ban_enabled, max_auth_fail, auth_window_sec,
			scan_ban_enabled, scan_max_hits, scan_patterns,
			whitelist, updated_at
		FROM traffic_ban_policy WHERE id = 1
	`).Scan(
		&enabledInt, &max404, &windowSec, &banMinutes, &incStaticInt,
		&authEnabledInt, &maxAuthFail, &authWindowSec,
		&scanEnabledInt, &scanMaxHits, &scanPatternsCSV,
		&wlCSV, &updatedAt,
	); err == nil {
		var wl []string
		for _, part := range strings.Split(wlCSV, ",") {
			if t := strings.TrimSpace(part); t != "" {
				wl = append(wl, t)
			}
		}
		var scanPats []string
		if strings.TrimSpace(scanPatternsCSV) == "" {
			scanPats = DefaultScanPatterns()
			_, _ = s.db.Exec(`UPDATE traffic_ban_policy SET scan_patterns = ? WHERE id = 1`, strings.Join(scanPats, ","))
		} else {
			for _, part := range strings.Split(scanPatternsCSV, ",") {
				if t := strings.TrimSpace(part); t != "" {
					scanPats = append(scanPats, t)
				}
			}
		}
		if maxAuthFail <= 0 {
			maxAuthFail = def.MaxAuthFail
		}
		if authWindowSec <= 0 {
			authWindowSec = def.AuthWindowSec
		}
		if scanMaxHits <= 0 {
			scanMaxHits = def.ScanMaxHits
		}
		p := BanPolicy{
			Enabled:        enabledInt != 0,
			Max404:         max404,
			WindowSec:      windowSec,
			BanMinutes:     banMinutes,
			IncludeStatic:  incStaticInt != 0,
			AuthBanEnabled: authEnabledInt != 0,
			MaxAuthFail:    maxAuthFail,
			AuthWindowSec:  authWindowSec,
			ScanBanEnabled: scanEnabledInt != 0,
			ScanMaxHits:    scanMaxHits,
			ScanPatterns:   scanPats,
			Whitelist:      wl,
		}
		if updatedAt > 0 {
			p.UpdatedAt = time.Unix(updatedAt, 0).UTC().Format(time.RFC3339)
		}
		if validated, nets, vErr := validateBanPolicy(p); vErr == nil {
			s.bans.mu.Lock()
			s.bans.policy = validated
			s.bans.whitelistNets = nets
			s.bans.mu.Unlock()
		}
	}

	rows, err := s.db.Query(`
		SELECT ip, reason, source, trigger_count, blocked_count, created_at, expires_at
		FROM traffic_ip_bans
		WHERE expires_at = 0 OR expires_at > ?
	`, now)
	if err != nil {
		return
	}
	defer rows.Close()
	loaded := make(map[string]*banEntry)
	for rows.Next() {
		e := &banEntry{}
		if rows.Scan(&e.ip, &e.reason, &e.source, &e.triggerCount, &e.blockedCount, &e.createdAt, &e.expiresAt) == nil {
			loaded[e.ip] = e
		}
	}
	s.bans.mu.Lock()
	s.bans.active = loaded
	s.bans.mu.Unlock()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SetBanObserver registers a callback notified whenever an IP is automatically banned.
func (s *Store) SetBanObserver(fn func(IPBan)) {
	if s == nil || s.bans == nil {
		return
	}
	s.bans.mu.Lock()
	s.bans.onAutoBan = fn
	s.bans.mu.Unlock()
}

func (s *Store) GetBanPolicy() BanPolicy {
	if s == nil || s.bans == nil {
		return DefaultBanPolicy()
	}
	s.bans.mu.RLock()
	p := s.bans.policy
	p.Whitelist = append([]string(nil), p.Whitelist...)
	p.ScanPatterns = append([]string(nil), p.ScanPatterns...)
	s.bans.mu.RUnlock()
	return p
}

func (s *Store) SetBanPolicy(ctx context.Context, p BanPolicy) (BanPolicy, error) {
	// Fill sensible defaults when older callers omit newly introduced fields.
	def := DefaultBanPolicy()
	if p.MaxAuthFail == 0 {
		p.MaxAuthFail = def.MaxAuthFail
	}
	if p.AuthWindowSec == 0 {
		p.AuthWindowSec = def.AuthWindowSec
	}
	if p.ScanMaxHits == 0 {
		p.ScanMaxHits = def.ScanMaxHits
	}
	validated, nets, err := validateBanPolicy(p)
	if err != nil {
		return BanPolicy{}, err
	}
	now := time.Now().Unix()
	validated.UpdatedAt = time.Unix(now, 0).UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO traffic_ban_policy (
			id, enabled, max_404, window_sec, ban_minutes, include_static,
			auth_ban_enabled, max_auth_fail, auth_window_sec,
			scan_ban_enabled, scan_max_hits, scan_patterns,
			whitelist, updated_at
		)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			enabled = excluded.enabled,
			max_404 = excluded.max_404,
			window_sec = excluded.window_sec,
			ban_minutes = excluded.ban_minutes,
			include_static = excluded.include_static,
			auth_ban_enabled = excluded.auth_ban_enabled,
			max_auth_fail = excluded.max_auth_fail,
			auth_window_sec = excluded.auth_window_sec,
			scan_ban_enabled = excluded.scan_ban_enabled,
			scan_max_hits = excluded.scan_max_hits,
			scan_patterns = excluded.scan_patterns,
			whitelist = excluded.whitelist,
			updated_at = excluded.updated_at
	`,
		boolToInt(validated.Enabled), validated.Max404, validated.WindowSec, validated.BanMinutes, boolToInt(validated.IncludeStatic),
		boolToInt(validated.AuthBanEnabled), validated.MaxAuthFail, validated.AuthWindowSec,
		boolToInt(validated.ScanBanEnabled), validated.ScanMaxHits, strings.Join(validated.ScanPatterns, ","),
		strings.Join(validated.Whitelist, ","), now,
	); err != nil {
		return BanPolicy{}, err
	}
	s.bans.mu.Lock()
	s.bans.policy = validated
	s.bans.whitelistNets = nets
	s.bans.mu.Unlock()
	return validated, nil
}

// IsIPBanned performs a fast in-memory check and increments blocked_count when blocked.
func (s *Store) IsIPBanned(ip string) bool {
	if s == nil || s.bans == nil || ip == "" {
		return false
	}
	norm := parseIPNormalized(ip)
	if norm == "" {
		norm = strings.TrimSpace(ip)
	}
	now := time.Now().Unix()

	s.bans.mu.Lock()
	defer s.bans.mu.Unlock()
	if s.bans.isWhitelistedLocked(norm) {
		return false
	}
	e, ok := s.bans.active[norm]
	if !ok {
		return false
	}
	if e.expiresAt > 0 && e.expiresAt <= now {
		delete(s.bans.active, norm)
		return false
	}
	e.blockedCount++
	e.blockedDirty++
	return true
}

func (g *banGuard) maybeGCLocked(now time.Time, maxWin time.Duration) {
	if !now.After(g.nextGC) {
		return
	}
	nowUnix := now.Unix()
	for _, m := range []map[string]*hitWindow{g.tracker404, g.trackerAuth, g.trackerScan} {
		for k, v := range m {
			if now.Sub(v.firstSeen) > maxWin*2 {
				delete(m, k)
			}
		}
	}
	for k, e := range g.active {
		if e.expiresAt > 0 && e.expiresAt <= nowUnix {
			delete(g.active, k)
		}
	}
	g.nextGC = now.Add(2 * time.Minute)
}

func (g *banGuard) bumpTrackerLocked(m map[string]*hitWindow, ip string, now time.Time, winDur time.Duration) int {
	w, exists := m[ip]
	if !exists || now.Sub(w.firstSeen) > winDur {
		if len(m) > 20000 {
			for k, v := range m {
				if now.Sub(v.firstSeen) > winDur {
					delete(m, k)
				}
			}
		}
		m[ip] = &hitWindow{count: 1, firstSeen: now}
		return 1
	}
	w.count++
	return w.count
}

func (s *Store) commitAutoBan(norm, source, reason string, triggerCount int, banMinutes int, now time.Time) (*IPBan, func(IPBan)) {
	nowUnix := now.Unix()
	var exp int64
	if banMinutes > 0 {
		exp = now.Add(time.Duration(banMinutes) * time.Minute).Unix()
	}
	if len(reason) > 200 {
		reason = reason[:200]
	}
	newEntry := &banEntry{
		ip:           norm,
		reason:       reason,
		source:       source,
		triggerCount: int64(triggerCount),
		createdAt:    nowUnix,
		expiresAt:    exp,
	}
	s.bans.active[norm] = newEntry
	delete(s.bans.tracker404, norm)
	delete(s.bans.trackerAuth, norm)
	delete(s.bans.trackerScan, norm)
	v := toIPBanView(newEntry, nowUnix)
	return &v, s.bans.onAutoBan
}

func (s *Store) persistAutoBan(ev *IPBan, observer func(IPBan)) {
	if ev == nil {
		return
	}
	createdAt := time.Now().Unix()
	if t, err := time.Parse(time.RFC3339, ev.CreatedAt); err == nil {
		createdAt = t.Unix()
	}
	var expiresAt int64
	if ev.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, ev.ExpiresAt); err == nil {
			expiresAt = t.Unix()
		}
	}
	_, _ = s.db.Exec(`
		INSERT INTO traffic_ip_bans (ip, reason, source, trigger_count, blocked_count, created_at, expires_at)
		VALUES (?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET
			reason = excluded.reason,
			source = excluded.source,
			trigger_count = excluded.trigger_count,
			created_at = excluded.created_at,
			expires_at = excluded.expires_at
	`, ev.IP, ev.Reason, ev.Source, ev.TriggerCount, createdAt, expiresAt)

	if observer != nil {
		go observer(*ev)
	}
}

// Observe404 tracks per-IP 404 responses and auto-bans scanners exceeding the policy threshold.
func (s *Store) Observe404(ip, kind, reqPath string) {
	s.ObserveResponse(ip, http.MethodGet, reqPath, reqPath, kind, http.StatusNotFound)
}

// ObserveResponse evaluates 404 flooding, auth/sensitive brute-force failures, and script scan probes.
func (s *Store) ObserveResponse(ip, method, rawPath, normPath, kind string, status int) {
	if s == nil || s.bans == nil || ip == "" {
		return
	}
	norm := parseIPNormalized(ip)
	if norm == "" {
		return
	}

	isSensitive, sensLabel, _ := s.classifySensitive(method, normPath)
	isAuthPath := isAuthEndpointPath(normPath)
	now := time.Now()
	nowUnix := now.Unix()

	var autoBanView *IPBan
	var observer func(IPBan)

	s.bans.mu.Lock()
	p := s.bans.policy
	if s.bans.isWhitelistedLocked(norm) {
		s.bans.mu.Unlock()
		return
	}
	// Already actively banned.
	if existing, ok := s.bans.active[norm]; ok {
		if existing.expiresAt == 0 || existing.expiresAt > nowUnix {
			s.bans.mu.Unlock()
			return
		}
		delete(s.bans.active, norm)
	}

	// Reset auth failure strikes on a successful login.
	if status >= 200 && status < 300 && normPath == "/api/v1/auth/login" && method == http.MethodPost {
		delete(s.bans.trackerAuth, norm)
		s.bans.mu.Unlock()
		return
	}

	maxWin := time.Duration(p.WindowSec) * time.Second
	if authDur := time.Duration(p.AuthWindowSec) * time.Second; authDur > maxWin {
		maxWin = authDur
	}
	s.bans.maybeGCLocked(now, maxWin)

	// 1. Script / vulnerability scanner signature detection (only on 400/403/404 to prevent false positives on real routes).
	if p.ScanBanEnabled && (status == http.StatusNotFound || status == http.StatusForbidden || status == http.StatusBadRequest) {
		if matched, ok := matchScanPattern(rawPath, p.ScanPatterns); ok {
			hits := s.bans.bumpTrackerLocked(s.bans.trackerScan, norm, now, time.Duration(p.WindowSec)*time.Second)
			if hits >= p.ScanMaxHits {
				reason := fmt.Sprintf("命中扫描特征「%s」（%d 次，最近：%s）", matched, hits, rawPath)
				autoBanView, observer = s.commitAutoBan(norm, BanSourceAutoScan, reason, hits, p.BanMinutes, now)
				s.bans.mu.Unlock()
				s.persistAutoBan(autoBanView, observer)
				return
			}
		}
	}

	// 2. Auth / sensitive endpoint brute-force detection.
	isAuthFailure := (isAuthPath && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests || status == http.StatusBadRequest)) ||
		(isSensitive && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests))
	if p.AuthBanEnabled && isAuthFailure {
		hits := s.bans.bumpTrackerLocked(s.bans.trackerAuth, norm, now, time.Duration(p.AuthWindowSec)*time.Second)
		if hits >= p.MaxAuthFail {
			label := sensLabel
			if label == "" {
				label = "认证接口"
			}
			reason := fmt.Sprintf("%d 秒内 %s 失败 %d 次（最近：%s %s）", p.AuthWindowSec, label, hits, method, normPath)
			autoBanView, observer = s.commitAutoBan(norm, BanSourceAutoAuth, reason, hits, p.BanMinutes, now)
			s.bans.mu.Unlock()
			s.persistAutoBan(autoBanView, observer)
			return
		}
	}

	// 3. Excessive 404 flood detection.
	if p.Enabled && status == http.StatusNotFound && (p.IncludeStatic || kind != KindAsset) {
		hits := s.bans.bumpTrackerLocked(s.bans.tracker404, norm, now, time.Duration(p.WindowSec)*time.Second)
		if hits >= p.Max404 {
			reason := fmt.Sprintf("%d 秒内触发 %d 次 404（最近：%s）", p.WindowSec, hits, normPath)
			autoBanView, observer = s.commitAutoBan(norm, BanSourceAuto, reason, hits, p.BanMinutes, now)
			s.bans.mu.Unlock()
			s.persistAutoBan(autoBanView, observer)
			return
		}
	}

	s.bans.mu.Unlock()
}

func (s *Store) flushBanStats() {
	if s == nil || s.bans == nil {
		return
	}
	type delta struct {
		ip  string
		add int64
	}
	var deltas []delta
	s.bans.mu.Lock()
	for ip, e := range s.bans.active {
		if e.blockedDirty > 0 {
			deltas = append(deltas, delta{ip: ip, add: e.blockedDirty})
			e.blockedDirty = 0
		}
	}
	s.bans.mu.Unlock()
	if len(deltas) == 0 {
		return
	}
	for _, d := range deltas {
		_, _ = s.db.Exec(`UPDATE traffic_ip_bans SET blocked_count = blocked_count + ? WHERE ip = ?`, d.add, d.ip)
	}
}

func (s *Store) AddIPBan(ctx context.Context, input AddBanInput) (IPBan, error) {
	norm := parseIPNormalized(input.IP)
	if norm == "" {
		return IPBan{}, fmt.Errorf("invalid ip")
	}
	if input.BanMinutes < 0 || input.BanMinutes > 525600 {
		return IPBan{}, fmt.Errorf("invalid ban policy: ban_minutes")
	}
	s.bans.mu.RLock()
	whitelisted := s.bans.isWhitelistedLocked(norm)
	s.bans.mu.RUnlock()
	if whitelisted {
		return IPBan{}, fmt.Errorf("ip whitelisted")
	}

	now := time.Now()
	nowUnix := now.Unix()
	var exp int64
	if input.BanMinutes > 0 {
		exp = now.Add(time.Duration(input.BanMinutes) * time.Minute).Unix()
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		reason = "管理员手动封禁"
	}
	if len(reason) > 200 {
		reason = reason[:200]
	}

	e := &banEntry{
		ip:           norm,
		reason:       reason,
		source:       BanSourceManual,
		triggerCount: 0,
		createdAt:    nowUnix,
		expiresAt:    exp,
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO traffic_ip_bans (ip, reason, source, trigger_count, blocked_count, created_at, expires_at)
		VALUES (?, ?, ?, 0, 0, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET
			reason = excluded.reason,
			source = excluded.source,
			blocked_count = 0,
			created_at = excluded.created_at,
			expires_at = excluded.expires_at
	`, e.ip, e.reason, e.source, e.createdAt, e.expiresAt); err != nil {
		return IPBan{}, err
	}

	s.bans.mu.Lock()
	s.bans.active[norm] = e
	delete(s.bans.tracker404, norm)
	delete(s.bans.trackerAuth, norm)
	delete(s.bans.trackerScan, norm)
	s.bans.mu.Unlock()
	return toIPBanView(e, nowUnix), nil
}

func (s *Store) RemoveIPBan(ctx context.Context, ip string) (bool, error) {
	norm := parseIPNormalized(ip)
	if norm == "" {
		return false, fmt.Errorf("invalid ip")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM traffic_ip_bans WHERE ip = ?`, norm)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	s.bans.mu.Lock()
	delete(s.bans.active, norm)
	delete(s.bans.tracker404, norm)
	delete(s.bans.trackerAuth, norm)
	delete(s.bans.trackerScan, norm)
	s.bans.mu.Unlock()
	return affected > 0, nil
}

func (s *Store) ListIPBans(ctx context.Context, query string, activeOnly bool) (IPBansResponse, error) {
	s.flushBanStats()
	now := time.Now().Unix()
	policy := s.GetBanPolicy()

	var clauses []string
	var args []any
	if activeOnly {
		clauses = append(clauses, "(expires_at = 0 OR expires_at > ?)")
		args = append(args, now)
	}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + q + "%"
		clauses = append(clauses, "(ip LIKE ? OR reason LIKE ?)")
		args = append(args, like, like)
	}
	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ip, reason, source, trigger_count, blocked_count, created_at, expires_at
		FROM traffic_ip_bans `+where+`
		ORDER BY created_at DESC
		LIMIT 500
	`, args...)
	if err != nil {
		return IPBansResponse{Policy: policy, Items: []IPBan{}}, err
	}
	defer rows.Close()
	items := make([]IPBan, 0)
	for rows.Next() {
		var e banEntry
		if rows.Scan(&e.ip, &e.reason, &e.source, &e.triggerCount, &e.blockedCount, &e.createdAt, &e.expiresAt) == nil {
			items = append(items, toIPBanView(&e, now))
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Active != items[j].Active {
			return items[i].Active
		}
		return items[i].CreatedAt > items[j].CreatedAt
	})
	return IPBansResponse{
		Policy: policy,
		Items:  items,
		Total:  len(items),
	}, nil
}
