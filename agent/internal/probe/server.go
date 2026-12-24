package probe

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

const tokenHeader = "X-Moshiro-Token"

type authGrant struct {
	token    string
	expires  time.Time
	maxBytes int64
}

// Server hosts token-gated dual-stack TCP (Raw TCP + TLS H1/H2) and UDP
// (HTTP/3 + Raw QUIC + PMTU echo) probe endpoints on a single port,
// supporting live reconfiguration when Backend pushes config.sync.
type Server struct {
	mu        sync.RWMutex
	port      int
	boundPort int
	protocols []string
	ready     bool
	tcpReady  bool
	quicReady bool
	quicALPN  string
	tcpErr    string
	quicErr   string
	lastErr   string

	rawTCPLn  net.Listener
	tlsChanLn *chanListener
	httpS     *http.Server

	udpPC     net.PacketConn
	quicTr    *quic.Transport
	quicLn    *quic.Listener
	h3S       *http3.Server
	udpCancel context.CancelFunc

	grants map[string]authGrant
}

// ListenerStatus exposes fine-grained TCP and QUIC listener health.
type ListenerStatus struct {
	Ready     bool
	TCPReady  bool
	QUICReady bool
	QUICALPN  string
	BoundPort int
	TCPError  string
	QUICError string
	LastError string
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

func (s *Server) Status() ListenerStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ListenerStatus{
		Ready:     s.ready,
		TCPReady:  s.tcpReady,
		QUICReady: s.quicReady,
		QUICALPN:  s.quicALPN,
		BoundPort: s.boundPort,
		TCPError:  s.tcpErr,
		QUICError: s.quicErr,
		LastError: s.lastErr,
	}
}

// Reconfigure binds or rebinds dual-stack TCP (Raw TCP + H1/H2) and UDP
// (H3 + Raw QUIC + PMTU echo) listeners on port.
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
	wantUDP := false
	for _, p := range protocols {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case ProtocolH1:
			wantTCP = true
			wantH1 = true
		case ProtocolH2:
			wantTCP = true
			wantH2 = true
		case ProtocolTCP:
			wantTCP = true
		case ProtocolH3, ProtocolQUIC:
			wantUDP = true
		}
	}
	if !wantTCP && !wantUDP {
		wantTCP, wantH1, wantH2, wantUDP = true, true, true, true
	}

	if s.ready && port != 0 && s.port == port && sameStringSet(s.protocols, protocols) {
		return nil
	}
	s.closeLocked()

	s.port = port
	s.protocols = append([]string(nil), protocols...)
	s.ready = false
	s.tcpReady = false
	s.quicReady = false
	s.quicALPN = ""
	s.tcpErr = ""
	s.quicErr = ""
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
		if wantH1 || (!wantH1 && !wantH2) {
			alpn = append(alpn, "http/1.1")
		}
		tlsCfg, err := GenerateSelfSignedTLS(alpn)
		if err != nil {
			s.tcpErr = fmt.Sprintf("tls: %v", err)
			errs = append(errs, s.tcpErr)
		} else {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				s.tcpErr = fmt.Sprintf("tcp listen %s: %v", addr, err)
				errs = append(errs, s.tcpErr)
			} else {
				if ta, ok := ln.Addr().(*net.TCPAddr); ok {
					boundPort = ta.Port
				}
				chanLn := newChanListener(ln.Addr())
				srv := &http.Server{
					Handler:           handler,
					TLSConfig:         tlsCfg,
					ReadHeaderTimeout: 5 * time.Second,
					IdleTimeout:       30 * time.Second,
				}
				if !wantH2 {
					srv.TLSNextProto = make(map[string]func(*http.Server, *tls.Conn, http.Handler))
				}
				s.rawTCPLn = ln
				s.tlsChanLn = chanLn
				s.httpS = srv
				s.tcpReady = true
				go func() { _ = srv.Serve(chanLn) }()
				go s.acceptTCPMux(ln, chanLn, tlsCfg)
			}
		}
	}

	if wantUDP {
		udpAddr := fmt.Sprintf(":%d", boundPort)
		qTLS, err := GenerateSelfSignedTLS([]string{http3.NextProtoH3})
		if err != nil {
			s.quicErr = fmt.Sprintf("quic tls: %v", err)
			errs = append(errs, s.quicErr)
		} else {
			pc, err := net.ListenPacket("udp", udpAddr)
			if err != nil {
				s.quicErr = fmt.Sprintf("udp listen %s: %v", udpAddr, err)
				errs = append(errs, s.quicErr)
			} else {
				if ua, ok := pc.LocalAddr().(*net.UDPAddr); ok && boundPort == 0 {
					boundPort = ua.Port
				}
				tr := &quic.Transport{Conn: pc}
				qCfg := &quic.Config{
					HandshakeIdleTimeout: 5 * time.Second,
					MaxIdleTimeout:       20 * time.Second,
					EnableDatagrams:      true,
				}
				qLn, err := tr.Listen(qTLS, qCfg)
				if err != nil {
					_ = tr.Close()
					_ = pc.Close()
					s.quicErr = fmt.Sprintf("quic listen %s: %v", udpAddr, err)
					errs = append(errs, s.quicErr)
				} else {
					h3Srv := &http3.Server{
						Handler:   handler,
						TLSConfig: qTLS,
					}
					uctx, ucancel := context.WithCancel(context.Background())
					s.udpPC = pc
					s.quicTr = tr
					s.quicLn = qLn
					s.h3S = h3Srv
					s.udpCancel = ucancel
					s.quicReady = true
					s.quicALPN = http3.NextProtoH3
					go s.acceptQUICMux(uctx, qLn, h3Srv)
					go s.servePMTUEcho(uctx, tr)
				}
			}
		}
	}

	s.boundPort = boundPort
	if len(errs) > 0 {
		s.lastErr = strings.Join(errs, "; ")
		s.ready = s.rawTCPLn != nil || s.quicLn != nil
		return fmt.Errorf("%s", s.lastErr)
	}
	s.ready = s.rawTCPLn != nil || s.quicLn != nil
	return nil
}

