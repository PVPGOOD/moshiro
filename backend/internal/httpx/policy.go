package httpx

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"moshiro/backend/internal/logging"
)

// RatePreset selects a per-(route, client IP) token bucket profile.
type RatePreset uint8

const (
	RateNone RatePreset = iota
	RateRead
	RateWrite
	RateAuthStrict
	RateSetup
)

type rateProfile struct {
	perSec rate.Limit
	burst  int
}

var rateProfiles = map[RatePreset]rateProfile{
	RateRead:       {perSec: 30, burst: 100},
	RateWrite:      {perSec: 4, burst: 12},
	RateAuthStrict: {perSec: 2, burst: 10},
	RateSetup:      {perSec: rate.Every(30 * time.Second), burst: 5},
}

// Sensitive classifies a high-risk endpoint for traffic alerting and audit correlation.
type Sensitive struct {
	Label       string
	Tone        string
	AuditAction string
}

// Policy declares the security requirements enforced uniformly for an endpoint.
type Policy struct {
	Session   bool
	Auth      bool
	Role      string
	RateLimit RatePreset
	StepUp    bool
	Captcha   bool
	Sensitive *Sensitive
}

// Principal represents the authenticated caller resolved by Authenticator.
type Principal struct {
	ID       int64
	Username string
	Role     string
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Authenticator resolves the caller identity from the incoming request.
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, bool, error)
}

// StepUpVerifier is a pluggable hook for future 2FA / re-authentication checks.
type StepUpVerifier interface {
	Verify(r *http.Request, p Principal) error
}

// CaptchaVerifier is a pluggable hook for future anti-bot / captcha verification.
type CaptchaVerifier interface {
	Verify(r *http.Request) error
}

type bucketEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// RateLimiter maintains bounded per-(route, client IP) token buckets.
type RateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucketEntry
	nextGC  time.Time
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		buckets: make(map[string]*bucketEntry),
		nextGC:  time.Now().Add(2 * time.Minute),
	}
}

func (l *RateLimiter) Allow(route string, r *http.Request, preset RatePreset) bool {
	profile, ok := rateProfiles[preset]
	if !ok {
		return true
	}
	now := time.Now()
	ip := clientIP(r)
	if preset == RateSetup {
		// AttachClient resolves the caller behind the configured trusted proxy.
		if resolved, _ := logging.Client(r.Context()); resolved != "" {
			ip = resolved
		}
	}
	key := route + "|" + ip

	l.mu.Lock()
	defer l.mu.Unlock()
	if now.After(l.nextGC) {
		for k, entry := range l.buckets {
			if now.Sub(entry.lastSeen) > 5*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.nextGC = now.Add(2 * time.Minute)
	}
	entry, exists := l.buckets[key]
	if !exists {
		entry = &bucketEntry{limiter: rate.NewLimiter(profile.perSec, profile.burst)}
		l.buckets[key] = entry
	}
	entry.lastSeen = now
	return entry.limiter.Allow()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
