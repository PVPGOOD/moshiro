package probe

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math"
	"math/big"
	"net"
	"sort"
	"strings"
	"time"
)

const (
	ProtocolTCP  = "tcp"
	ProtocolTLS  = "tls"
	ProtocolQUIC = "quic"

	QUICALPN    = "moshiro-quic"
	QUICSNI     = "quic.moshiro.probe"
	TLSSNI      = "tls.moshiro.probe"
	RawTCPMagic = "MSHP"
)

// PMTUReqMagic and PMTUAckMagic have top 2 bits == 0 so quic.Transport routes
// them to ReadNonQUICPacket cleanly on the shared UDP probe port.
var (
	PMTUReqMagic     = [4]byte{0x00, 'M', 'P', 'M'}
	PMTUAckMagic     = [4]byte{0x00, 'M', 'P', 'A'}
	DatagramReqMagic = [4]byte{'M', 'Q', 'D', 'P'}
	DatagramAckMagic = [4]byte{'M', 'Q', 'D', 'A'}
)

// StateTransition records a timestamped connection state-machine transition.
type StateTransition struct {
	State     string  `json:"state"`
	ElapsedMS float64 `json:"elapsed_ms"`
}

// PeerGrant authorizes incoming probes for a configured task without per-run handshakes.
type PeerGrant struct {
	TaskID     int64  `json:"task_id"`
	Token      string `json:"token"`
	MaxBytesMB int    `json:"max_bytes_mb"`
}

// Schedule is a declarative probe task pushed from Backend via config.sync so Agents run autonomously.
type Schedule struct {
	TaskID            int64    `json:"task_id"`
	Direction         string   `json:"direction"`
	SourceAgentID     int64    `json:"source_agent_id"`
	TargetAgentID     int64    `json:"target_agent_id"`
	TargetHost        string   `json:"target_host"`
	TargetHostV4      string   `json:"target_host_v4,omitempty"`
	TargetHostV6      string   `json:"target_host_v6,omitempty"`
	TargetPort        int      `json:"target_port"`
	Protocols         []string `json:"protocols"`
	IPFamily          string   `json:"ip_family,omitempty"`
	Token             string   `json:"token"`
	LightEnabled      bool     `json:"light_enabled"`
	LightIntervalSec  int      `json:"light_interval_sec"`
	LightPayloadBytes int      `json:"light_payload_bytes"`
	BulkEnabled       bool     `json:"bulk_enabled"`
	BulkIntervalSec   int      `json:"bulk_interval_sec"`
	DurationSec       int      `json:"duration_sec"`
	MaxBytesMB        int      `json:"max_bytes_mb"`
	MaxBandwidthMB    int      `json:"max_bandwidth_mb,omitempty"`
}

// LightSample is a single high-frequency small-packet probe observation batched to Backend.
type LightSample struct {
	TaskID       int64   `json:"task_id"`
	Direction    string  `json:"direction"`
	Protocol     string  `json:"protocol"`
	IPFamily     string  `json:"ip_family"`
	TS           int64   `json:"ts"`
	Seq          uint32  `json:"seq"`
	OK           bool    `json:"ok"`
	RTTMS        float64 `json:"rtt_ms,omitempty"`
	ConnectMS    float64 `json:"connect_ms,omitempty"`
	TLSMS        float64 `json:"tls_ms,omitempty"`
	RetransDelta int64   `json:"retrans_delta,omitempty"`
	ErrorKind    string  `json:"error_kind,omitempty"`
}

// Report captures a full bulk probe run (throughput, CWND, handshake, RTT stats, and transport telemetry).
type Report struct {
	AttemptID        string            `json:"attempt_id"`
	TaskID           int64             `json:"task_id"`
	SourceAgentID    int64             `json:"source_agent_id,omitempty"`
	TargetAgentID    int64             `json:"target_agent_id,omitempty"`
	Protocol         string            `json:"protocol"`
	IPFamily         string            `json:"ip_family,omitempty"`
	RemoteIP         string            `json:"remote_ip,omitempty"`
	ALPN             string            `json:"alpn,omitempty"`
	TLSVersion       string            `json:"tls_version,omitempty"`
	TLSCipher        string            `json:"tls_cipher,omitempty"`
	Direction        string            `json:"direction"`
	Success          bool              `json:"success"`
	ErrorKind        string            `json:"error_kind,omitempty"`
	Error            string            `json:"error,omitempty"`
	FinalState       string            `json:"final_state,omitempty"`
	FailedStage      string            `json:"failed_stage,omitempty"`
	TCPState         string            `json:"tcp_state,omitempty"`
	CAState          string            `json:"ca_state,omitempty"`
	StateTrace       []StateTransition `json:"state_trace,omitempty"`
	ConnectMS        float64           `json:"connect_ms"`
	TLSMS            float64           `json:"tls_ms,omitempty"`
	TTFBMS           float64           `json:"ttfb_ms,omitempty"`
	TotalMS          float64           `json:"total_ms,omitempty"`
	RTTMS            float64           `json:"rtt_ms,omitempty"`
	MinRTTMS         float64           `json:"min_rtt_ms,omitempty"`
	RTTP50MS         float64           `json:"rtt_p50_ms,omitempty"`
	RTTP95MS         float64           `json:"rtt_p95_ms,omitempty"`
	RTTP99MS         float64           `json:"rtt_p99_ms,omitempty"`
	RTTMaxMS         float64           `json:"rtt_max_ms,omitempty"`
	RTTVarMS         float64           `json:"rtt_var_ms,omitempty"`
	RTTJitterMS      float64           `json:"rtt_jitter_ms,omitempty"`
	TailRatio        float64           `json:"tail_ratio,omitempty"`
	RTTSamplesMS     []float64         `json:"rtt_samples_ms,omitempty"`
	ThroughputMbps   float64           `json:"throughput_mbps"`
	UploadMbps       float64           `json:"upload_mbps,omitempty"`
	BytesSent        int64             `json:"bytes_sent"`
	BytesReceived    int64             `json:"bytes_received"`
	CwndBytes        int64             `json:"cwnd_bytes,omitempty"`
	MaxCwndBytes     int64             `json:"max_cwnd_bytes,omitempty"`
	InFlightBytes    int64             `json:"in_flight_bytes,omitempty"`
	PMTUBytes        int               `json:"pmtu_bytes,omitempty"`
	CongestionAlgo   string            `json:"congestion_algo,omitempty"`
	DeliveryRateMbps float64           `json:"delivery_rate_mbps,omitempty"`
	PacingRateMbps   float64           `json:"pacing_rate_mbps,omitempty"`
	LossRate         float64           `json:"loss_rate,omitempty"`
	Retransmits      int64             `json:"retransmits,omitempty"`
	TransportMeta    map[string]any    `json:"transport_meta,omitempty"`
}