func (s *Server) acceptTCPMux(ln net.Listener, tlsOut *chanListener, tlsCfg *tls.Config) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var magic [4]byte
			n, err := io.ReadFull(conn, magic[:])
			_ = conn.SetReadDeadline(time.Time{})
			if err != nil {
				_ = conn.Close()
				return
			}
			if string(magic[:n]) == RawTCPMagic {
				defer conn.Close()
				s.handleRawStream(conn, conn.SetDeadline)
				return
			}
			pc := &peekConn{Conn: conn, prefix: magic[:n]}
			tc := tls.Server(pc, tlsCfg)
			if !tlsOut.push(tc) {
				_ = tc.Close()
			}
		}(c)
	}
}

func (s *Server) acceptQUICMux(ctx context.Context, ln *quic.Listener, h3Srv *http3.Server) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		go func(qc *quic.Conn) {
			tlsState := qc.ConnectionState().TLS
			if tlsState.ServerName == RawQUICSNI {
				defer qc.CloseWithError(0, "done")
				for {
					stream, err := qc.AcceptStream(ctx)
					if err != nil {
						return
					}
					go func(st *quic.Stream) {
						defer st.Close()
						s.handleRawStream(st, st.SetDeadline)
					}(stream)
				}
			}
			_ = h3Srv.ServeQUICConn(qc)
		}(conn)
	}
}

func (s *Server) servePMTUEcho(ctx context.Context, tr *quic.Transport) {
	buf := make([]byte, 2048)
	var ack [10]byte
	copy(ack[:4], PMTUAckMagic[:])
	for {
		n, addr, err := tr.ReadNonQUICPacket(ctx, buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		if n < 8 || !bytes.Equal(buf[:4], PMTUReqMagic[:]) {
			continue
		}
		copy(ack[4:8], buf[4:8])
		binary.BigEndian.PutUint16(ack[8:10], uint16(n))
		_, _ = tr.WriteTo(ack[:], addr)
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

func (s *Server) closeLocked() {
	if s.udpCancel != nil {
		s.udpCancel()
		s.udpCancel = nil
	}
	if s.httpS != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.httpS.Shutdown(ctx)
		cancel()
		s.httpS = nil
	}
	if s.tlsChanLn != nil {
		_ = s.tlsChanLn.Close()
		s.tlsChanLn = nil
	}
	if s.rawTCPLn != nil {
		_ = s.rawTCPLn.Close()
		s.rawTCPLn = nil
	}
	if s.h3S != nil {
		_ = s.h3S.Close()
		s.h3S = nil
	}
	if s.quicLn != nil {
		_ = s.quicLn.Close()
		s.quicLn = nil
	}
	if s.quicTr != nil {
		_ = s.quicTr.Close()
		s.quicTr = nil
	}
	if s.udpPC != nil {
		_ = s.udpPC.Close()
		s.udpPC = nil
	}
	s.ready = false
	s.tcpReady = false
	s.quicReady = false
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()
	chunk := sharedProbePayload()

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

	mux.HandleFunc("POST /_probe/upload", func(w http.ResponseWriter, r *http.Request) {
		grant, ok := s.checkToken(r.Header.Get(tokenHeader))
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		limited := io.LimitReader(r.Body, grant.maxBytes)
		n, _ := io.Copy(io.Discard, limited)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, "%d\n", n)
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
