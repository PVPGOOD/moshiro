package probe

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// Run executes a single protocol probe (h1, h2, or h3) against Target,
// collecting handshake timings, multi-sample RTT percentiles/tail latency,
// bounded throughput, and underlying TCP_INFO or QUIC ConnectionStats.
func Run(ctx context.Context, t Target) Report {
	proto := strings.ToLower(strings.TrimSpace(t.Protocol))
	if proto != ProtocolH1 && proto != ProtocolH2 && proto != ProtocolH3 {
		proto = ProtocolH1
	}
	if t.Duration <= 0 {
		t.Duration = 8 * time.Second
	}
	if t.MaxBytes <= 0 {
		t.MaxBytes = 4 * 1024 * 1024
	}
	if t.RTTSamples <= 0 {
		t.RTTSamples = 16
	}
	rep := Report{
		AttemptID:     t.AttemptID,
		TaskID:        t.TaskID,
		SourceAgentID: t.SourceAgentID,
		TargetAgentID: t.TargetAgentID,
		Protocol:      proto,
		Direction:     t.Direction,
		TransportMeta: make(map[string]any),
	}

	if proto == ProtocolH3 {
		return runH3(ctx, t, rep)
	}
	return runTCPHTTP(ctx, t, rep)
}

func tcpNetworkForFamily(family string) string {
	switch strings.ToLower(strings.TrimSpace(family)) {
	case "ipv4":
		return "tcp4"
	case "ipv6":
		return "tcp6"
	default:
		return "tcp"
	}
}

func udpNetworkForFamily(family string) string {
	switch strings.ToLower(strings.TrimSpace(family)) {
	case "ipv4":
		return "udp4"
	case "ipv6":
		return "udp6"
	default:
		return "udp"
	}
}

func ipFamilyOf(addr string) (family, ip string) {
	h := addr
	if host, _, err := net.SplitHostPort(addr); err == nil {
		h = host
	}
	parsed := net.ParseIP(h)
	if parsed == nil {
		return "ipv4", h
	}
	if parsed.To4() != nil {
		return "ipv4", parsed.String()
	}
	return "ipv6", parsed.String()
}

