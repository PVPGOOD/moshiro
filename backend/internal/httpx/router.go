package httpx

import (
	"net/http"

	"moshiro/backend/internal/logging"
)

// Handler handles an API request and returns either a Result or an error.
type Handler func(r *http.Request) (Result, error)

// Endpoint pairs an HTTP route with its declarative security Policy.
type Endpoint struct {
	Method  string
	Path    string
	Policy  Policy
	Handler Handler
}

// Config configures shared bottom-layer middleware dependencies.
type Config struct {
	SessionWrap func(http.Handler) http.Handler
	Auth        Authenticator
	StepUp      StepUpVerifier
	Captcha     CaptchaVerifier
	Limiter     *RateLimiter
}

// Router registers Endpoints onto an http.ServeMux with unified enforcement.
type Router struct {
	mux     *http.ServeMux
	session func(http.Handler) http.Handler
	auth    Authenticator
	stepUp  StepUpVerifier
	captcha CaptchaVerifier
	limiter *RateLimiter
}

func NewRouter(mux *http.ServeMux, cfg Config) *Router {
	limiter := cfg.Limiter
	if limiter == nil {
		limiter = NewRateLimiter()
	}
	return &Router{
		mux:     mux,
		session: cfg.SessionWrap,
		auth:    cfg.Auth,
		stepUp:  cfg.StepUp,
		captcha: cfg.Captcha,
		limiter: limiter,
	}
}

func (rt *Router) Register(ep Endpoint) {
	pattern := ep.Method + " " + ep.Path
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := ep.Handler(r)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		status := res.Status
		if status == 0 {
			status = http.StatusOK
		}
		WriteJSON(w, status, res.Body)
	})

	// StepUp runs after authentication so the verifier receives the Principal.
	if ep.Policy.StepUp && rt.stepUp != nil {
		next := h
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				WriteError(w, r, ErrUnauthorized)
				return
			}
			if err := rt.stepUp.Verify(r, p); err != nil {
				WriteError(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	// Authentication and optional role enforcement.
	if ep.Policy.Auth || ep.Policy.Role != "" {
		next := h
		requiredRole := ep.Policy.Role
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rt.auth == nil {
				WriteError(w, r, ErrUnauthorized)
				return
			}
			p, ok, err := rt.auth.Authenticate(r)
			if err != nil {
				WriteError(w, r, err)
				return
			}
			if !ok {
				WriteError(w, r, ErrUnauthorized)
				return
			}
			logging.SetActor(r.Context(), p.Username)
			if requiredRole != "" && p.Role != requiredRole {
				WriteError(w, r, ErrForbidden)
				return
			}
			r = r.WithContext(WithPrincipal(r.Context(), p))
			next.ServeHTTP(w, r)
		})
	}

	// Captcha hook runs before expensive auth/mutation work.
	if ep.Policy.Captcha && rt.captcha != nil {
		next := h
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := rt.captcha.Verify(r); err != nil {
				WriteError(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	// Per-route, per-IP rate limiting runs early.
	if ep.Policy.RateLimit != RateNone {
		next := h
		preset := ep.Policy.RateLimit
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rt.limiter.Allow(pattern, r, preset) {
				WriteError(w, r, ErrTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	// Session wrapper runs outermost when the endpoint reads/writes sessions.
	if rt.session != nil && (ep.Policy.Session || ep.Policy.Auth || ep.Policy.Role != "") {
		h = rt.session(h)
	}

	rt.mux.Handle(pattern, h)
}

func (rt *Router) RegisterAll(endpoints ...Endpoint) {
	for _, ep := range endpoints {
		rt.Register(ep)
	}
}
