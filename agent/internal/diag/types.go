package diag

import (
	"context"
	"crypto/tls"
	"math"
	"net"
	"sort"
	"strings"
	"time"
)

const (
	KindHTTP  = "http"
	KindDNS   = "dns"
	KindDoT   = "dot"
	KindDoH   = "doh"
	KindPMTU  = "pmtu"
	KindPing  = "ping"
	KindTrace = "trace"
)

// Request describes a single diagnostic execution (either scheduled or on-demand).
type Request struct {
	RequestID   string `json:"request_id,omitempty"`
	TaskID      int64  `json:"task_id,omitempty"`
	Kind        string `json:"kind"`                  // http / dns / dot / doh / pmtu / ping / trace
	Target      string `json:"target"`                // URL, domain, IP, or host:port
	IPFamily    string `json:"ip_family,omitempty"`   // auto / ipv4 / ipv6
	Protocol    string `json:"protocol,omitempty"`    // auto / h1 / h2 / h3 / udp / tcp / icmp
	Port        int    `json:"port,omitempty"`        // optional override
	RecordType  string `json:"record_type,omitempty"` // A / AAAA / CNAME / MX / TXT / NS / HTTPS
	Server      string `json:"server,omitempty"`      // DNS/DoT/DoH resolver
	SNI         string `json:"sni,omitempty"`         // optional TLS SNI for DoT
	Count       int    `json:"count,omitempty"`       // ping count
	MaxHops     int    `json:"max_hops,omitempty"`    // trace max hops
	Queries     int    `json:"queries,omitempty"`     // trace queries per hop
	TimeoutSec  int    `json:"timeout_sec,omitempty"` // overall timeout
	IsPeerAgent bool   `json:"is_peer_agent,omitempty"`
}

// Result is the structured output reported back to Backend over WSS.
type Result struct {
	RequestID   string       `json:"request_id,omitempty"`
	TaskID      int64        `json:"task_id,omitempty"`
	Kind        string       `json:"kind"`
	Target      string       `json:"target"`
	TargetIP    string       `json:"target_ip,omitempty"`
	IPFamily    string       `json:"ip_family,omitempty"`
	Success     bool         `json:"success"`
	ErrorKind   string       `json:"error_kind,omitempty"`
	Error       string       `json:"error,omitempty"`
	LatencyMS   float64      `json:"latency_ms,omitempty"`
	TotalMS     float64      `json:"total_ms,omitempty"`
	HTTP        *HTTPResult  `json:"http,omitempty"`
	DNS         *DNSResult   `json:"dns,omitempty"`
	PMTU        *PMTUResult  `json:"pmtu,omitempty"`
	Ping        *PingResult  `json:"ping,omitempty"`
	Trace       *TraceResult `json:"trace,omitempty"`
	CollectedAt string       `json:"collected_at"`
}

type HTTPResult struct {
	URL           string   `json:"url"`
	FinalURL      string   `json:"final_url,omitempty"`
	HTTPStatus    int      `json:"http_status,omitempty"`
	Protocol      string   `json:"protocol,omitempty"`
	ALPN          string   `json:"alpn,omitempty"`
	DNSMS         float64  `json:"dns_ms,omitempty"`
	ConnectMS     float64  `json:"connect_ms,omitempty"`
	TLSMS         float64  `json:"tls_ms,omitempty"`
	TTFBMS        float64  `json:"ttfb_ms,omitempty"`
	TotalMS       float64  `json:"total_ms,omitempty"`
	ResolvedIPs   []string `json:"resolved_ips,omitempty"`
	TLSVersion    string   `json:"tls_version,omitempty"`
	TLSCipher     string   `json:"tls_cipher,omitempty"`
	CertSubject   string   `json:"cert_subject,omitempty"`
	CertIssuer    string   `json:"cert_issuer,omitempty"`
	CertNotAfter  string   `json:"cert_not_after,omitempty"`
	CertDaysLeft  int      `json:"cert_days_left,omitempty"`
	AltSvc        string   `json:"alt_svc,omitempty"`
	H3Advertised  bool     `json:"h3_advertised,omitempty"`
	Redirects     int      `json:"redirects,omitempty"`
	BytesReceived int64    `json:"bytes_received,omitempty"`
	ContentType   string   `json:"content_type,omitempty"`
}

type DNSAnswer struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   uint32 `json:"ttl"`
	Value string `json:"value"`
}

