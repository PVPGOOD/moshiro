package console

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/alexedwards/argon2id"
	"golang.org/x/time/rate"
)

const (
	adminRole  = "admin"
	viewerRole = "viewer"
	memberCols = "id, username, role, created_at"
)

var (
	errForbidden    = errors.New("administrator required")
	errLastAdmin    = errors.New("last administrator must retain access")
	errHasAdmin     = errors.New("an administrator already exists")
	errInvalidRole  = errors.New("invalid role")
	errInvalidInput = errors.New("invalid credentials format")
	errLogin        = errors.New("invalid username or password")
	errUsernameUsed = errors.New("username already registered")
	errBusy         = errors.New("password requests are rate limited")
	usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)
)

const memberSchema = `
CREATE TABLE IF NOT EXISTS members (
    id INTEGER PRIMARY KEY,
    username TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin', 'viewer')),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);`

type member struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
}

type memberCounts struct {
	Members int `json:"members"`
	Admins  int `json:"admins"`
}

type memberDirectory struct {
	db      *sql.DB
	audit   auditLog
	limit   *rate.Limiter
	hashing chan struct{}
	dummy   string
}

func newMemberDirectory(db *sql.DB, audit auditLog) (memberDirectory, error) {
	dummy, err := argon2id.CreateHash("unused-login-verification", argon2id.DefaultParams)
	return memberDirectory{db: db, audit: audit, limit: rate.NewLimiter(2, 10), hashing: make(chan struct{}, 2), dummy: dummy}, err
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func validCredentials(username, password string) bool {
	length := utf8.RuneCountInString(password)
	return usernamePattern.MatchString(username) && length >= 15 && length <= 128
}

func scanMember(row interface{ Scan(...any) error }) (member, error) {
	var m member
	err := row.Scan(&m.ID, &m.Username, &m.Role, &m.CreatedAt)
	return m, err
}

func getMember(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (member, error) {
	return scanMember(query.QueryRowContext(ctx, `SELECT `+memberCols+` FROM members WHERE id = ?`, id))
}

func (s memberDirectory) Get(ctx context.Context, id int64) (member, error) {
	return getMember(ctx, s.db, id)
}

func (s memberDirectory) Find(ctx context.Context, username string) (member, error) {
	m, _, err := s.account(ctx, normalizeUsername(username))
	return m, err
}

func (s memberDirectory) account(ctx context.Context, username string) (member, string, error) {
	var m member
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT `+memberCols+`, password_hash FROM members WHERE username = ?`, username).
		Scan(&m.ID, &m.Username, &m.Role, &m.CreatedAt, &hash)
	return m, hash, err
}

func (s memberDirectory) List(ctx context.Context) ([]member, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+memberCols+` FROM members ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []member{}
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func countMembers(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (memberCounts, error) {
	var counts memberCounts
	err := query.QueryRowContext(ctx, `SELECT count(*), count(CASE WHEN role = 'admin' THEN 1 END) FROM members`).
		Scan(&counts.Members, &counts.Admins)
	return counts, err
}

func (s memberDirectory) Counts(ctx context.Context) (memberCounts, error) {
	return countMembers(ctx, s.db)
}

func (s memberDirectory) acquireHashSlot() bool {
	if !s.limit.Allow() {
		return false
	}
	select {
	case s.hashing <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s memberDirectory) Register(ctx context.Context, username, password string) (member, error) {
	username = normalizeUsername(username)
	if !validCredentials(username, password) {
		return member{}, errInvalidInput
	}
	if !s.acquireHashSlot() {
		return member{}, errBusy
	}
	defer func() { <-s.hashing }()
	hash, err := argon2id.CreateHash(password, argon2id.DefaultParams)
	if err != nil {
		return member{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	m, err := scanMember(tx.QueryRowContext(ctx, `
		INSERT INTO members (username, password_hash) VALUES (?, ?)
		ON CONFLICT(username) DO NOTHING RETURNING `+memberCols, username, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return member{}, errUsernameUsed
	}
	if err != nil {
		return member{}, err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "registered", Actor: m.Username}); err != nil {
		return member{}, err
	}
	return m, tx.Commit()
}

func (s memberDirectory) Authenticate(ctx context.Context, username, password string) (member, error) {
	username = normalizeUsername(username)
	if !validCredentials(username, password) {
		return member{}, errLogin
	}
	if !s.acquireHashSlot() {
		return member{}, errBusy
	}
	defer func() { <-s.hashing }()
	m, hash, err := s.account(ctx, username)
	missing := errors.Is(err, sql.ErrNoRows)
	if missing {
		hash = s.dummy
	} else if err != nil {
		return member{}, err
	}
	valid, err := argon2id.ComparePasswordAndHash(password, hash)
	if err != nil {
		return member{}, err
	}
	if missing || !valid {
		return member{}, errLogin
	}
	if err := s.audit.Record(ctx, nil, auditEvent{Action: "login", Actor: m.Username}); err != nil {
		return member{}, err
	}
	return m, nil
}

func BootstrapAdmin(ctx context.Context, path, username string) error {
	db, err := openStore(path)
	if err != nil {
		return err
	}
	defer db.Close()
	directory := memberDirectory{db: db, audit: auditLog{db}}
	m, err := directory.Find(ctx, username)
	if err != nil {
		return err
	}
	_, err = directory.setRole(ctx, 0, m.ID, adminRole, true)
	return err
}

func (s memberDirectory) SetRole(ctx context.Context, actorID, targetID int64, role string) (member, error) {
	if role != adminRole && role != viewerRole {
		return member{}, errInvalidRole
	}
	return s.setRole(ctx, actorID, targetID, role, false)
}

func (s memberDirectory) setRole(ctx context.Context, actorID, targetID int64, role string, bootstrap bool) (member, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	actorName := ""
	if !bootstrap {
		actor, err := getMember(ctx, tx, actorID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && actor.Role != adminRole) {
			return member{}, errForbidden
		}
		if err != nil {
			return member{}, err
		}
		actorName = actor.Username
	}
	m, err := getMember(ctx, tx, targetID)
	if err != nil {
		return member{}, err
	}
	if bootstrap || (m.Role == adminRole && role == viewerRole) {
		counts, err := countMembers(ctx, tx)
		if err != nil {
			return member{}, err
		}
		if bootstrap && counts.Admins != 0 {
			return member{}, errHasAdmin
		}
		if !bootstrap && counts.Admins == 1 {
			return member{}, errLastAdmin
		}
	}
	if m.Role == role {
		return m, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE members SET role = ? WHERE id = ?`, role, targetID); err != nil {
		return member{}, err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "role_changed", Actor: actorName, Target: m.Username, Detail: role}); err != nil {
		return member{}, err
	}
	m.Role = role
	return m, tx.Commit()
}
