package console

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alexedwards/argon2id"
	"golang.org/x/time/rate"
)

const (
	adminRole  = "admin"
	viewerRole = "viewer"
	memberCols = "id, username, email, email_verified_at, role, created_at"
)

var (
	errForbidden       = errors.New("administrator required")
	errLastAdmin       = errors.New("last administrator must retain access")
	errSelfAction      = errors.New("cannot delete current account")
	errInvalidRole     = errors.New("invalid role")
	errInvalidInput    = errors.New("invalid credentials format")
	errInvalidEmail    = errors.New("invalid email format")
	errEmailUsed       = errors.New("email already registered")
	errLogin           = errors.New("invalid username or password")
	errCurrentPassword = errors.New("current password is incorrect")
	errUsernameUsed    = errors.New("username already registered")
	errBusy            = errors.New("password requests are rate limited")
	usernamePattern    = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)
)

const memberSchema = `
CREATE TABLE IF NOT EXISTS members (
    id INTEGER PRIMARY KEY,
    username TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin', 'viewer')),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);`

var roleLabels = map[string]string{
	adminRole:  "管理员",
	viewerRole: "只读",
}

func roleLabel(role string) string {
	if label, ok := roleLabels[role]; ok {
		return label
	}
	return role
}

type member struct {
	ID            int64  `json:"id"`
	Username      string `json:"username"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Role          string `json:"role"`
	RoleLabel     string `json:"role_label"`
	CreatedAt     string `json:"created_at"`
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

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	parsed, err := mail.ParseAddress(email)
	return err == nil && parsed.Name == "" && strings.EqualFold(parsed.Address, email)
}

func validPassword(password string) bool {
	length := utf8.RuneCountInString(password)
	if length < 8 || length > 128 {
		return false
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
		if hasLetter && hasDigit {
			return true
		}
	}
	return false
}

func validCredentials(username, password string) bool {
	return usernamePattern.MatchString(username) && validPassword(password)
}

func scanMember(row interface{ Scan(...any) error }) (member, error) {
	var m member
	var verifiedAt string
	err := row.Scan(&m.ID, &m.Username, &m.Email, &verifiedAt, &m.Role, &m.CreatedAt)
	m.EmailVerified = verifiedAt != ""
	m.RoleLabel = roleLabel(m.Role)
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
	var verifiedAt, hash string
	err := s.db.QueryRowContext(ctx, `SELECT `+memberCols+`, password_hash FROM members WHERE username = ?`, username).
		Scan(&m.ID, &m.Username, &m.Email, &verifiedAt, &m.Role, &m.CreatedAt, &hash)
	m.EmailVerified = verifiedAt != ""
	m.RoleLabel = roleLabel(m.Role)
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

func (s memberDirectory) hashPassword(password string) (string, error) {
	return argon2id.CreateHash(password, argon2id.DefaultParams)
}

func insertMember(ctx context.Context, tx *sql.Tx, username, email, hash, role string) (member, error) {
	m, err := scanMember(tx.QueryRowContext(ctx, `
		INSERT INTO members (username, email, password_hash, role) VALUES (?, ?, ?, ?)
		RETURNING `+memberCols, username, email, hash, role))
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "UNIQUE constraint failed: members.username") {
			return member{}, errUsernameUsed
		}
		if strings.Contains(msg, "UNIQUE constraint failed: members.email") {
			return member{}, errEmailUsed
		}
		return member{}, err
	}
	return m, nil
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
	hash, err := s.hashPassword(password)
	if err != nil {
		return member{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	m, err := insertMember(ctx, tx, username, "", hash, viewerRole)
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

func requireAdminTx(ctx context.Context, tx *sql.Tx, actorID int64) (member, error) {
	actor, err := getMember(ctx, tx, actorID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && actor.Role != adminRole) {
		return member{}, errForbidden
	}
	return actor, err
}

func (s memberDirectory) Create(ctx context.Context, actorID int64, username, email, password, role string) (member, error) {
	username = normalizeUsername(username)
	email = normalizeEmail(email)
	if !validCredentials(username, password) {
		return member{}, errInvalidInput
	}
	if email != "" && !validEmail(email) {
		return member{}, errInvalidEmail
	}
	if role != adminRole && role != viewerRole {
		return member{}, errInvalidRole
	}
	if !s.acquireHashSlot() {
		return member{}, errBusy
	}
	defer func() { <-s.hashing }()
	hash, err := s.hashPassword(password)
	if err != nil {
		return member{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	actor, err := requireAdminTx(ctx, tx, actorID)
	if err != nil {
		return member{}, err
	}
	m, err := insertMember(ctx, tx, username, email, hash, role)
	if err != nil {
		return member{}, err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "member_created", Actor: actor.Username, Target: m.Username, Detail: role}); err != nil {
		return member{}, err
	}
	return m, tx.Commit()
}

func (s memberDirectory) SetRole(ctx context.Context, actorID, targetID int64, role string) (member, error) {
	if role != adminRole && role != viewerRole {
		return member{}, errInvalidRole
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	actor, err := requireAdminTx(ctx, tx, actorID)
	if err != nil {
		return member{}, err
	}
	m, err := getMember(ctx, tx, targetID)
	if err != nil {
		return member{}, err
	}
	if m.Role == adminRole && role == viewerRole {
		counts, err := countMembers(ctx, tx)
		if err != nil {
			return member{}, err
		}
		if counts.Admins == 1 {
			return member{}, errLastAdmin
		}
	}
	if m.Role == role {
		return m, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE members SET role = ? WHERE id = ?`, role, targetID); err != nil {
		return member{}, err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "role_changed", Actor: actor.Username, Target: m.Username, Detail: role}); err != nil {
		return member{}, err
	}
	m.Role = role
	m.RoleLabel = roleLabel(role)
	return m, tx.Commit()
}

