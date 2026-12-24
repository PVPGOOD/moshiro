package system

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const claimAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

var ErrInvalidClaim = errors.New("invalid claim code")

// Claim holds a one-time initialization claim code in memory only.
type Claim struct {
	mu     sync.Mutex
	code   string
	digest [32]byte
	active bool
}

func (c *Claim) Issue() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	chars := make([]byte, len(raw))
	for i, b := range raw {
		chars[i] = claimAlphabet[int(b)%len(claimAlphabet)]
	}
	code := fmt.Sprintf("%s-%s-%s", chars[0:4], chars[4:8], chars[8:12])
	c.mu.Lock()
	c.code = code
	c.digest = hashClaim(code)
	c.active = true
	c.mu.Unlock()
	return code, nil
}

func (c *Claim) Code() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return ""
	}
	return c.code
}

func (c *Claim) Verify(raw string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return false
	}
	candidate := hashClaim(raw)
	return subtle.ConstantTimeCompare(c.digest[:], candidate[:]) == 1
}

func (c *Claim) Clear() {
	c.mu.Lock()
	c.active = false
	c.code = ""
	c.digest = [32]byte{}
	c.mu.Unlock()
}

func hashClaim(raw string) [32]byte {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return sha256.Sum256([]byte(b.String()))
}
