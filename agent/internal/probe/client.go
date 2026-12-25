package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
)

// Run executes a single bulk transport probe (tcp, tls, or quic) against Target,
// collecting handshake timings, RTT samples, bounded bidirectional throughput,
// and underlying TCP_INFO or QUIC ConnectionStats.
func Run(ctx context.Context, t Target) Report {
	proto := strings.ToLower(strings.TrimSpace(t.Protocol))
	switch proto {
	case ProtocolTCP, ProtocolTLS, ProtocolQUIC:
	default:
		proto = ProtocolTCP
	}
	if t.Duration <= 0 {
		t.Duration = 8 * time.Second
	}
	if t.MaxBytes <= 0 {
		t.MaxBytes = 4 * 1024 * 1024
	}
	if t.RTTSamples <= 0 {
		t.RTTSamples = 10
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
	case ProtocolQUIC:
		return runBulkQUIC(ctx, t, rep)
	case ProtocolTLS:
		return runBulkTCPOrTLS(ctx, t, rep, true)
	default:
		return runBulkTCPOrTLS(ctx, t, rep, false)
	}
}

// ResolveFamilies returns concrete IP families to probe given a configured ipFamily
// ("auto", "ipv4", "ipv6", or "dual").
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

func runBulkTCPOrTLS(ctx context.Context, t Target, rep Report, useTLS bool) Report {
	totalStart := time.Now()
	rep.transition(totalStart, "init")
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	network := tcpNetworkForFamily(t.IPFamily)

	rep.transition(totalStart, "syn_connecting")
	dialer := net.Dialer{Timeout: 5 * time.Second}
	connStart := time.Now()
	rawConn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		rep.fail(totalStart, "connect", err)
		return rep
	}
	rep.ConnectMS = ms(time.Since(connStart))
	rep.IPFamily, rep.RemoteIP = ipFamilyOf(rawConn.RemoteAddr().String())

	tc, _ := rawConn.(*net.TCPConn)
	if tc != nil {
		_ = tc.SetNoDelay(true)
	}

	var conn net.Conn = rawConn
	if useTLS {
		rep.transition(totalStart, "tls_handshake")
		tlsStart := time.Now()
		tlsConn := tls.Client(rawConn, &tls.Config{
			ServerName:         TLSSNI,
			InsecureSkipVerify: true,
			NextProtos:         []string{"moshiro-tls"},
			MinVersion:         tls.VersionTLS13,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			rep.fail(totalStart, "tls_handshake", err)
			return rep
		}
		rep.TLSMS = ms(time.Since(tlsStart))
		st := tlsConn.ConnectionState()
		rep.TLSVersion = tlsVersionName(st.Version)
		if st.CipherSuite != 0 {
			rep.TLSCipher = tls.CipherSuiteName(st.CipherSuite)
		}
		rep.ALPN = "tls"
		conn = tlsConn
	} else {
		rep.ALPN = "tcp"
	}

	stopWatch := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer func() {
		stopWatch()
		_ = conn.Close()
	}()
	rep.transition(totalStart, "established")
	_ = conn.SetDeadline(time.Now().Add(t.Duration + 10*time.Second))
	br := bufio.NewReaderSize(conn, 32*1024)

	authStart := time.Now()
	if useTLS {
		_, err = fmt.Fprintf(conn, "AUTH %s\n", t.TaskToken)
	} else {
		_, err = fmt.Fprintf(conn, "%sAUTH %s\n", RawTCPMagic, t.TaskToken)
	}
	if err != nil {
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
		rep.Error = "probe auth failed"
		rep.fail(totalStart, "auth", nil)
		return rep
	}
	rep.transition(totalStart, "rtt_probing")

	samples := sweepStreamRTT(ctx, conn, br, t.RTTSamples, minDur(t.Duration/3, 3*time.Second), &rep)
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)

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

	if tc != nil {
		if ti, ok := readTCPInfo(tc); ok && ti.CwndBytes > rep.MaxCwndBytes {
			rep.MaxCwndBytes = ti.CwndBytes
		}
	}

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

	rep.transition(totalStart, "closing")
	_, _ = io.WriteString(conn, "QUIT\n")
	if !useTLS && tc != nil {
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

func runBulkQUIC(ctx context.Context, t Target, rep Report) Report {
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
		ServerName:         QUICSNI,
		InsecureSkipVerify: true,
		NextProtos:         []string{QUICALPN},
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
	rep.ALPN = QUICALPN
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
		rep.Error = "quic auth failed"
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

	samples := sweepStreamRTT(ctx, stream, br, t.RTTSamples, minDur(t.Duration/3, 3*time.Second), &rep)
	rep.RTTSamplesMS = samples
	rep.MinRTTMS, rep.RTTMS, rep.RTTP50MS, rep.RTTP95MS, rep.RTTP99MS, rep.RTTMaxMS, rep.RTTVarMS, rep.RTTJitterMS, rep.TailRatio = computeRTTStats(samples)
	samplePeak()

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

func sweepStreamRTT(ctx context.Context, rw io.Writer, br *bufio.Reader, count int, budget time.Duration, rep *Report) []float64 {
	samples := make([]float64, 0, count)
	deadline := time.Now().Add(budget)
	consecFail := 0
	for i := 0; i < count && time.Now().Before(deadline) && ctx.Err() == nil; i++ {
		sStart := time.Now()
		if _, err := io.WriteString(rw, "PING\n"); err != nil {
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
	return samples
}

func calcMbps(bytes int64, elapsed time.Duration) float64 {
	if bytes <= 0 {
		return 0
	}
	if elapsed < time.Microsecond {
		elapsed = time.Microsecond
	}
	return math.Round(float64(bytes*8)/elapsed.Seconds()/1_000_000*100) / 100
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