type DNSResult struct {
	Domain            string      `json:"domain"`
	RecordType        string      `json:"record_type"`
	Server            string      `json:"server"`
	Transport         string      `json:"transport"` // udp / tcp / dot / doh
	RCODE             int         `json:"rcode"`
	RCODELabel        string      `json:"rcode_label"`
	Authoritative     bool        `json:"authoritative,omitempty"`
	Truncated         bool        `json:"truncated,omitempty"`
	RecursionAvail    bool        `json:"recursion_avail,omitempty"`
	AuthenticatedData bool        `json:"authenticated_data,omitempty"`
	ConnectMS         float64     `json:"connect_ms,omitempty"`
	TLSMS             float64     `json:"tls_ms,omitempty"`
	QueryMS           float64     `json:"query_ms,omitempty"`
	TotalMS           float64     `json:"total_ms,omitempty"`
	HTTPStatus        int         `json:"http_status,omitempty"`
	ALPN              string      `json:"alpn,omitempty"`
	TLSVersion        string      `json:"tls_version,omitempty"`
	TLSCipher         string      `json:"tls_cipher,omitempty"`
	CertSubject       string      `json:"cert_subject,omitempty"`
	CertDaysLeft      int         `json:"cert_days_left,omitempty"`
	Answers           []DNSAnswer `json:"answers,omitempty"`
	ResolvedIPs       []string    `json:"resolved_ips,omitempty"`
}

type PMTUStep struct {
	SizeBytes int     `json:"size_bytes"`
	Status    string  `json:"status"` // ok / too_big / timeout / error
	RTTMS     float64 `json:"rtt_ms,omitempty"`
	Error     string  `json:"error,omitempty"`
}

type PMTUResult struct {
	Method            string     `json:"method"` // udp_df_echo / quic_initial
	PMTUBytes         int        `json:"pmtu_bytes"`
	QUIC1200OK        bool       `json:"quic_1200_ok"`
	QUIC1280OK        bool       `json:"quic_1280_ok"`
	QUIC1452OK        bool       `json:"quic_1452_ok"`
	BlackholeDetected bool       `json:"blackhole_detected"`
	Steps             []PMTUStep `json:"steps,omitempty"`
}

type PingResult struct {
	ModeUsed  string    `json:"mode_used"` // icmp / tcp
	Sent      int       `json:"sent"`
	Received  int       `json:"received"`
	LossRate  float64   `json:"loss_rate"`
	MinMS     float64   `json:"min_ms,omitempty"`
	AvgMS     float64   `json:"avg_ms,omitempty"`
	P50MS     float64   `json:"p50_ms,omitempty"`
	P95MS     float64   `json:"p95_ms,omitempty"`
	P99MS     float64   `json:"p99_ms,omitempty"`
	MaxMS     float64   `json:"max_ms,omitempty"`
	JitterMS  float64   `json:"jitter_ms,omitempty"`
	StdDevMS  float64   `json:"stddev_ms,omitempty"`
	TTL       int       `json:"ttl,omitempty"`
	SamplesMS []float64 `json:"samples_ms,omitempty"`
}

type TraceHopPeer struct {
	IP      string    `json:"ip"`
	RDNS    string    `json:"rdns,omitempty"`
	ASN     string    `json:"asn,omitempty"`
	Org     string    `json:"org,omitempty"`
	Carrier string    `json:"carrier,omitempty"`
	Country string    `json:"country,omitempty"`
	Prefix  string    `json:"prefix,omitempty"`
	RTTsMS  []float64 `json:"rtts_ms,omitempty"`
	AvgMS   float64   `json:"avg_ms,omitempty"`
}

type TraceHop struct {
	Hop      int            `json:"hop"`
	IP       string         `json:"ip,omitempty"`
	RDNS     string         `json:"rdns,omitempty"`
	ASN      string         `json:"asn,omitempty"`
	Org      string         `json:"org,omitempty"`
	Carrier  string         `json:"carrier,omitempty"`
	Country  string         `json:"country,omitempty"`
	Prefix   string         `json:"prefix,omitempty"`
	RTTsMS   []float64      `json:"rtts_ms,omitempty"`
	AvgMS    float64        `json:"avg_ms,omitempty"`
	MinMS    float64        `json:"min_ms,omitempty"`
	MaxMS    float64        `json:"max_ms,omitempty"`
	LossRate float64        `json:"loss_rate"`
	Timeout  bool           `json:"timeout,omitempty"`
	Peers    []TraceHopPeer `json:"peers,omitempty"`
}

type TraceResult struct {
	ProtocolUsed string     `json:"protocol_used"` // icmp / udp / tcp
	Reached      bool       `json:"reached"`
	TotalHops    int        `json:"total_hops"`
	MaxHops      int        `json:"max_hops"`
	ASPath       []string   `json:"as_path,omitempty"`
	RouteSummary string     `json:"route_summary,omitempty"`
	Hops         []TraceHop `json:"hops"`
}

