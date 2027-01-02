package agent

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"time"

	"moshiro/backend/internal/installcode"
)

const installAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func newInstallCode() (string, error) {
	var code [5]byte
	limit := big.NewInt(int64(len(installAlphabet)))
	for {
		for i := range code {
			n, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return "", err
			}
			code[i] = installAlphabet[n.Int64()]
		}
		if installcode.Valid(string(code[:])) {
			return string(code[:]), nil
		}
	}
}

type installLinks struct{ shell, windows, token string }

func reserveInstallLinks(ctx context.Context, tx *sql.Tx, now, expires string) (installLinks, error) {
	var links installLinks
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_install_links WHERE expires_at <= ?", now); err != nil {
		return links, err
	}
	nonce, err := randomHex(24)
	if err != nil {
		return links, err
	}
	links.token = installToken(nonce)
	for platform, target := range []*string{&links.shell, &links.windows} {
		for range 10 {
			code, err := newInstallCode()
			if err != nil {
				return links, err
			}
			res, err := tx.ExecContext(ctx, "INSERT INTO agent_install_links(code_hash,nonce,windows,expires_at) VALUES(?,?,?,?) ON CONFLICT(code_hash) DO NOTHING", hashToken(code), nonce, platform, expires)
			if err != nil {
				return links, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return links, err
			}
			if n == 1 {
				*target = code
				break
			}
		}
		if *target == "" {
			return links, ErrConflict
		}
	}
	return links, nil
}

func installToken(nonce string) string { return "mst_" + hashToken(nonce)[:24] }

// Both scripts share a single enrollment. Reissuing or consuming the token
// invalidates both links, even before the next expiry sweep.
func (s *Service) ResolveInstallCode(ctx context.Context, code string) (string, bool, error) {
	if !installcode.Valid(code) {
		return "", false, nil
	}
	var nonce string
	var windows bool
	err := s.db.QueryRowContext(ctx, "SELECT nonce,windows FROM agent_install_links WHERE code_hash=? AND expires_at>?", hashToken(code), time.Now().UTC().Format(time.RFC3339)).Scan(&nonce, &windows)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	token := installToken(nonce)
	ok, err := s.HasToken(ctx, token)
	if !ok || err != nil {
		return "", false, err
	}
	return token, windows, nil
}
