package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"time"

	"golang.org/x/net/quic"
)

const alpnProto = "moshiro-probe/1"

// Report matches the probe.report payload in docs/backend-agent-api.md.
type Report struct {
	AttemptID      string  `json:"attempt_id"`
	TaskID         int64   `json:"task_id"`
	Protocol       string  `json:"protocol"`
	Direction      string  `json:"direction"`
	Success        bool    `json:"success"`
	Error          string  `json:"error,omitempty"`
	ConnectMS      float64 `json:"connect_ms"`
	RTTMS          float64 `json:"rtt_ms,omitempty"`
	MinRTTMS       float64 `json:"min_rtt_ms,omitempty"`
	RTTVarMS       float64 `json:"rtt_var_ms,omitempty"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	BytesSent      int64   `json:"bytes_sent"`
	BytesReceived  int64   `json:"bytes_received"`
	CwndBytes      int64   `json:"cwnd_bytes,omitempty"`
	MaxCwndBytes   int64   `json:"max_cwnd_bytes,omitempty"`
	InFlightBytes  int64   `json:"in_flight_bytes,omitempty"`
	LossRate       float64 `json:"loss_rate,omitempty"`
	Retransmits    int64   `json:"retransmits,omitempty"`
}

// GenerateSelfSignedTLS creates an ephemeral TLS certificate for probe sessions.
func GenerateSelfSignedTLS() (*tls.Config, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return nil, err
	}
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "moshiro-probe"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{alpnProto},
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func clientTLSConfig() *tls.Config {
	return &tls.Config{
		// Probe traffic uses ephemeral self-signed certs; authorization is enforced via task tokens.
		InsecureSkipVerify: true,
		NextProtos:         []string{alpnProto},
		MinVersion:         tls.VersionTLS13,
	}
}

func pumpStream(ctx context.Context, rw io.ReadWriter, duration time.Duration, maxBytes int64) (sent, recv int64, elapsed time.Duration, err error) {
	if duration <= 0 {
		duration = 5 * time.Second
	}
	if maxBytes <= 0 {
		maxBytes = 4 * 1024 * 1024
	}
	buf := make([]byte, 32*1024)
	deadline := time.Now().Add(duration)
	start := time.Now()
	for time.Now().Before(deadline) && sent < maxBytes {
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		chunk := int64(len(buf))
		if rem := maxBytes - sent; rem < chunk {
			chunk = rem
		}
		n, werr := rw.Write(buf[:chunk])
		sent += int64(n)
		if werr != nil {
			err = werr
			break
		}
		if fl, ok := rw.(interface{ Flush() error }); ok {
			if ferr := fl.Flush(); ferr != nil {
				err = ferr
				break
			}
		}
		r, rerr := io.ReadFull(rw, buf[:n])
		recv += int64(r)
		if rerr != nil {
			err = rerr
			break
		}
	}
	elapsed = time.Since(start)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	return sent, recv, elapsed, err
}

func mbps(bytes int64, elapsed time.Duration) float64 {
	if bytes <= 0 || elapsed <= 0 {
		return 0
	}
	return float64(bytes*8) / elapsed.Seconds() / 1_000_000
}

// RunTCP executes a TCP connect and echo throughput probe against addr.
func RunTCP(ctx context.Context, addr string, duration time.Duration, maxBytes int64) Report {
	rep := Report{Protocol: "tcp"}
	start := time.Now()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	rep.ConnectMS = float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	sent, recv, elapsed, perr := pumpStream(ctx, conn, duration, maxBytes)
	rep.BytesSent = sent
	rep.BytesReceived = recv
	rep.ThroughputMbps = mbps(recv, elapsed)
	if perr != nil && recv == 0 {
		rep.Error = perr.Error()
		return rep
	}
	rep.Success = true
	return rep
}

// RunQUIC executes a QUIC handshake and echo throughput probe using golang.org/x/net/quic.
func RunQUIC(ctx context.Context, addr string, duration time.Duration, maxBytes int64) Report {
	rep := Report{Protocol: "quic"}
	ep, err := quic.Listen("udp", "0.0.0.0:0", nil)
	if err != nil {
		rep.Error = fmt.Sprintf("quic local endpoint: %v", err)
		return rep
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ep.Close(cctx)
	}()

	start := time.Now()
	conn, err := ep.Dial(ctx, "udp", addr, &quic.Config{TLSConfig: clientTLSConfig()})
	rep.ConnectMS = float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer conn.Close()

	stream, err := conn.NewStream(ctx)
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer stream.Close()

	sent, recv, elapsed, perr := pumpStream(ctx, stream, duration, maxBytes)
	rep.BytesSent = sent
	rep.BytesReceived = recv
	rep.ThroughputMbps = mbps(recv, elapsed)
	if perr != nil && recv == 0 {
		rep.Error = perr.Error()
		return rep
	}
	rep.Success = true
	return rep
}

// StartTCPEcho starts a TCP echo listener for probe sessions.
func StartTCPEcho(ctx context.Context, addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	return ln, nil
}

// StartQUICEcho starts a QUIC echo listener using golang.org/x/net/quic.
func StartQUICEcho(ctx context.Context, addr string, tlsCfg *tls.Config) (*quic.Endpoint, error) {
	ep, err := quic.Listen("udp", addr, &quic.Config{TLSConfig: tlsCfg})
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ep.Close(cctx)
	}()
	go func() {
		for {
			conn, err := ep.Accept(ctx)
			if err != nil {
				return
			}
			go func(c *quic.Conn) {
				defer c.Close()
				for {
					st, err := c.AcceptStream(ctx)
					if err != nil {
						return
					}
					go func(s *quic.Stream) {
						defer s.Close()
						buf := make([]byte, 32*1024)
						for {
							n, rerr := s.Read(buf)
							if n > 0 {
								if _, werr := s.Write(buf[:n]); werr != nil {
									return
								}
								if ferr := s.Flush(); ferr != nil {
									return
								}
							}
							if rerr != nil {
								return
							}
						}
					}(st)
				}
			}(conn)
		}
	}()
	return ep, nil
}
