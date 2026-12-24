package probe

import (
	"bufio"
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

// Run executes a single protocol probe (h1, h2, h3, tcp, or quic) against Target,
// collecting handshake timings, multi-sample RTT percentiles/tail latency,
// bounded bidirectional throughput, and underlying TCP_INFO or QUIC ConnectionStats.
func Run(ctx context.Context, t Target) Report {
	proto := strings.ToLower(strings.TrimSpace(t.Protocol))
	switch proto {
	case ProtocolH1, ProtocolH2, ProtocolH3, ProtocolTCP, ProtocolQUIC:
	default:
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

	switch proto {
	case ProtocolTCP:
		return runRawTCP(ctx, t, rep)
	case ProtocolQUIC:
		return runRawQUIC(ctx, t, rep)
	case ProtocolH3:
		return runH3(ctx, t, rep)
	default:
		return runTCPHTTP(ctx, t, rep)
	}
}

// ResolveFamilies returns concrete IP families to probe given a configured ipFamily
// ("auto", "ipv4", "ipv6", or "dual"). When "dual", it resolves the host and returns
// whichever of ["ipv4", "ipv6"] exist (always at least one).
func ResolveFamilies(ctx context.Context, host, ipFamily string) []string {
	f := strings.ToLower(strings.TrimSpace(ipFamily))
	switch f {
	case "ipv4", "ipv6":
		return []string{f}
	case "dual":
		if ip := net.ParseIP(host); ip != nil {
			if ip.To4() != nil {
				return []string{"ipv4"}
			}
			return []string{"ipv6"}
		}
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupIPAddr(rctx, host)
		if err != nil || len(ips) == 0 {
			return []string{"auto"}
		}
		var hasV4, hasV6 bool
		for _, ip := range ips {
			if ip.IP.To4() != nil {
				hasV4 = true
			} else if ip.IP.To16() != nil {
				hasV6 = true
			}
		}
		var out []string
		if hasV4 {
			out = append(out, "ipv4")
		}
		if hasV6 {
			out = append(out, "ipv6")
		}
		if len(out) == 0 {
			return []string{"auto"}
		}
		return out
	default:
		return []string{"auto"}
	}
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

func applyTCPInfo(rep *Report, ti tcpInfoResult) {
	if ti.TCPState != "" {
		rep.TCPState = ti.TCPState
	}
	if ti.CAState != "" {
		rep.CAState = ti.CAState
	}
	rep.CwndBytes = ti.CwndBytes
	if ti.CwndBytes > rep.MaxCwndBytes {
		rep.MaxCwndBytes = ti.CwndBytes
	}
	rep.InFlightBytes = ti.InFlightBytes
	rep.PMTUBytes = ti.PMTUBytes
	rep.CongestionAlgo = ti.CongestionAlgo
	rep.DeliveryRateMbps = ti.DeliveryRateMbps
	rep.PacingRateMbps = ti.PacingRateMbps
	rep.LossRate = ti.LossRate
	rep.Retransmits = ti.Retransmits
	rep.TransportMeta["tcp_info"] = ti.Meta
	if ti.RTTMS > 0 && rep.RTTMS == 0 {
		rep.RTTMS = ti.RTTMS
	}
	if ti.MinRTTMS > 0 && (rep.MinRTTMS == 0 || ti.MinRTTMS < rep.MinRTTMS) {
		rep.MinRTTMS = ti.MinRTTMS
	}
}

func applyQUICStats(rep *Report, qc *quic.Conn, peakCwnd int64) {
	st := qc.ConnectionStats()
	cs := qc.ConnectionState()
	rep.CwndBytes = int64(st.CongestionWindow)
	if int64(st.CongestionWindow) > peakCwnd {
		peakCwnd = int64(st.CongestionWindow)
	}
	rep.MaxCwndBytes = peakCwnd
	if rep.BytesSent == 0 {
		rep.BytesSent = int64(st.BytesSent)
	}
	if rep.BytesReceived == 0 {
		rep.BytesReceived = int64(st.BytesReceived)
	}
	rep.Retransmits = int64(st.PacketsLost)
	if st.PacketsSent > 0 {
		rep.LossRate = round4(float64(st.PacketsLost) / float64(st.PacketsSent))
	}
	rep.TLSVersion = tlsVersionName(cs.TLS.Version)
	if cs.TLS.CipherSuite != 0 {
		rep.TLSCipher = tls.CipherSuiteName(cs.TLS.CipherSuite)
	}
	if rep.ALPN == "" && cs.TLS.NegotiatedProtocol != "" {
		rep.ALPN = cs.TLS.NegotiatedProtocol
	}
	rep.TransportMeta["quic_stats"] = map[string]any{
		"quic_version":       cs.Version.String(),
		"used_0rtt":          cs.Used0RTT,
		"supports_datagrams": cs.SupportsDatagrams.Remote && cs.SupportsDatagrams.Local,
		"min_rtt_ms":         ms(st.MinRTT),
		"latest_rtt_ms":      ms(st.LatestRTT),
		"smoothed_rtt_ms":    ms(st.SmoothedRTT),
		"rtt_var_ms":         ms(st.MeanDeviation),
		"cwnd_bytes":         st.CongestionWindow,
		"max_cwnd_bytes":     peakCwnd,
		"packets_sent":       st.PacketsSent,
		"packets_received":   st.PacketsReceived,
		"packets_lost":       st.PacketsLost,
		"bytes_sent":         st.BytesSent,
		"bytes_received":     st.BytesReceived,
		"bytes_lost":         st.BytesLost,
	}
}

func runRawTCP(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	rep.transition(totalStart, "init")
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	network := tcpNetworkForFamily(t.IPFamily)

	rep.transition(totalStart, "syn_connecting")
	dialer := net.Dialer{Timeout: 5 * time.Second}
	connStart := time.Now()
	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		rep.fail(totalStart, "connect", err)
		return rep
	}
	stopWatch := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer func() {
		stopWatch()
		_ = conn.Close()
	}()
	rep.ConnectMS = ms(time.Since(connStart))
	rep.IPFamily, rep.RemoteIP = ipFamilyOf(conn.RemoteAddr().String())
	rep.ALPN = "raw-tcp"
	rep.transition(totalStart, "established")

	tc, _ := conn.(*net.TCPConn)
	if tc != nil {
		_ = tc.SetNoDelay(true)
	}

	_ = conn.SetDeadline(time.Now().Add(t.Duration + 10*time.Second))
	br := bufio.NewReaderSize(conn, 32*1024)

	// Send magic + AUTH token.
	authStart := time.Now()
	if _, err := fmt.Fprintf(conn, "%sAUTH %s\n", RawTCPMagic, t.TaskToken); err != nil {
		rep.fail(totalStart, "auth", err)
		return rep
	}
	authResp, err := br.ReadString('\n')
	if err != nil {
		rep.fail(totalStart, "auth", err)
		return rep
	}
	rep.TTFBMS = ms(time.Since(authStart))
	if strings.TrimSpace(authResp) != "OK" {
		rep.ErrorKind = "auth_error"
		rep.Error = "raw tcp auth failed"
		rep.fail(totalStart, "auth", nil)
		return rep
	}
	rep.transition(totalStart, "rtt_probing")

	// Multi-sample RTT sweep with peak-hour fail-fast convergence.
	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/3, 4*time.Second))
	consecFail := 0
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sStart := time.Now()
		if _, err := io.WriteString(conn, "PING\n"); err != nil {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		line, err := br.ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "PONG" {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		consecFail = 0
		samples = append(samples, ms(time.Since(sStart)))
		if len(samples) >= 4 && averageFloat(samples) > 1200 {
			rep.TransportMeta["rtt_early_stop"] = "high_latency"
			break
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)

	// Adaptive bounded download transfer (converges early when stable; fails fast during peak congestion).
	rep.transition(totalStart, "downloading")
	downBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
	if downBytes < 256*1024 {
		downBytes = 256 * 1024
	}
	downBudget := maxDur(t.Duration/3, 3*time.Second)
	downOut := adaptiveRawDown(ctx, conn, br, downBytes, downBudget, t.MaxBandwidthMB)
	rep.BytesReceived = downOut.Bytes
	rep.ThroughputMbps = downOut.Mbps
	rep.TransportMeta["adaptive_down"] = downOut

	// Sample peak cwnd after download.
	if tc != nil {
		if ti, ok := readTCPInfo(tc); ok && ti.CwndBytes > rep.MaxCwndBytes {
			rep.MaxCwndBytes = ti.CwndBytes
		}
	}

	// Skip upload if download completely stalled on a broken/congested peak path.
	if downOut.EarlyStopReason != "stalled" {
		rep.transition(totalStart, "uploading")
		upBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
		if upBytes < 256*1024 {
			upBytes = 256 * 1024
		}
		upOut := adaptiveRawUp(ctx, conn, br, upBytes, downBudget, t.MaxBandwidthMB)
		rep.BytesSent = upOut.Bytes
		rep.UploadMbps = upOut.Mbps
		rep.TransportMeta["adaptive_up"] = upOut
	}

	if tc != nil {
		if ti, ok := readTCPInfo(tc); ok {
			applyTCPInfo(&rep, ti)
		}
	}

	// Graceful TCP half-close (FIN) before full teardown.
	rep.transition(totalStart, "closing")
	_, _ = io.WriteString(conn, "QUIT\n")
	if tc != nil {
		_ = tc.CloseWrite()
		_ = tc.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, _ = io.Copy(io.Discard, br)
	}
	rep.transition(totalStart, "closed")

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func runRawQUIC(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	rep.transition(totalStart, "init")
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	udpNet := udpNetworkForFamily(t.IPFamily)

	rep.transition(totalStart, "dns_resolving")
	udpAddr, err := net.ResolveUDPAddr(udpNet, addr)
	if err != nil {
		rep.fail(totalStart, "dns", err)
		return rep
	}
	pc, err := net.ListenUDP(udpNet, nil)
	if err != nil {
		rep.fail(totalStart, "socket", err)
		return rep
	}
	defer pc.Close()

	tlsCfg := &tls.Config{
		ServerName:         RawQUICSNI,
		InsecureSkipVerify: true,
		NextProtos:         []string{RawQUICALPN},
		MinVersion:         tls.VersionTLS13,
	}
	qCfg := &quic.Config{
		HandshakeIdleTimeout: 5 * time.Second,
		MaxIdleTimeout:       15 * time.Second,
		EnableDatagrams:      true,
	}

	rep.transition(totalStart, "initial_handshake")
	dStart := time.Now()
	qc, err := quic.Dial(ctx, pc, udpAddr, tlsCfg, qCfg)
	if err != nil {
		rep.fail(totalStart, "handshake", err)
		return rep
	}
	defer qc.CloseWithError(0, "done")
	hsDur := time.Since(dStart)
	rep.ConnectMS = ms(hsDur)
	rep.TLSMS = ms(hsDur)
	rep.IPFamily, rep.RemoteIP = ipFamilyOf(qc.RemoteAddr().String())
	rep.ALPN = RawQUICALPN
	rep.transition(totalStart, "established")

	stream, err := qc.OpenStreamSync(ctx)
	if err != nil {
		rep.fail(totalStart, "stream_open", err)
		return rep
	}
	stopWatch := context.AfterFunc(ctx, func() {
		_ = stream.SetDeadline(time.Now())
		_ = qc.CloseWithError(0x100, "cancelled")
	})
	defer func() {
		stopWatch()
		_ = stream.Close()
	}()
	_ = stream.SetDeadline(time.Now().Add(t.Duration + 10*time.Second))
	br := bufio.NewReaderSize(stream, 32*1024)

	authStart := time.Now()
	if _, err := fmt.Fprintf(stream, "AUTH %s\n", t.TaskToken); err != nil {
		rep.fail(totalStart, "auth", err)
		return rep
	}
	authResp, err := br.ReadString('\n')
	if err != nil {
		rep.fail(totalStart, "auth", err)
		return rep
	}
	rep.TTFBMS = ms(time.Since(authStart))
	if strings.TrimSpace(authResp) != "OK" {
		rep.ErrorKind = "auth_error"
		rep.Error = "raw quic auth failed"
		rep.fail(totalStart, "auth", nil)
		return rep
	}
	rep.transition(totalStart, "rtt_probing")

	var peakCwnd int64
	samplePeak := func() {
		if cw := int64(qc.ConnectionStats().CongestionWindow); cw > peakCwnd {
			peakCwnd = cw
		}
	}

	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/3, 4*time.Second))
	consecFail := 0
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sStart := time.Now()
		if _, err := io.WriteString(stream, "PING\n"); err != nil {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		line, err := br.ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "PONG" {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		consecFail = 0
		samples = append(samples, ms(time.Since(sStart)))
		if len(samples) >= 4 && averageFloat(samples) > 1200 {
			rep.TransportMeta["rtt_early_stop"] = "high_latency"
			break
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)
	samplePeak()

	// Adaptive bounded download transfer.
	rep.transition(totalStart, "downloading")
	downBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
	if downBytes < 256*1024 {
		downBytes = 256 * 1024
	}
	downBudget := maxDur(t.Duration/3, 3*time.Second)
	downOut := adaptiveRawDown(ctx, stream, br, downBytes, downBudget, t.MaxBandwidthMB)
	rep.BytesReceived = downOut.Bytes
	rep.ThroughputMbps = downOut.Mbps
	rep.TransportMeta["adaptive_down"] = downOut
	samplePeak()

	// Adaptive bounded upload transfer (skipped when download completely stalled).
	if downOut.EarlyStopReason != "stalled" {
		rep.transition(totalStart, "uploading")
		upBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
		if upBytes < 256*1024 {
			upBytes = 256 * 1024
		}
		upOut := adaptiveRawUp(ctx, stream, br, upBytes, downBudget, t.MaxBandwidthMB)
		rep.BytesSent = upOut.Bytes
		rep.UploadMbps = upOut.Mbps
		rep.TransportMeta["adaptive_up"] = upOut
		samplePeak()
	}

	// Capture QUIC connection stats before sending explicit CONNECTION_CLOSE (draining).
	applyQUICStats(&rep, qc, peakCwnd)
	rep.transition(totalStart, "draining")
	_, _ = io.WriteString(stream, "QUIT\n")
	_ = stream.Close()
	_ = qc.CloseWithError(0, "done")
	rep.transition(totalStart, "closed")

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func runTCPHTTP(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	rep.transition(totalStart, "init")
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
	var tlsState tls.ConnectionState
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) { connStart = time.Now() },
		ConnectDone: func(_, _ string, err error) {
			if err == nil && !connStart.IsZero() {
				connDur = time.Since(connStart)
			}
		},
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(st tls.ConnectionState, err error) {
			if err == nil && !tlsStart.IsZero() {
				tlsDur = time.Since(tlsStart)
				tlsState = st
			}
		},
		WroteRequest: func(_ httptrace.WroteRequestInfo) { reqWritten = time.Now() },
		GotFirstResponseByte: func() {
			if !reqWritten.IsZero() {
				ttfbDur = time.Since(reqWritten)
			}
		},
	}

	rep.transition(totalStart, "syn_connecting")
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, baseURL+"/_probe/ping", nil)
	if err != nil {
		rep.fail(totalStart, "request", err)
		return rep
	}
	req.Header.Set(tokenHeader, t.TaskToken)
	resp, err := client.Do(req)
	if err != nil {
		stage := "connect"
		if connDur > 0 && tlsDur == 0 {
			stage = "tls_handshake"
		} else if tlsDur > 0 {
			stage = "ttfb"
		}
		rep.fail(totalStart, stage, err)
		return rep
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	rep.HTTPStatus = resp.StatusCode
	rep.ALPN = resp.Proto
	if tlsState.Version != 0 {
		rep.TLSVersion = tlsVersionName(tlsState.Version)
		rep.TLSCipher = tls.CipherSuiteName(tlsState.CipherSuite)
	}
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
		rep.fail(totalStart, "http_status", nil)
		return rep
	}
	rep.transition(totalStart, "established")
	rep.transition(totalStart, "rtt_probing")

	// 2. Multi-sample RTT sweep for tail-latency modeling (with peak-hour fail-fast).
	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/3, 4*time.Second))
	consecFail := 0
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
		sReq.Header.Set(tokenHeader, t.TaskToken)
		sStart := time.Now()
		sResp, sErr := client.Do(sReq)
		if sErr != nil {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		_, _ = io.Copy(io.Discard, sResp.Body)
		sResp.Body.Close()
		if sResp.StatusCode == http.StatusOK {
			consecFail = 0
			samples = append(samples, ms(time.Since(sStart)))
			if len(samples) >= 4 && averageFloat(samples) > 1200 {
				rep.TransportMeta["rtt_early_stop"] = "high_latency"
				break
			}
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)

	// 3. Adaptive download throughput transfer.
	streamBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
	if streamBytes < 256*1024 {
		streamBytes = 256 * 1024
	}
	budget := maxDur(t.Duration/3, 3*time.Second)
	streamCtx, cancelStream := context.WithTimeout(ctx, budget+time.Second)
	defer cancelStream()
	stReq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, fmt.Sprintf("%s/_probe/stream?bytes=%d", baseURL, streamBytes), nil)
	stReq.Header.Set(tokenHeader, t.TaskToken)
	var downOut AdaptiveOutcome
	stResp, stErr := client.Do(stReq)
	if stErr == nil {
		downOut = adaptiveConsume(streamCtx, stResp.Body, streamBytes, budget, t.MaxBandwidthMB)
		cancelStream()
		stResp.Body.Close()
		rep.BytesReceived = downOut.Bytes
		rep.ThroughputMbps = downOut.Mbps
		rep.TransportMeta["adaptive_down"] = downOut
	}

	// 4. Adaptive upload throughput transfer (skipped when download completely stalled).
	if stErr == nil && downOut.EarlyStopReason != "stalled" {
		upCtx, cancelUp := context.WithTimeout(ctx, budget+time.Second)
		defer cancelUp()
		upReader := newAdaptivePayloadReader(upCtx, streamBytes, budget, t.MaxBandwidthMB)
		upReq, _ := http.NewRequestWithContext(upCtx, http.MethodPost, baseURL+"/_probe/upload", upReader)
		upReq.Header.Set(tokenHeader, t.TaskToken)
		upResp, upErr := client.Do(upReq)
		if upErr == nil {
			_, _ = io.Copy(io.Discard, upResp.Body)
			upResp.Body.Close()
			if upResp.StatusCode == http.StatusOK {
				upOut := upReader.Outcome()
				rep.BytesSent = upOut.Bytes
				rep.UploadMbps = upOut.Mbps
				rep.TransportMeta["adaptive_up"] = upOut
			}
		}
	}

	// 5. Read kernel TCP_INFO stats when running on Linux/WSL.
	connMu.Lock()
	tc := lastTCPConn
	connMu.Unlock()
	if tc != nil {
		if ti, ok := readTCPInfo(tc); ok {
			applyTCPInfo(&rep, ti)
		}
	}
	rep.transition(totalStart, "closing")
	tr.CloseIdleConnections()
	rep.transition(totalStart, "closed")

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func runH3(ctx context.Context, t Target, rep Report) Report {
	totalStart := time.Now()
	rep.transition(totalStart, "init")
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
			EnableDatagrams:      true,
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
	rep.transition(totalStart, "initial_handshake")
	reqStart := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
	if err != nil {
		rep.fail(totalStart, "request", err)
		return rep
	}
	req.Header.Set(tokenHeader, t.TaskToken)
	resp, err := client.Do(req)
	if err != nil {
		stage := "handshake"
		if handshakeDur > 0 {
			stage = "ttfb"
		}
		rep.fail(totalStart, stage, err)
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
		rep.fail(totalStart, "http_status", nil)
		return rep
	}
	rep.transition(totalStart, "established")
	rep.transition(totalStart, "rtt_probing")

	var peakCwnd int64
	samplePeak := func() {
		connMu.Lock()
		qc := lastQConn
		connMu.Unlock()
		if qc != nil {
			if cw := int64(qc.ConnectionStats().CongestionWindow); cw > peakCwnd {
				peakCwnd = cw
			}
		}
	}

	// 2. Multi-sample H3 RTT sweep with peak-hour fail-fast.
	samples := make([]float64, 0, t.RTTSamples)
	rttDeadline := time.Now().Add(minDur(t.Duration/3, 4*time.Second))
	consecFail := 0
	for i := 0; i < t.RTTSamples && time.Now().Before(rttDeadline) && ctx.Err() == nil; i++ {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_probe/ping", nil)
		sReq.Header.Set(tokenHeader, t.TaskToken)
		sStart := time.Now()
		sResp, sErr := client.Do(sReq)
		if sErr != nil {
			consecFail++
			if consecFail >= 3 {
				rep.TransportMeta["rtt_early_stop"] = "consecutive_errors"
				break
			}
			continue
		}
		_, _ = io.Copy(io.Discard, sResp.Body)
		sResp.Body.Close()
		if sResp.StatusCode == http.StatusOK {
			consecFail = 0
			samples = append(samples, ms(time.Since(sStart)))
			if len(samples) >= 4 && averageFloat(samples) > 1200 {
				rep.TransportMeta["rtt_early_stop"] = "high_latency"
				break
			}
		}
	}
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)
	samplePeak()

	// 3. Adaptive H3 download transfer.
	streamBytes := minInt64(t.MaxBytes/2, 4*1024*1024)
	if streamBytes < 256*1024 {
		streamBytes = 256 * 1024
	}
	budget := maxDur(t.Duration/3, 3*time.Second)
	streamCtx, cancelStream := context.WithTimeout(ctx, budget+time.Second)
	defer cancelStream()
	stReq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, fmt.Sprintf("%s/_probe/stream?bytes=%d", baseURL, streamBytes), nil)
	stReq.Header.Set(tokenHeader, t.TaskToken)
	var downOut AdaptiveOutcome
	stResp, stErr := client.Do(stReq)
	if stErr == nil {
		downOut = adaptiveConsume(streamCtx, stResp.Body, streamBytes, budget, t.MaxBandwidthMB)
		cancelStream()
		stResp.Body.Close()
		rep.BytesReceived = downOut.Bytes
		rep.ThroughputMbps = downOut.Mbps
		rep.TransportMeta["adaptive_down"] = downOut
	}
	samplePeak()

	// 4. Adaptive H3 upload transfer (skipped when download completely stalled).
	if stErr == nil && downOut.EarlyStopReason != "stalled" {
		upCtx, cancelUp := context.WithTimeout(ctx, budget+time.Second)
		defer cancelUp()
		upReader := newAdaptivePayloadReader(upCtx, streamBytes, budget, t.MaxBandwidthMB)
		upReq, _ := http.NewRequestWithContext(upCtx, http.MethodPost, baseURL+"/_probe/upload", upReader)
		upReq.Header.Set(tokenHeader, t.TaskToken)
		upResp, upErr := client.Do(upReq)
		if upErr == nil {
			_, _ = io.Copy(io.Discard, upResp.Body)
			upResp.Body.Close()
			if upResp.StatusCode == http.StatusOK {
				upOut := upReader.Outcome()
				rep.BytesSent = upOut.Bytes
				rep.UploadMbps = upOut.Mbps
				rep.TransportMeta["adaptive_up"] = upOut
			}
		}
		samplePeak()
	}

	// 5. Extract real QUIC ConnectionStats & ConnectionState from quic-go.
	connMu.Lock()
	qc := lastQConn
	connMu.Unlock()
	if qc != nil {
		applyQUICStats(&rep, qc, peakCwnd)
	}
	rep.transition(totalStart, "draining")
	_ = tr.Close()
	rep.transition(totalStart, "closed")

	rep.Success = true
	rep.ErrorKind = "ok"
	rep.TotalMS = ms(time.Since(totalStart))
	return rep
}

func calcMbps(bytes int64, elapsed time.Duration) float64 {
	if bytes <= 0 {
		return 0
	}
	if elapsed < time.Microsecond {
		elapsed = time.Microsecond
	}
	return round2(float64(bytes*8) / elapsed.Seconds() / 1_000_000)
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

func averageFloat(vs []float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vs {
		sum += v
	}
	return sum / float64(len(vs))
}
