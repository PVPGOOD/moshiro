package diag

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

func runHTTP(ctx context.Context, req Request, res Result) Result {
	rawURL := strings.TrimSpace(req.Target)
	if rawURL == "" {
		res.ErrorKind = "invalid_request"
		res.Error = "target URL is required"
		return res
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		res.ErrorKind = "invalid_request"
		res.Error = "invalid target URL"
		return res
	}

	proto := strings.ToLower(strings.TrimSpace(req.Protocol))
	if proto == "" {
		proto = "auto"
	}

	totalStart := time.Now()
	dnsStart := time.Now()
	ip, fam, allIPs, err := resolveTargetIP(ctx, u.Hostname(), req.IPFamily)
	dnsDur := time.Since(dnsStart)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		return res
	}
	res.TargetIP = ip.String()
	res.IPFamily = fam

	hr := &HTTPResult{
		URL:         rawURL,
		DNSMS:       durMS(dnsDur),
		ResolvedIPs: allIPs,
	}

	if proto == "h3" {
		return runHTTPH3(ctx, u, ip, fam, hr, res, totalStart)
	}

	var connMu sync.Mutex
	var connStart, tlsStart, wroteReq time.Time
	var connDur, tlsDur, ttfbDur time.Duration
	var tlsState tls.ConnectionState

	tcpNet := "tcp"
	if fam == "ipv4" {
		tcpNet = "tcp4"
	} else if fam == "ipv6" {
		tcpNet = "tcp6"
	}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	tr := &http.Transport{
		TLSClientConfig: tlsCfg,
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			h, p, splitErr := net.SplitHostPort(addr)
			if splitErr == nil && strings.EqualFold(h, u.Hostname()) {
				return dialer.DialContext(dctx, tcpNet, net.JoinHostPort(ip.String(), p))
			}
			return dialer.DialContext(dctx, tcpNet, addr)
		},
		DisableKeepAlives: true,
	}
	switch proto {
	case "h1":
		tlsCfg.NextProtos = []string{"http/1.1"}
		tr.ForceAttemptHTTP2 = false
		tr.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	case "h2":
		tlsCfg.NextProtos = []string{"h2"}
		tr.ForceAttemptHTTP2 = true
	default:
		tr.ForceAttemptHTTP2 = true
	}
	defer tr.CloseIdleConnections()

	redirects := 0
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			redirects = len(via)
			if len(via) >= 6 {
				return fmt.Errorf("stopped after 6 redirects")
			}
			return nil
		},
	}

	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) {
			connMu.Lock()
			if connStart.IsZero() {
				connStart = time.Now()
			}
			connMu.Unlock()
		},
		ConnectDone: func(_, _ string, err error) {
			connMu.Lock()
			if err == nil && !connStart.IsZero() && connDur == 0 {
				connDur = time.Since(connStart)
			}
			connMu.Unlock()
		},
		TLSHandshakeStart: func() {
			connMu.Lock()
			if tlsStart.IsZero() {
				tlsStart = time.Now()
			}
			connMu.Unlock()
		},
		TLSHandshakeDone: func(st tls.ConnectionState, err error) {
			connMu.Lock()
			if err == nil && !tlsStart.IsZero() && tlsDur == 0 {
				tlsDur = time.Since(tlsStart)
				tlsState = st
			}
			connMu.Unlock()
		},
		WroteRequest: func(_ httptrace.WroteRequestInfo) {
			connMu.Lock()
			wroteReq = time.Now()
			connMu.Unlock()
		},
		GotFirstResponseByte: func() {
			connMu.Lock()
			if !wroteReq.IsZero() && ttfbDur == 0 {
				ttfbDur = time.Since(wroteReq)
			}
			connMu.Unlock()
		},
	}

	httpReq, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, rawURL, nil)
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		return res
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	resp, err := client.Do(httpReq)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.HTTP = hr
		return res
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 2*1024*1024))
	totalDur := time.Since(totalStart)

	connMu.Lock()
	hr.ConnectMS = durMS(connDur)
	hr.TLSMS = durMS(tlsDur)
	hr.TTFBMS = durMS(ttfbDur)
	st := tlsState
	connMu.Unlock()

	if st.Version == 0 && resp.TLS != nil {
		st = *resp.TLS
	}
	fillHTTPResponse(hr, resp, st, n, redirects, totalDur)

	res.Success = resp.StatusCode >= 200 && resp.StatusCode < 500
	if !res.Success {
		res.ErrorKind = "http_error"
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = hr.TTFBMS
	if res.LatencyMS == 0 {
		res.LatencyMS = hr.TotalMS
	}
	res.TotalMS = hr.TotalMS
	res.HTTP = hr
	return res
}

