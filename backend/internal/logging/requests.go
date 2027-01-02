package logging

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"moshiro/backend/internal/installcode"
)

type requestScopeKey struct{}

type requestScope struct {
	id    string
	actor string
	ip    string
	ua    string
	err   error
}

func scopeFrom(ctx context.Context) *requestScope {
	scope, _ := ctx.Value(requestScopeKey{}).(*requestScope)
	return scope
}

func SetActor(ctx context.Context, username string) {
	if scope := scopeFrom(ctx); scope != nil {
		scope.actor = username
	}
}

func SetClient(ctx context.Context, ip, ua string) {
	if scope := scopeFrom(ctx); scope != nil {
		scope.ip = ip
		scope.ua = ua
	}
}

func Client(ctx context.Context) (ip, ua string) {
	if scope := scopeFrom(ctx); scope != nil {
		return scope.ip, scope.ua
	}
	return "", ""
}

func RequestID(ctx context.Context) string {
	if scope := scopeFrom(ctx); scope != nil {
		return scope.id
	}
	return ""
}

func ReportError(ctx context.Context, err error) {
	if scope := scopeFrom(ctx); scope != nil {
		scope.err = err
		return
	}
	slog.ErrorContext(ctx, "backend operation failed", "error", err)
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *statusWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if w.code == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func RedactInstallPath(p string) string {
	clean := path.Clean(p)
	if len(clean) == 6 && installcode.Valid(clean[1:]) {
		return "/{redacted}"
	}
	if strings.HasPrefix(clean, "/api/v1/agent/install/") {
		return "/api/v1/agent/install/{redacted}"
	}
	return p
}

func LogRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		scope := &requestScope{id: rand.Text()}
		r = r.WithContext(context.WithValue(r.Context(), requestScopeKey{}, scope))
		w.Header().Set("X-Request-ID", scope.id)
		writer := &statusWriter{ResponseWriter: w}
		defer func() {
			failure := recover()
			if failure != nil {
				scope.err = fmt.Errorf("API handler interrupted: %v", failure)
			}
			if failure != nil && failure != http.ErrAbortHandler && writer.code == 0 {
				http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				failure = nil
			}
			logRequest(r, scope, writer.code, started)
			if failure != nil {
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(writer, r)
	})
}

func logRequest(r *http.Request, scope *requestScope, status int, started time.Time) {
	if status == 0 {
		status = http.StatusOK
		if scope.err != nil {
			status = http.StatusInternalServerError
		}
	}
	duration := time.Since(started).Milliseconds()
	path := RedactInstallPath(r.URL.Path)
	if path == r.URL.Path {
		path = r.URL.EscapedPath()
	}
	if len(path) > 256 {
		path = path[:256]
	}
	ctx := r.Context()
	logger := slog.Default().With("request_id", scope.id, "method", r.Method, "path", path,
		"status", status, "started_at", started.UTC(), "elapsed_ms", duration, "actor", scope.actor)
	switch {
	case scope.err != nil:
		logger.ErrorContext(ctx, "API request failed", "error", scope.err)
	case status >= 500:
		logger.ErrorContext(ctx, "API request failed")
	default:
		logger.DebugContext(ctx, "API request")
	}
}