// Run dispatches a diagnostic request to the appropriate tool.
// PingSample is emitted per packet during real-time streaming diagnostics.
type PingSample struct {
	Seq   int     `json:"seq"`
	OK    bool    `json:"ok"`
	RTTMS float64 `json:"rtt_ms,omitempty"`
	TTL   int     `json:"ttl,omitempty"`
	Mode  string  `json:"mode,omitempty"`
}

// Event streams incremental diagnostic progress back to Backend over WSS.
type Event struct {
	RequestID string      `json:"request_id,omitempty"`
	Kind      string      `json:"kind"`
	Stage     string      `json:"stage"` // start / hop / ping / done
	TargetIP  string      `json:"target_ip,omitempty"`
	IPFamily  string      `json:"ip_family,omitempty"`
	Message   string      `json:"message,omitempty"`
	Hop       *TraceHop   `json:"hop,omitempty"`
	Ping      *PingSample `json:"ping,omitempty"`
}

func Run(ctx context.Context, req Request) Result {
	return RunWithEvents(ctx, req, nil)
}

func RunWithEvents(ctx context.Context, req Request, onEvent func(Event)) Result {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	timeout := time.Duration(req.TimeoutSec) * time.Second
	if timeout <= 0 {
		if kind == KindTrace {
			timeout = 35 * time.Second
		} else {
			timeout = 20 * time.Second
		}
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res := Result{
		RequestID:   req.RequestID,
		TaskID:      req.TaskID,
		Kind:        kind,
		Target:      strings.TrimSpace(req.Target),
		CollectedAt: time.Now().UTC().Format(time.RFC3339),
	}

	emit := func(ev Event) {
		if onEvent == nil {
			return
		}
		ev.RequestID = req.RequestID
		ev.Kind = kind
		onEvent(ev)
	}
	emit(Event{Stage: "start", Message: "开始执行 " + strings.ToUpper(kind)})

	switch kind {
	case KindHTTP:
		return runHTTP(rctx, req, res)
	case KindDNS:
		return runDNS(rctx, req, res)
	case KindDoT:
		return runDoT(rctx, req, res)
	case KindDoH:
		return runDoH(rctx, req, res)
	case KindPMTU:
		return runPMTU(rctx, req, res)
	case KindPing:
		return runPingStream(rctx, req, res, emit)
	case KindTrace:
		return runTraceStream(rctx, req, res, emit)
	default:
		res.ErrorKind = "invalid_kind"
		res.Error = "unsupported diagnostic kind: " + kind
		return res
	}
}

func resolveTargetIP(ctx context.Context, host, family string) (net.IP, string, []string, error) {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		fam := "ipv4"
		if ip.To4() == nil {
			fam = "ipv6"
		}
		return ip, fam, []string{ip.String()}, nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, "", nil, err
	}
	var all []string
	var v4, v6 net.IP
	for _, a := range ips {
		all = append(all, a.IP.String())
		if a.IP.To4() != nil {
			if v4 == nil {
				v4 = a.IP.To4()
			}
		} else if a.IP.To16() != nil {
			if v6 == nil {
				v6 = a.IP
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(family)) {
	case "ipv6":
		if v6 != nil {
			return v6, "ipv6", all, nil
		}
		return nil, "", all, &net.DNSError{Err: "no IPv6 (AAAA) address found", Name: host}
	case "ipv4":
		if v4 != nil {
			return v4, "ipv4", all, nil
		}
		return nil, "", all, &net.DNSError{Err: "no IPv4 (A) address found", Name: host}
	default:
		if v4 != nil {
			return v4, "ipv4", all, nil
		}
		if v6 != nil {
			return v6, "ipv6", all, nil
		}
		return nil, "", all, &net.DNSError{Err: "no IP address resolved", Name: host}
	}
}

func classifyErr(err error) string {
	if err == nil {
		return "ok"
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return "timeout"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "no ipv"):
		return "dns"
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "refused"):
		return "refused"
	case strings.Contains(msg, "reset"):
		return "reset"
	case strings.Contains(msg, "tls") || strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return "tls"
	case strings.Contains(msg, "message too long") || strings.Contains(msg, "emsgsize"):
		return "too_big"
	default:
		return "other"
	}
}

func tlsVersionStr(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS10:
		return "TLS 1.0"
	default:
		return ""
	}
}

func calcRTTStats(samples []float64) (minV, avgV, p50, p95, p99, maxV, stdDev, jitter float64) {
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
	p50 = pct(sorted, 50)
	p95 = pct(sorted, 95)
	p99 = pct(sorted, 99)
	return round3(minV), round3(avgV), round3(p50), round3(p95), round3(p99), round3(maxV), round3(stdDev), round3(jitter)
}

func pct(sorted []float64, p float64) float64 {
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
func durMS(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return round3(float64(d.Microseconds()) / 1000.0)
}
