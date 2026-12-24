package apikey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const Schema = `
CREATE TABLE IF NOT EXISTS api_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	prefix TEXT NOT NULL,
	hash TEXT NOT NULL UNIQUE,
	scopes_json TEXT NOT NULL DEFAULT '[]',
	expires_at TEXT NOT NULL DEFAULT '',
	last_used_at TEXT NOT NULL DEFAULT '',
	created_by TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	revoked_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_api_keys_hash ON api_keys(hash);
`

var (
	ErrNotFound = errors.New("api key not found")
	ErrInvalid  = errors.New("invalid api key")
	ErrExpired  = errors.New("api key expired")
	ErrRevoked  = errors.New("api key revoked")
	ErrBadInput = errors.New("invalid api key input")
)

type Service struct {
	db *sql.DB
}

func New(db *sql.DB) *Service {
	return &Service{db: db}
}

func hashSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func generateSecret() (raw string, prefix string, err error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	raw = "msk_" + hex.EncodeToString(buf)
	prefix = raw[:12]
	return raw, prefix, nil
}

func sanitizeScopes(input []string) []string {
	valid := make(map[string]bool)
	for _, s := range ScopeOptions() {
		valid[s.Code] = true
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(input))
	for _, raw := range input {
		code := strings.TrimSpace(raw)
		if valid[code] && !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	return out
}

func applyStatus(k *Key, now time.Time) {
	switch {
	case k.RevokedAt != "":
		k.Status = "revoked"
		k.StatusLabel = "已吊销"
		k.StatusTone = "danger"
	case k.ExpiresAt != "":
		if t, err := time.Parse(time.RFC3339, k.ExpiresAt); err == nil && now.After(t) {
			k.Status = "expired"
			k.StatusLabel = "已过期"
			k.StatusTone = "warning"
			return
		}
		k.Status = "active"
		k.StatusLabel = "有效"
		k.StatusTone = "success"
	default:
		k.Status = "active"
		k.StatusLabel = "有效"
		k.StatusTone = "success"
	}
}

type CreateInput struct {
	Name        string   `json:"name"`
	Scopes      []string `json:"scopes"`
	ExpiresDays int      `json:"expires_days"`
}

func (s *Service) Create(ctx context.Context, actor string, input CreateInput) (CreatedKey, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 64 {
		return CreatedKey{}, ErrBadInput
	}
	scopes := sanitizeScopes(input.Scopes)
	if len(scopes) == 0 {
		return CreatedKey{}, ErrBadInput
	}
	raw, prefix, err := generateSecret()
	if err != nil {
		return CreatedKey{}, err
	}
	hash := hashSecret(raw)
	scopesJSON, _ := json.Marshal(scopes)
	now := time.Now().UTC()
	createdAt := now.Format(time.RFC3339)
	expiresAt := ""
	if input.ExpiresDays > 0 {
		if input.ExpiresDays > 3650 {
			input.ExpiresDays = 3650
		}
		expiresAt = now.AddDate(0, 0, input.ExpiresDays).Format(time.RFC3339)
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO api_keys (name, prefix, hash, scopes_json, expires_at, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, name, prefix, hash, string(scopesJSON), expiresAt, actor, createdAt)
	if err != nil {
		return CreatedKey{}, err
	}
	id, _ := res.LastInsertId()
	k := Key{
		ID:        id,
		Name:      name,
		Prefix:    prefix,
		Scopes:    scopes,
		ExpiresAt: expiresAt,
		CreatedBy: actor,
		CreatedAt: createdAt,
	}
	applyStatus(&k, now)
	return CreatedKey{Key: k, SecretKey: raw}, nil
}

func (s *Service) List(ctx context.Context) (ListView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, prefix, scopes_json, expires_at, last_used_at, created_by, created_at, revoked_at
		FROM api_keys
		ORDER BY id DESC
	`)
	if err != nil {
		return ListView{}, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	items := []Key{}
	for rows.Next() {
		var k Key
		var scopesJSON string
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &scopesJSON, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedBy, &k.CreatedAt, &k.RevokedAt); err != nil {
			return ListView{}, err
		}
		_ = json.Unmarshal([]byte(scopesJSON), &k.Scopes)
		if k.Scopes == nil {
			k.Scopes = []string{}
		}
		applyStatus(&k, now)
		items = append(items, k)
	}
	return ListView{
		Items:   items,
		Scopes:  ScopeOptions(),
		Presets: PresetOptions(),
	}, nil
}

type UpdateInput struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

func (s *Service) Update(ctx context.Context, id int64, input UpdateInput) (Key, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 64 {
		return Key{}, ErrBadInput
	}
	scopes := sanitizeScopes(input.Scopes)
	if len(scopes) == 0 {
		return Key{}, ErrBadInput
	}
	scopesJSON, _ := json.Marshal(scopes)
	res, err := s.db.ExecContext(ctx, `
		UPDATE api_keys SET name = ?, scopes_json = ? WHERE id = ? AND revoked_at = ''
	`, name, string(scopesJSON), id)
	if err != nil {
		return Key{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Key{}, ErrNotFound
	}
	now := time.Now().UTC()
	var k Key
	var storedScopes string
	if err := s.db.QueryRowContext(ctx, `
		SELECT id, name, prefix, scopes_json, expires_at, last_used_at, created_by, created_at, revoked_at
		FROM api_keys WHERE id = ?
	`, id).Scan(&k.ID, &k.Name, &k.Prefix, &storedScopes, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedBy, &k.CreatedAt, &k.RevokedAt); err != nil {
		return Key{}, err
	}
	_ = json.Unmarshal([]byte(storedScopes), &k.Scopes)
	applyStatus(&k, now)
	return k, nil
}

func (s *Service) Revoke(ctx context.Context, id int64) (Key, error) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at = ''
	`, nowStr, id)
	if err != nil {
		return Key{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Key{}, ErrNotFound
	}
	var k Key
	var scopesJSON string
	if err := s.db.QueryRowContext(ctx, `
		SELECT id, name, prefix, scopes_json, expires_at, last_used_at, created_by, created_at, revoked_at
		FROM api_keys WHERE id = ?
	`, id).Scan(&k.ID, &k.Name, &k.Prefix, &scopesJSON, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedBy, &k.CreatedAt, &k.RevokedAt); err != nil {
		return Key{}, err
	}
	_ = json.Unmarshal([]byte(scopesJSON), &k.Scopes)
	applyStatus(&k, now)
	return k, nil
}

func (s *Service) Verify(ctx context.Context, raw string) (Key, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "msk_") || len(trimmed) < 20 {
		return Key{}, ErrInvalid
	}
	wantHash := hashSecret(trimmed)
	var k Key
	var storedHash, scopesJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, prefix, hash, scopes_json, expires_at, last_used_at, created_by, created_at, revoked_at
		FROM api_keys WHERE hash = ?
	`, wantHash).Scan(&k.ID, &k.Name, &k.Prefix, &storedHash, &scopesJSON, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedBy, &k.CreatedAt, &k.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, ErrInvalid
	}
	if err != nil {
		return Key{}, err
	}
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		return Key{}, ErrInvalid
	}
	_ = json.Unmarshal([]byte(scopesJSON), &k.Scopes)
	now := time.Now().UTC()
	applyStatus(&k, now)
	if k.Status == "revoked" {
		return Key{}, ErrRevoked
	}
	if k.Status == "expired" {
		return Key{}, ErrExpired
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now.Format(time.RFC3339), k.ID)
	return k, nil
}