func (s memberDirectory) UpdateProfile(ctx context.Context, actorID int64, username, email string) (member, error) {
	username = normalizeUsername(username)
	email = normalizeEmail(email)
	if !usernamePattern.MatchString(username) {
		return member{}, errInvalidInput
	}
	if email != "" && !validEmail(email) {
		return member{}, errInvalidEmail
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	current, err := getMember(ctx, tx, actorID)
	if err != nil {
		return member{}, err
	}
	if current.Username == username && current.Email == email {
		return current, nil
	}
	var updated member
	var verifiedAt string
	var query string
	if current.Email != email {
		query = `UPDATE members SET username = ?, email = ?, email_verified_at = '' WHERE id = ? RETURNING ` + memberCols
	} else {
		query = `UPDATE members SET username = ?, email = ? WHERE id = ? RETURNING ` + memberCols
	}
	err = tx.QueryRowContext(ctx, query, username, email, actorID).
		Scan(&updated.ID, &updated.Username, &updated.Email, &verifiedAt, &updated.Role, &updated.CreatedAt)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "UNIQUE constraint failed: members.username") {
			return member{}, errUsernameUsed
		}
		if strings.Contains(msg, "UNIQUE constraint failed: members.email") {
			return member{}, errEmailUsed
		}
		return member{}, err
	}
	updated.EmailVerified = verifiedAt != ""
	detail := ""
	if current.Username != username {
		detail = "username:" + username
	}
	if current.Email != email {
		if detail != "" {
			detail += ","
		}
		detail += "email_updated"
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "profile_updated", Actor: updated.Username, Detail: detail}); err != nil {
		return member{}, err
	}
	return updated, tx.Commit()
}

func (s memberDirectory) ChangePassword(ctx context.Context, actorID int64, currentPassword, newPassword string) (member, error) {
	if !validPassword(newPassword) {
		return member{}, errInvalidInput
	}
	if !s.acquireHashSlot() {
		return member{}, errBusy
	}
	defer func() { <-s.hashing }()
	var m member
	var verifiedAt, hash string
	err := s.db.QueryRowContext(ctx, `SELECT `+memberCols+`, password_hash FROM members WHERE id = ?`, actorID).
		Scan(&m.ID, &m.Username, &m.Email, &verifiedAt, &m.Role, &m.CreatedAt, &hash)
	if err != nil {
		return member{}, err
	}
	m.EmailVerified = verifiedAt != ""
	valid, err := argon2id.ComparePasswordAndHash(currentPassword, hash)
	if err != nil {
		return member{}, err
	}
	if !valid {
		return member{}, errCurrentPassword
	}
	newHash, err := s.hashPassword(newPassword)
	if err != nil {
		return member{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return member{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE members SET password_hash = ? WHERE id = ?`, newHash, actorID); err != nil {
		return member{}, err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "password_changed", Actor: m.Username}); err != nil {
		return member{}, err
	}
	return m, tx.Commit()
}

func (s memberDirectory) Delete(ctx context.Context, actorID, targetID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := requireAdminTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if actor.ID == targetID {
		return errSelfAction
	}
	target, err := getMember(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if target.Role == adminRole {
		counts, err := countMembers(ctx, tx)
		if err != nil {
			return err
		}
		if counts.Admins == 1 {
			return errLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM members WHERE id = ?`, targetID); err != nil {
		return err
	}
	if err := s.audit.Record(ctx, tx, auditEvent{Action: "member_deleted", Actor: actor.Username, Target: target.Username}); err != nil {
		return err
	}
	return tx.Commit()
}
