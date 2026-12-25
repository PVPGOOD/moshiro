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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

type authGrant struct {
	token    string
	expires  time.Time // zero means persistent config grant
	maxBytes int64
}

// Server hosts token-gated dual-stack TCP (plain TCP + TCP/TLS 1.3) and UDP
// (QUIC streams + QUIC datagram echo + PMTU echo) probe listeners on a single port.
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

	tcpLn     net.Listener
	udpPC     net.PacketConn
	quicTr    *quic.Transport
	quicLn    *quic.Listener
	udpCancel context.CancelFunc

	grants     map[string]authGrant
	peerGrants []authGrant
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

// SetPeerGrants replaces the persistent peer tokens received via config.sync.
func (s *Server) SetPeerGrants(grants []PeerGrant) {
	list := make([]authGrant, 0, len(grants))
	for _, g := range grants {
		tok := strings.TrimSpace(g.Token)
		if tok == "" {
			continue
		}
		maxB := int64(g.MaxBytesMB) * 1024 * 1024
		if maxB <= 0 {
			maxB = 64 * 1024 * 1024
		}
		list = append(list, authGrant{token: tok, maxBytes: maxB})
	}
	s.mu.Lock()
	s.peerGrants = list
	s.mu.Unlock()
}

// Authorize registers a short-lived task token (used for one-off triggers and tests).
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
		if !g.expires.IsZero() && now.After(g.expires) {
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
	for _, g := range s.peerGrants {
		if subtle.ConstantTimeCompare([]byte(raw), []byte(g.token)) == 1 {
			return g, true
		}
	}
	for _, g := range s.grants {
		if !g.expires.IsZero() && now.After(g.expires) {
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

// Reconfigure binds or rebinds dual-stack TCP (TCP + TLS 1.3) and UDP (QUIC + PMTU echo) listeners on port.
func (s *Server) Reconfigure(port int, protocols []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if port < 0 || port > 65535 {
		port = 19400
	}
	wantTCP := false
	wantTLS := false
	wantUDP := false
	for _, p := range protocols {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case ProtocolTCP:
			wantTCP = true
		case ProtocolTLS:
			wantTCP = true
			wantTLS = true
		case ProtocolQUIC:
			wantUDP = true
		}
	}
	if !wantTCP && !wantUDP {
		wantTCP, wantTLS, wantUDP = true, true, true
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

	addr := fmt.Sprintf(":%d", port)
	var errs []string
	boundPort := port

	if wantTCP {
		var tlsCfg *tls.Config
		if wantTLS {
			var err error
			tlsCfg, err = GenerateSelfSignedTLS([]string{"moshiro-tls"})
			if err != nil {
				s.tcpErr = fmt.Sprintf("tls: %v", err)
				errs = append(errs, s.tcpErr)
			}
		}
		if s.tcpErr == "" {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				s.tcpErr = fmt.Sprintf("tcp listen %s: %v", addr, err)
				errs = append(errs, s.tcpErr)
			} else {
				if ta, ok := ln.Addr().(*net.TCPAddr); ok {
					boundPort = ta.Port
				}
				s.tcpLn = ln
				s.tcpReady = true
				go s.acceptTCPMux(ln, tlsCfg)
			}
		}
	}

	if wantUDP {
		udpAddr := fmt.Sprintf(":%d", boundPort)
		qTLS, err := GenerateSelfSignedTLS([]string{QUICALPN})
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
					MaxIdleTimeout:       45 * time.Second,
					KeepAlivePeriod:      15 * time.Second,
					EnableDatagrams:      true,
				}
				qLn, err := tr.Listen(qTLS, qCfg)
				if err != nil {
					_ = tr.Close()
					_ = pc.Close()
					s.quicErr = fmt.Sprintf("quic listen %s: %v", udpAddr, err)
					errs = append(errs, s.quicErr)
				} else {
					uctx, ucancel := context.WithCancel(context.Background())
					s.udpPC = pc
					s.quicTr = tr
					s.quicLn = qLn
					s.udpCancel = ucancel
					s.quicReady = true
					s.quicALPN = QUICALPN
					go s.acceptQUIC(uctx, qLn)
					go s.servePMTUEcho(uctx, tr)
				}
			}
		}
	}

	s.boundPort = boundPort
	if len(errs) > 0 {
		s.lastErr = strings.Join(errs, "; ")
		s.ready = s.tcpLn != nil || s.quicLn != nil
		return fmt.Errorf("%s", s.lastErr)
	}
	s.ready = s.tcpLn != nil || s.quicLn != nil
	return nil
}

func (s *Server) acceptTCPMux(ln net.Listener, tlsCfg *tls.Config) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer conn.Close()
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetNoDelay(true)
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var magic [4]byte
			n, err := io.ReadFull(conn, magic[:])
			_ = conn.SetReadDeadline(time.Time{})
			if err != nil {
				return
			}
			if string(magic[:n]) == RawTCPMagic {
				s.handleRawStream(conn, conn.SetDeadline, nil)
				return
			}
			// TLS record header starts with 0x16 (Handshake)
			if tlsCfg != nil && magic[0] == 0x16 {
				pc := &peekConn{Conn: conn, prefix: magic[:n]}
				tc := tls.Server(pc, tlsCfg)
				_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
				if err := tc.Handshake(); err != nil {
					return
				}
				_ = tc.SetDeadline(time.Time{})
				s.handleRawStream(tc, tc.SetDeadline, nil)
			}
		}(c)
	}
}

func (s *Server) acceptQUIC(ctx context.Context, ln *quic.Listener) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		go func(qc *quic.Conn) {
			defer qc.CloseWithError(0, "done")
			var authed atomic.Bool
			var dgramOnce sync.Once
			startDatagrams := func() {
				authed.Store(true)
				dgramOnce.Do(func() {
					go s.serveQUICDatagrams(ctx, qc, &authed)
				})
			}
			for {
				stream, err := qc.AcceptStream(ctx)
				if err != nil {
					return
				}
				go func(st *quic.Stream) {
					defer st.Close()
					s.handleRawStream(st, st.SetDeadline, startDatagrams)
				}(stream)
			}
		}(conn)
	}
}

func (s *Server) serveQUICDatagrams(ctx context.Context, qc *quic.Conn, authed *atomic.Bool) {
	for {
		msg, err := qc.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		if !authed.Load() || len(msg) < 8 || !bytes.Equal(msg[:4], DatagramReqMagic[:]) {
			continue
		}
		resp := make([]byte, len(msg))
		copy(resp, msg)
		copy(resp[:4], DatagramAckMagic[:])
		_ = qc.SendDatagram(resp)
	}
}

func (s *Server) servePMTUEcho(ctx context.Context, tr *quic.Transport) {
	buf := make([]byte, 2048)
	var ack [10]byte
	copy(ack[:4], PMTUAckMagic[:])
	for {
		n, addr, err := tr.ReadNonQUICPacket(ctx, buf)
		if err != nil {
			return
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
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
		s.tcpLn = nil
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
	s.quicALPN = ""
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