func runTCPHTTP(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	network := tcpNetworkForFamily(t.IPFamily)

	var connMu sync.Mutex
	var lastTCPConn *net.TCPConn
	var remoteAddr string

	tlsCfg := &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
	}
	tr := &http.Transport{
		TLSClientConfig: tlsCfg,
		DialContext: func(dctx context.Context, _, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			c, err := d.DialContext(dctx, network, address)
			if err == nil {
				connMu.Lock()
				remoteAddr = c.RemoteAddr().String()
				if tc, ok := c.(*net.TCPConn); ok {
					lastTCPConn = tc
				}
				connMu.Unlock()
			}
			return c, err
		},
		MaxIdleConns:       4,
		IdleConnTimeout:    15 * time.Second,
		DisableCompression: true,
	}
	if rep.Protocol == ProtocolH1 {
		tlsCfg.NextProtos = []string{"http/1.1"}
		tr.ForceAttemptHTTP2 = false
		tr.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	} else {
		tlsCfg.NextProtos = []string{"h2"}
		tr.ForceAttemptHTTP2 = true
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr, Timeout: t.Duration + 10*time.Second}
	baseURL := "https://" + addr

	// 1. Cold handshake + first ping via httptrace.
	var connStart, tlsStart, reqWritten time.Time
	var connDur, tlsDur, ttfbDur time.Duration
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) { connStart = time.Now() },
		ConnectDone: func(_, _ string, err error) {
			if err == nil && !connStart.IsZero() {
				connDur = time.Since(connStart)
			}
		},
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil && !tlsStart.IsZero() {
				tlsDur = time.Since(tlsStart)
			}
		},
		WroteRequest: func(_ httptrace.WroteRequestInfo) { reqWritten = time.Now() },
		GotFirstResponseByte: func() {
			if !reqWritten.IsZero() {
				ttfbDur = time.Since(reqWritten)
			}
		},
	}

	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, baseURL+"/_probe/ping", nil)
	if err != nil {
		rep.ErrorKind = "other"
		rep.Error = err.Error()
		return rep
	}
	req.Header.Set(tokenHeader, t.TaskToken)
	resp, err := client.Do(req)
	if err != nil {
		rep.ErrorKind = classifyError(err)
		rep.Error = err.Error()
		rep.TotalMS = ms(time.Since(totalStart))
		return rep
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	rep.HTTPStatus = resp.StatusCode
	rep.ALPN = resp.Proto
	rep.ConnectMS = ms(connDur)
	rep.TLSMS = ms(tlsDur)
	rep.TTFBMS = ms(ttfbDur)
	connMu.Lock()
	if remoteAddr != "" {
		rep.IPFamily, rep.RemoteIP = ipFamilyOf(remoteAddr)
	}
	connMu.Unlock()

	if resp.StatusCode != http.StatusOK {
		rep.ErrorKind = "http_error"
		rep.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		rep.TotalMS = ms(time.Since(totalStart))
		return rep
	}

	// 2. Multi-sample RTT sweep for tail-latency modeling (P50/P95/P99/Max/Jitter).
	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/2, 5*time.Second))
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
		sReq.Header.Set(tokenHeader, t.TaskToken)
		sStart := time.Now()
		sResp, sErr := client.Do(sReq)
		if sErr != nil {
			break
		}
		_, _ = io.Copy(io.Discard, sResp.Body)
		sResp.Body.Close()
		if sResp.StatusCode == http.StatusOK {
			samples = append(samples, ms(time.Since(sStart)))
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)

	// 3. Bounded throughput transfer.
	streamBytes := minInt64(t.MaxBytes, 8*1024*1024)
	streamCtx, cancelStream := context.WithTimeout(ctx, maxDur(t.Duration/2, 3*time.Second))
	defer cancelStream()
	stReq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, fmt.Sprintf("%s/_probe/stream?bytes=%d", baseURL, streamBytes), nil)
	stReq.Header.Set(tokenHeader, t.TaskToken)
	stStart := time.Now()
	stResp, stErr := client.Do(stReq)
	if stErr == nil {
		n, _ := io.Copy(io.Discard, stResp.Body)
		stResp.Body.Close()
		elapsed := time.Since(stStart)
		rep.BytesReceived = n
		if elapsed > 0 && n > 0 {
			rep.ThroughputMbps = round2(float64(n*8) / elapsed.Seconds() / 1_000_000)
		}
	}

	// 4. Read kernel TCP_INFO stats when running on Linux/WSL.
	connMu.Lock()
	tc := lastTCPConn
	connMu.Unlock()
	if tc != nil {
		if ti, ok := readTCPInfo(tc); ok {
			rep.CwndBytes = ti.CwndBytes
			rep.Retransmits = ti.Retransmits
			rep.TransportMeta["tcp_info"] = ti.Meta
			if ti.RTTMS > 0 && rep.RTTMS == 0 {
				rep.RTTMS = ti.RTTMS
			}
		}
	}

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func runH3(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	udpNet := udpNetworkForFamily(t.IPFamily)

	var connMu sync.Mutex
	var lastQConn *quic.Conn
	var handshakeDur time.Duration
	var remoteAddr string

	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			NextProtos:         []string{http3.NextProtoH3},
			MinVersion:         tls.VersionTLS13,
		},
		QUICConfig: &quic.Config{
			HandshakeIdleTimeout: 5 * time.Second,
			MaxIdleTimeout:       15 * time.Second,
		},
		DisableCompression: true,
		Dial: func(dctx context.Context, targetAddr string, tlsCfg *tls.Config, qCfg *quic.Config) (*quic.Conn, error) {
			udpAddr, err := net.ResolveUDPAddr(udpNet, targetAddr)
			if err != nil {
				return nil, err
			}
			pc, err := net.ListenUDP(udpNet, nil)
			if err != nil {
				return nil, err
			}
			dStart := time.Now()
			qc, err := quic.Dial(dctx, pc, udpAddr, tlsCfg, qCfg)
			if err != nil {
				_ = pc.Close()
				return nil, err
			}
			connMu.Lock()
			handshakeDur = time.Since(dStart)
			lastQConn = qc
			remoteAddr = qc.RemoteAddr().String()
			connMu.Unlock()
			return qc, nil
		},
	}
	defer tr.Close()

	client := &http.Client{Transport: tr, Timeout: t.Duration + 10*time.Second}
	baseURL := "https://" + addr

	// 1. Cold QUIC handshake + first H3 ping.
	reqStart := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
	if err != nil {
		rep.ErrorKind = "other"
		rep.Error = err.Error()
		return rep
	}
	req.Header.Set(tokenHeader, t.TaskToken)
	resp, err := client.Do(req)
	if err != nil {
		rep.ErrorKind = classifyError(err)
		rep.Error = err.Error()
		rep.TotalMS = ms(time.Since(totalStart))
		return rep
	}
	ttfbDur := time.Since(reqStart)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	connMu.Lock()
	rep.ConnectMS = ms(handshakeDur)
	rep.TLSMS = ms(handshakeDur)
	if remoteAddr != "" {
		rep.IPFamily, rep.RemoteIP = ipFamilyOf(remoteAddr)
	}
	connMu.Unlock()

	rep.HTTPStatus = resp.StatusCode
	rep.ALPN = resp.Proto
	if rep.ALPN == "" {
		rep.ALPN = "HTTP/3.0"
	}
	rep.TTFBMS = ms(ttfbDur)
	if resp.StatusCode != http.StatusOK {
		rep.ErrorKind = "http_error"
		rep.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		rep.TotalMS = ms(time.Since(totalStart))
		return rep
	}

	// 2. Multi-sample H3 RTT sweep.
	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/2, 5*time.Second))
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
		sReq.Header.Set(tokenHeader, t.TaskToken)
		sStart := time.Now()
		sResp, sErr := client.Do(sReq)
		if sErr != nil {
			break
		}
		_, _ = io.Copy(io.Discard, sResp.Body)
		sResp.Body.Close()
		if sResp.StatusCode == http.StatusOK {
			samples = append(samples, ms(time.Since(sStart)))
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)

	// 3. Bounded H3 throughput transfer.
	streamBytes := minInt64(t.MaxBytes, 8*1024*1024)
	streamCtx, cancelStream := context.WithTimeout(ctx, maxDur(t.Duration/2, 3*time.Second))
	defer cancelStream()
	stReq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, fmt.Sprintf("%s/_probe/stream?bytes=%d", baseURL, streamBytes), nil)
	stReq.Header.Set(tokenHeader, t.TaskToken)
	stStart := time.Now()
	stResp, stErr := client.Do(stReq)
	if stErr == nil {
		n, _ := io.Copy(io.Discard, stResp.Body)
		stResp.Body.Close()
		elapsed := time.Since(stStart)
		rep.BytesReceived = n
		if elapsed > 0 && n > 0 {
			rep.ThroughputMbps = round2(float64(n*8) / elapsed.Seconds() / 1_000_000)
		}
	}

	// 4. Extract real QUIC ConnectionStats from quic-go.
	connMu.Lock()
	qc := lastQConn
	connMu.Unlock()
	if qc != nil {
		st := qc.ConnectionStats()
		rep.CwndBytes = int64(st.CongestionWindow)
		rep.MaxCwndBytes = int64(st.CongestionWindow)
		rep.BytesSent = int64(st.BytesSent)
		if rep.BytesReceived == 0 {
			rep.BytesReceived = int64(st.BytesReceived)
		}
		rep.Retransmits = int64(st.PacketsLost)
		if st.PacketsSent > 0 {
			rep.LossRate = round4(float64(st.PacketsLost) / float64(st.PacketsSent))
		}
		rep.TransportMeta["quic_stats"] = map[string]any{
			"min_rtt_ms":       ms(st.MinRTT),
			"latest_rtt_ms":    ms(st.LatestRTT),
			"smoothed_rtt_ms":  ms(st.SmoothedRTT),
			"rtt_var_ms":       ms(st.MeanDeviation),
			"cwnd_bytes":       st.CongestionWindow,
			"packets_sent":     st.PacketsSent,
			"packets_received": st.PacketsReceived,
			"packets_lost":     st.PacketsLost,
			"bytes_sent":       st.BytesSent,
			"bytes_received":   st.BytesReceived,
			"bytes_lost":       st.BytesLost,
		}
	}

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxDur(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
