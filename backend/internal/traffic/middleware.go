package traffic

import (
	"bufio"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"moshiro/backend/internal/logging"
)

type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(r.ResponseWriter).Hijack()
}

func (r *responseRecorder) Flush() {
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

func (r *responseRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func ParseTrustedProxies(csv string) []*net.IPNet {
	var nets []*net.IPNet
	for _, raw := range strings.Split(csv, ",") {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			if ip := net.ParseIP(item); ip != nil {
				bits := 128
				if ip.To4() != nil {
					bits = 32
				}
				nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			}
			continue
		}
		if _, cidr, err := net.ParseCIDR(item); err == nil {
			nets = append(nets, cidr)
		}
	}
	return nets
}

func parseIPNormalized(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ip.String()
	}
	return ""
}

func isTrustedProxy(remoteAddr string, trusted []*net.IPNet) bool {
	if len(trusted) == 0 {
		return false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, n := range trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func ClientIP(r *http.Request, trusted []*net.IPNet) (ip string, country string) {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	if isTrustedProxy(r.RemoteAddr, trusted) {
		country = strings.TrimSpace(r.Header.Get("CF-IPCountry"))
		for _, hdr := range []string{"CF-Connecting-IP", "True-Client-IP"} {
			if parsed := parseIPNormalized(r.Header.Get(hdr)); parsed != "" {
				return parsed, country
			}
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			for _, part := range strings.Split(xff, ",") {
				if parsed := parseIPNormalized(part); parsed != "" {
					return parsed, country
				}
			}
		}
		if parsed := parseIPNormalized(r.Header.Get("X-Real-IP")); parsed != "" {
			return parsed, country
		}
	}
	if parsed := parseIPNormalized(host); parsed != "" {
		return parsed, ""
	}
	return strings.TrimSpace(host), ""
}

func classifyPath(p string) string {
	if strings.HasPrefix(p, "/api/") || p == "/api" {
		return KindAPI
	}
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".js", ".mjs", ".css", ".png", ".jpg", ".jpeg", ".webp", ".svg", ".ico", ".woff", ".woff2", ".map", ".json":
		return KindAsset
	default:
		return KindPage
	}
}

func NormalizePath(raw string) string {
	clean := path.Clean(logging.RedactInstallPath(raw))
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	parts := strings.Split(clean, "/")
	for i, part := range parts {
		if part == "" {
			continue
		}
		if _, err := strconv.ParseInt(part, 10, 64); err == nil {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

// AttachClient stores trusted client IP and User-Agent on the requestScope created by logging.LogRequests.
func AttachClient(trusted []*net.IPNet, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _ := ClientIP(r, trusted)
		ua := strings.TrimSpace(r.UserAgent())
		if len(ua) > 256 {
			ua = ua[:256]
		}
		logging.SetClient(r.Context(), ip, ua)
		next.ServeHTTP(w, r)
	})
}

func Middleware(store *Store, trusted []*net.IPNet, next http.Handler) http.Handler {
	if store == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ip, country := ClientIP(r, trusted)
		if store.IsIPBanned(ip) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":"ip_banned","message":"来源 IP 已被限制访问。"}`))
			return
		}
		ua := strings.TrimSpace(r.UserAgent())
		if len(ua) > 256 {
			ua = ua[:256]
		}
		logging.SetClient(r.Context(), ip, ua)
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		reqBytes := r.ContentLength
		if reqBytes < 0 {
			reqBytes = 0
		}
		normPath := NormalizePath(r.URL.Path)
		kind := classifyPath(normPath)
		store.ObserveResponse(ip, r.Method, logging.RedactInstallPath(r.URL.Path), normPath, kind, rec.status)
		store.Record(Event{
			Ts:        start.Unix(),
			Method:    r.Method,
			Path:      normPath,
			Kind:      kind,
			Status:    rec.status,
			LatencyMs: time.Since(start).Milliseconds(),
			Bytes:     rec.bytes,
			ReqBytes:  reqBytes,
			IP:        ip,
			Country:   country,
			UA:        ua,
			RequestID: w.Header().Get("X-Request-Id"),
		})
		store.mu.RLock()
		obs := store.onBytes
		store.mu.RUnlock()
		if obs != nil {
			obs(start.Unix(), reqBytes, rec.bytes)
		}
	})
}