func runHTTPH3(ctx context.Context, u *url.URL, ip net.IP, fam string, hr *HTTPResult, res Result, totalStart time.Time) Result {
	udpNet := "udp4"
	if fam == "ipv6" {
		udpNet = "udp6"
	}
	var handshakeDur time.Duration
	var tlsState tls.ConnectionState
	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{
			ServerName: u.Hostname(),
			NextProtos: []string{http3.NextProtoH3},
			MinVersion: tls.VersionTLS13,
		},
		QUICConfig: &quic.Config{
			HandshakeIdleTimeout: 6 * time.Second,
			MaxIdleTimeout:       12 * time.Second,
		},
		Dial: func(dctx context.Context, addr string, tlsCfg *tls.Config, qCfg *quic.Config) (*quic.Conn, error) {
			_, p, err := net.SplitHostPort(addr)
			if err != nil {
				p = "443"
			}
			udpAddr, err := net.ResolveUDPAddr(udpNet, net.JoinHostPort(ip.String(), p))
			if err != nil {
				return nil, err
			}
			pc, err := net.ListenUDP(udpNet, nil)
			if err != nil {
				return nil, err
			}
			hsStart := time.Now()
			qc, err := quic.Dial(dctx, pc, udpAddr, tlsCfg, qCfg)
			if err != nil {
				_ = pc.Close()
				return nil, err
			}
			handshakeDur = time.Since(hsStart)
			tlsState = qc.ConnectionState().TLS
			return qc, nil
		},
	}
	defer tr.Close()

	client := &http.Client{Transport: tr}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		return res
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	reqStart := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.HTTP = hr
		return res
	}
	defer resp.Body.Close()
	ttfbDur := time.Since(reqStart)
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 2*1024*1024))
	totalDur := time.Since(totalStart)

	hr.ConnectMS = durMS(handshakeDur)
	hr.TLSMS = durMS(handshakeDur)
	hr.TTFBMS = durMS(ttfbDur)
	fillHTTPResponse(hr, resp, tlsState, n, 0, totalDur)
	if hr.ALPN == "" {
		hr.ALPN = "h3"
	}

	res.Success = resp.StatusCode >= 200 && resp.StatusCode < 500
	if !res.Success {
		res.ErrorKind = "http_error"
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = hr.TTFBMS
	res.TotalMS = hr.TotalMS
	res.HTTP = hr
	return res
}

func fillHTTPResponse(hr *HTTPResult, resp *http.Response, st tls.ConnectionState, bodyBytes int64, redirects int, totalDur time.Duration) {
	hr.HTTPStatus = resp.StatusCode
	hr.Protocol = resp.Proto
	hr.ALPN = st.NegotiatedProtocol
	if hr.ALPN == "" {
		hr.ALPN = resp.Proto
	}
	hr.TotalMS = durMS(totalDur)
	hr.BytesReceived = bodyBytes
	hr.Redirects = redirects
	if resp.Request != nil && resp.Request.URL != nil {
		hr.FinalURL = resp.Request.URL.String()
	}
	hr.ContentType = resp.Header.Get("Content-Type")
	hr.AltSvc = resp.Header.Get("Alt-Svc")
	hr.H3Advertised = strings.Contains(strings.ToLower(hr.AltSvc), "h3")
	if st.Version != 0 {
		hr.TLSVersion = tlsVersionStr(st.Version)
		hr.TLSCipher = tls.CipherSuiteName(st.CipherSuite)
	}
	if len(st.PeerCertificates) > 0 {
		cert := st.PeerCertificates[0]
		hr.CertSubject = cert.Subject.CommonName
		hr.CertIssuer = cert.Issuer.CommonName
		hr.CertNotAfter = cert.NotAfter.UTC().Format(time.RFC3339)
		hr.CertDaysLeft = int(time.Until(cert.NotAfter).Hours() / 24)
	}
}
