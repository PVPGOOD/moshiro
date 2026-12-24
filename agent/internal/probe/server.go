package probe

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go/http3"
)

const tokenHeader = "X-Moshiro-Token"

type authGrant struct {
	token    string
	expires  time.Time
	maxBytes int64
}

// Server hosts token-gated dual-stack HTTP/1.1, HTTP/2 (TLS/TCP), and HTTP/3 (QUIC/UDP)
// probe endpoints, supporting live reconfiguration when Backend pushes config.sync.
type Server struct {
	mu        sync.RWMutex
	port      int
	boundPort int
	protocols []string
	ready     bool
	lastErr   string

	tcpLn  net.Listener
	httpS  *http.Server
	udpPC  net.PacketConn
	h3S    *http3.Server
	grants map[string]authGrant
}

func NewServer() *Server {
	return &Server{
		grants: make(map[string]authGrant),
	}
}

// Authorize registers a short-lived task token accepted by probe endpoints.
func (s *Server) Authorize(attemptID, token string, ttl time.Duration, maxBytes int64) {
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 * 1024
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, g := range s.grants {
		if now.After(g.expires) {
			delete(s.grants, k)
		}
	}
	s.grants[attemptID] = authGrant{
		token:    token,
		expires:  now.Add(ttl),
		maxBytes: maxBytes,
	}
}

func (s *Server) checkToken(raw string) (authGrant, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return authGrant{}, false
	}
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, g := range s.grants {
		if now.After(g.expires) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(raw), []byte(g.token)) == 1 {
			return g, true
		}
	}
	return authGrant{}, false
}

func (s *Server) Ready() (ready bool, boundPort int, lastErr string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ready, s.boundPort, s.lastErr
}

// Reconfigure binds or rebinds dual-stack TCP (H1/H2) and UDP (H3) listeners on port.
// Passing port == 0 lets the OS assign an ephemeral port (useful for unit tests).
func (s *Server) Reconfigure(port int, protocols []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if port < 0 || port > 65535 {
		port = 19400
	}
	wantTCP := false
	wantH2 := false
	wantH1 := false
	wantH3 := false
	for _, p := range protocols {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case ProtocolH1:
			wantTCP = true
			wantH1 = true
		case ProtocolH2:
			wantTCP = true
			wantH2 = true
		case ProtocolH3:
			wantH3 = true
		}
	}
	if !wantTCP && !wantH3 {
		wantTCP, wantH1, wantH2, wantH3 = true, true, true, true
	}

	// Skip rebind if port & protocols are unchanged and already ready.
	if s.ready && port != 0 && s.port == port && sameStringSet(s.protocols, protocols) {
		return nil
	}
	s.closeLocked()

	s.port = port
	s.protocols = append([]string(nil), protocols...)
	s.ready = false
	s.lastErr = ""

	handler := s.buildHandler()
	addr := fmt.Sprintf(":%d", port)
	var errs []string
	boundPort := port

	if wantTCP {
		var alpn []string
		if wantH2 {
			alpn = append(alpn, "h2")
		}
		if wantH1 {
			alpn = append(alpn, "http/1.1")
		}
		tlsCfg, err := GenerateSelfSignedTLS(alpn)
		if err != nil {
			errs = append(errs, fmt.Sprintf("tls: %v", err))
		} else {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				errs = append(errs, fmt.Sprintf("tcp listen %s: %v", addr, err))
			} else {
				if ta, ok := ln.Addr().(*net.TCPAddr); ok {
					boundPort = ta.Port
				}
				tlsLn := tls.NewListener(ln, tlsCfg)
				srv := &http.Server{
					Handler:           handler,
					TLSConfig:         tlsCfg,
					ReadHeaderTimeout: 5 * time.Second,
					IdleTimeout:       30 * time.Second,
				}
				if !wantH2 {
					srv.TLSNextProto = make(map[string]func(*http.Server, *tls.Conn, http.Handler))
				}
				s.tcpLn = tlsLn
				s.httpS = srv
				go func() { _ = srv.Serve(tlsLn) }()
			}
		}
	}

	if wantH3 {
		udpAddr := fmt.Sprintf(":%d", boundPort)
		h3TLS, err := GenerateSelfSignedTLS([]string{http3.NextProtoH3})
		if err != nil {
			errs = append(errs, fmt.Sprintf("h3 tls: %v", err))
		} else {
			pc, err := net.ListenPacket("udp", udpAddr)
			if err != nil {
				errs = append(errs, fmt.Sprintf("udp listen %s: %v", udpAddr, err))
			} else {
				if ua, ok := pc.LocalAddr().(*net.UDPAddr); ok && boundPort == 0 {
					boundPort = ua.Port
				}
				h3Srv := &http3.Server{
					Handler:   handler,
					TLSConfig: h3TLS,
				}
				s.udpPC = pc
				s.h3S = h3Srv
				go func() { _ = h3Srv.Serve(pc) }()
			}
		}
	}

	s.boundPort = boundPort
	if len(errs) > 0 {
		s.lastErr = strings.Join(errs, "; ")
		// Mark ready if at least one requested listener succeeded, while still reporting lastErr for degraded visibility.
		s.ready = s.tcpLn != nil || s.udpPC != nil
		return fmt.Errorf("%s", s.lastErr)
	}
	s.ready = s.tcpLn != nil || s.udpPC != nil
	return nil
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

func (s *Server) closeLocked() {
	if s.httpS != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.httpS.Shutdown(ctx)
		cancel()
		s.httpS = nil
	}
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
		s.tcpLn = nil
	}
	if s.h3S != nil {
		_ = s.h3S.Close()
		s.h3S = nil
	}
	if s.udpPC != nil {
		_ = s.udpPC.Close()
		s.udpPC = nil
	}
	s.ready = false
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()
	// Pre-filled deterministic zero/pattern buffer for fast, low-CPU throughput streaming.
	chunk := make([]byte, 32*1024)
	for i := range chunk {
		chunk[i] = byte(i%251 + 1)
	}

	mux.HandleFunc("GET /_probe/ping", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.checkToken(r.Header.Get(tokenHeader)); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("moshiro-pong\n"))
	})

	mux.HandleFunc("GET /_probe/stream", func(w http.ResponseWriter, r *http.Request) {
		grant, ok := s.checkToken(r.Header.Get(tokenHeader))
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		reqBytes, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
		if reqBytes <= 0 {
			reqBytes = 2 * 1024 * 1024
		}
		if reqBytes > grant.maxBytes {
			reqBytes = grant.maxBytes
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(reqBytes, 10))
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		var written int64
		for written < reqBytes {
			if r.Context().Err() != nil {
				return
			}
			n := int64(len(chunk))
			if rem := reqBytes - written; rem < n {
				n = rem
			}
			nw, err := w.Write(chunk[:n])
			written += int64(nw)
			if err != nil {
				return
			}
			if flusher != nil && written%(256*1024) == 0 {
				flusher.Flush()
			}
		}
	})
	return mux
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := make(map[string]int, len(a))
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		if m[s] == 0 {
			return false
		}
		m[s]--
	}
	return true
}