func (r *Report) transition(start time.Time, state string) {
	r.FinalState = state
	r.StateTrace = append(r.StateTrace, StateTransition{
		State:     state,
		ElapsedMS: ms(time.Since(start)),
	})
}

func (r *Report) fail(start time.Time, stage string, err error) {
	r.FailedStage = stage
	if err != nil {
		r.ErrorKind = classifyError(err)
		r.Error = err.Error()
	}
	r.transition(start, "failed_"+stage)
	r.TotalMS = ms(time.Since(start))
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	default:
		return ""
	}
}

// Target describes a single bulk protocol probe run against a peer Agent.
type Target struct {
	AttemptID      string
	TaskID         int64
	SourceAgentID  int64
	TargetAgentID  int64
	Direction      string
	Host           string
	Port           int
	Protocol       string // tcp / tls / quic
	IPFamily       string // auto / ipv4 / ipv6
	TaskToken      string
	Duration       time.Duration
	MaxBytes       int64
	MaxBandwidthMB int // MB/s pacing cap (0 = unlimited)
	RTTSamples     int
}

// GenerateSelfSignedTLS creates an ephemeral TLS 1.3 certificate for probe listeners.
func GenerateSelfSignedTLS(nextProtos []string) (*tls.Config, error) {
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
		NotAfter:     time.Now().Add(7 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		DNSNames:     []string{"localhost", "moshiro-probe", TLSSNI, QUICSNI},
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
		NextProtos:   nextProtos,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func classifyError(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, contextDeadlineErr) || strings.Contains(strings.ToLower(err.Error()), "timeout") || strings.Contains(strings.ToLower(err.Error()), "deadline") {
		return "timeout"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused"):
		return "refused"
	case strings.Contains(msg, "stateless reset"):
		return "stateless_reset"
	case strings.Contains(msg, "reset by peer") || strings.Contains(msg, "forcibly closed"):
		return "reset"
	case strings.Contains(msg, "no recent network activity") || strings.Contains(msg, "idle timeout"):
		return "idle_timeout"
	case strings.Contains(msg, "handshake") && strings.Contains(msg, "timeout"):
		return "handshake_timeout"
	case strings.Contains(msg, "tls") || strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return "tls"
	case strings.Contains(msg, "quic") || strings.Contains(msg, "application error"):
		return "quic"
	case strings.Contains(msg, "eof"):
		return "eof"
	default:
		return "other"
	}
}

var contextDeadlineErr = errors.New("context deadline exceeded")

func computeRTTStats(samples []float64) (minV, avgV, p50, p95, p99, maxV, stdDev, jitter, tailRatio float64) {
	if len(samples) == 0 {
		return
	}
	var sum float64
	minV, maxV = samples[0], samples[0]
	for i, v := range samples {
		sum += v
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
		if i > 0 {
			jitter += math.Abs(v - samples[i-1])
		}
	}
	avgV = sum / float64(len(samples))
	if len(samples) > 1 {
		jitter /= float64(len(samples) - 1)
	}
	var variance float64
	for _, v := range samples {
		d := v - avgV
		variance += d * d
	}
	stdDev = math.Sqrt(variance / float64(len(samples)))

	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	p50 = percentileSorted(sorted, 50)
	p95 = percentileSorted(sorted, 95)
	p99 = percentileSorted(sorted, 99)
	if p50 > 0 {
		tailRatio = p99 / p50
	}
	return round3(minV), round3(avgV), round3(p50), round3(p95), round3(p99), round3(maxV), round3(stdDev), round3(jitter), round2(tailRatio)
}

func percentileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func ms(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return round3(float64(d.Microseconds()) / 1000.0)
}
