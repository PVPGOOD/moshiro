package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

var ErrInvalidOrigin = errors.New("invalid origin")

// OriginGuard wraps http.CrossOriginProtection with atomic hot-reload and
// optional loopback allowances for local development.
type OriginGuard struct {
	allowLocal bool
	protection atomic.Pointer[http.CrossOriginProtection]
}

func newOriginGuard(allowLocal bool, origins ...string) (*OriginGuard, error) {
	g := &OriginGuard{allowLocal: allowLocal}
	if err := g.Reload(origins...); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *OriginGuard) Reload(origins ...string) error {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "cross_origin_request"})
	}))
	seen := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		if origin == "" {
			continue
		}
		if _, dup := seen[origin]; dup {
			continue
		}
		seen[origin] = struct{}{}
		if err := p.AddTrustedOrigin(origin); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidOrigin, err)
		}
	}
	g.protection.Store(p)
	return nil
}

func (g *OriginGuard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.allowLocal && isLocalOrigin(r.Header.Get("Origin")) {
			next.ServeHTTP(w, r)
			return
		}
		g.protection.Load().Handler(next).ServeHTTP(w, r)
	})
}

func NormalizeOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.Contains(raw, "*") {
		return "", ErrInvalidOrigin
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalidOrigin
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidOrigin
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", ErrInvalidOrigin
	}
	return scheme + "://" + strings.ToLower(parsed.Host), nil
}

func isLocalOrigin(raw string) bool {
	if raw == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
