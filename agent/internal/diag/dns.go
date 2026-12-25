package diag

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

const (
	dnsTypeA     uint16 = 1
	dnsTypeNS    uint16 = 2
	dnsTypeCNAME uint16 = 5
	dnsTypeSOA   uint16 = 6
	dnsTypePTR   uint16 = 12
	dnsTypeMX    uint16 = 15
	dnsTypeTXT   uint16 = 16
	dnsTypeAAAA  uint16 = 28
	dnsTypeSVCB  uint16 = 64
	dnsTypeHTTPS uint16 = 65
)

func parseQType(s string) (uint16, string) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", "A":
		return dnsTypeA, "A"
	case "AAAA":
		return dnsTypeAAAA, "AAAA"
	case "CNAME":
		return dnsTypeCNAME, "CNAME"
	case "MX":
		return dnsTypeMX, "MX"
	case "TXT":
		return dnsTypeTXT, "TXT"
	case "NS":
		return dnsTypeNS, "NS"
	case "PTR":
		return dnsTypePTR, "PTR"
	case "SOA":
		return dnsTypeSOA, "SOA"
	case "SVCB":
		return dnsTypeSVCB, "SVCB"
	case "HTTPS":
		return dnsTypeHTTPS, "HTTPS"
	default:
		return dnsTypeA, "A"
	}
}

func qtypeName(t uint16) string {
	switch t {
	case dnsTypeA:
		return "A"
	case dnsTypeNS:
		return "NS"
	case dnsTypeCNAME:
		return "CNAME"
	case dnsTypeSOA:
		return "SOA"
	case dnsTypePTR:
		return "PTR"
	case dnsTypeMX:
		return "MX"
	case dnsTypeTXT:
		return "TXT"
	case dnsTypeAAAA:
		return "AAAA"
	case dnsTypeSVCB:
		return "SVCB"
	case dnsTypeHTTPS:
		return "HTTPS"
	default:
		return fmt.Sprintf("TYPE%d", t)
	}
}

func rcodeLabel(rc int) string {
	switch rc {
	case 0:
		return "NOERROR"
	case 1:
		return "FORMERR"
	case 2:
		return "SERVFAIL"
	case 3:
		return "NXDOMAIN"
	case 4:
		return "NOTIMP"
	case 5:
		return "REFUSED"
	default:
		return fmt.Sprintf("RCODE%d", rc)
	}
}

func buildDNSQuery(domain string, qtype uint16) ([]byte, uint16, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if domain == "" {
		return nil, 0, fmt.Errorf("domain is required")
	}
	var idBytes [2]byte
	_, _ = rand.Read(idBytes[:])
	id := binary.BigEndian.Uint16(idBytes[:])

	var buf bytes.Buffer
	// Header: ID, Flags (RD=1, AD=1 -> 0x0120), QDCOUNT=1, AN=0, NS=0, AR=1 (EDNS0)
	_ = binary.Write(&buf, binary.BigEndian, id)
	_ = binary.Write(&buf, binary.BigEndian, uint16(0x0120))
	_ = binary.Write(&buf, binary.BigEndian, uint16(1))
	_ = binary.Write(&buf, binary.BigEndian, uint16(0))
	_ = binary.Write(&buf, binary.BigEndian, uint16(0))
	_ = binary.Write(&buf, binary.BigEndian, uint16(1))

	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, 0, fmt.Errorf("invalid domain label: %q", label)
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0)
	_ = binary.Write(&buf, binary.BigEndian, qtype)
	_ = binary.Write(&buf, binary.BigEndian, uint16(1)) // IN

	// EDNS0 OPT record (UDP payload 1232, DO=0)
	buf.WriteByte(0)
	_ = binary.Write(&buf, binary.BigEndian, uint16(41))   // OPT
	_ = binary.Write(&buf, binary.BigEndian, uint16(1232)) // payload size
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))    // ext rcode + flags
	_ = binary.Write(&buf, binary.BigEndian, uint16(0))    // rdlen
	return buf.Bytes(), id, nil
}

func decodeDNSName(msg []byte, offset int) (string, int, error) {
	var labels []string
	origOffset := offset
	jumped := false
	seen := 0
	for {
		if offset >= len(msg) {
			return "", 0, fmt.Errorf("truncated dns name")
		}
		l := int(msg[offset])
		if l == 0 {
			if !jumped {
				origOffset = offset + 1
			}
			break
		}
		if l&0xC0 == 0xC0 {
			if offset+1 >= len(msg) {
				return "", 0, fmt.Errorf("truncated dns pointer")
			}
			ptr := int(binary.BigEndian.Uint16(msg[offset:offset+2]) & 0x3FFF)
			if !jumped {
				origOffset = offset + 2
				jumped = true
			}
			offset = ptr
			seen++
			if seen > 32 {
				return "", 0, fmt.Errorf("dns pointer loop")
			}
			continue
		}
		offset++
		if offset+l > len(msg) {
			return "", 0, fmt.Errorf("truncated dns label")
		}
		labels = append(labels, string(msg[offset:offset+l]))
		offset += l
	}
	return strings.Join(labels, "."), origOffset, nil
}

func parseDNSResponse(msg []byte, expectedID uint16, out *DNSResult) error {
	if len(msg) < 12 {
		return fmt.Errorf("dns response too short (%d bytes)", len(msg))
	}
	id := binary.BigEndian.Uint16(msg[0:2])
	if expectedID != 0 && id != expectedID {
		return fmt.Errorf("dns id mismatch")
	}
	flags := binary.BigEndian.Uint16(msg[2:4])
	qdCount := int(binary.BigEndian.Uint16(msg[4:6]))
	anCount := int(binary.BigEndian.Uint16(msg[6:8]))

	out.RCODE = int(flags & 0x000F)
	out.RCODELabel = rcodeLabel(out.RCODE)
	out.Authoritative = (flags & 0x0400) != 0
	out.Truncated = (flags & 0x0200) != 0
	out.RecursionAvail = (flags & 0x0080) != 0
	out.AuthenticatedData = (flags & 0x0020) != 0

	off := 12
	for i := 0; i < qdCount; i++ {
		_, next, err := decodeDNSName(msg, off)
		if err != nil {
			return err
		}
		if next+4 > len(msg) {
			return fmt.Errorf("truncated dns question")
		}
		off = next + 4
	}

	for i := 0; i < anCount && off < len(msg); i++ {
		name, next, err := decodeDNSName(msg, off)
		if err != nil {
			return err
		}
		if next+10 > len(msg) {
			return fmt.Errorf("truncated dns answer")
		}
		rtype := binary.BigEndian.Uint16(msg[next : next+2])
		ttl := binary.BigEndian.Uint32(msg[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdlen > len(msg) {
			return fmt.Errorf("truncated dns rdata")
		}
		rdata := msg[rdataStart : rdataStart+rdlen]
		val := formatRData(msg, rtype, rdataStart, rdata)
		out.Answers = append(out.Answers, DNSAnswer{
			Name:  name,
			Type:  qtypeName(rtype),
			TTL:   ttl,
			Value: val,
		})
		if rtype == dnsTypeA || rtype == dnsTypeAAAA {
			out.ResolvedIPs = append(out.ResolvedIPs, val)
		}
		off = rdataStart + rdlen
	}
	return nil
}

func formatRData(msg []byte, rtype uint16, start int, rdata []byte) string {
	switch rtype {
	case dnsTypeA:
		if len(rdata) == 4 {
			return net.IP(rdata).String()
		}
	case dnsTypeAAAA:
		if len(rdata) == 16 {
			return net.IP(rdata).String()
		}
	case dnsTypeCNAME, dnsTypeNS, dnsTypePTR:
		if n, _, err := decodeDNSName(msg, start); err == nil {
			return n
		}
	case dnsTypeMX:
		if len(rdata) >= 3 {
			pref := binary.BigEndian.Uint16(rdata[0:2])
			if n, _, err := decodeDNSName(msg, start+2); err == nil {
				return fmt.Sprintf("%d %s", pref, n)
			}
		}
	case dnsTypeTXT:
		var parts []string
		for i := 0; i < len(rdata); {
			l := int(rdata[i])
			i++
			if i+l > len(rdata) {
				break
			}
			parts = append(parts, string(rdata[i:i+l]))
			i += l
		}
		return strings.Join(parts, "")
	case dnsTypeHTTPS, dnsTypeSVCB:
		if len(rdata) >= 3 {
			prio := binary.BigEndian.Uint16(rdata[0:2])
			target, _, err := decodeDNSName(msg, start+2)
			if err == nil {
				if target == "" {
					target = "."
				}
				return fmt.Sprintf("prio=%d target=%s (%dB)", prio, target, len(rdata))
			}
		}
	}
	return fmt.Sprintf("%d bytes", len(rdata))
}

func defaultDNSServer() string {
	if data, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "nameserver" {
				if ip := net.ParseIP(fields[1]); ip != nil {
					return net.JoinHostPort(ip.String(), "53")
				}
			}
		}
	}
	return "1.1.1.1:53"
}

func runDNS(ctx context.Context, req Request, res Result) Result {
	totalStart := time.Now()
	qtype, qname := parseQType(req.RecordType)
	server := strings.TrimSpace(req.Server)
	if server == "" {
		server = defaultDNSServer()
	}
	if _, _, err := net.SplitHostPort(server); err != nil {
		server = net.JoinHostPort(server, "53")
	}
	transport := strings.ToLower(strings.TrimSpace(req.Protocol))
	if transport != "tcp" {
		transport = "udp"
	}

	dr := &DNSResult{
		Domain:     strings.TrimSpace(req.Target),
		RecordType: qname,
		Server:     server,
		Transport:  transport,
	}
	pkt, id, err := buildDNSQuery(req.Target, qtype)
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		res.DNS = dr
		return res
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	cStart := time.Now()
	conn, err := dialer.DialContext(ctx, transport, server)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	}
	dr.ConnectMS = durMS(time.Since(cStart))
	res.TargetIP, _, _, _ = func() (string, string, []string, error) {
		h, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		return h, "", nil, nil
	}()
	if parsed := net.ParseIP(res.TargetIP); parsed != nil {
		if parsed.To4() != nil {
			res.IPFamily = "ipv4"
		} else {
			res.IPFamily = "ipv6"
		}
	}

	qStart := time.Now()
	var respBytes []byte
	if transport == "tcp" {
		var lenBuf [2]byte
		binary.BigEndian.PutUint16(lenBuf[:], uint16(len(pkt)))
		if _, err := conn.Write(append(lenBuf[:], pkt...)); err != nil {
			res.ErrorKind = classifyErr(err)
			res.Error = err.Error()
			res.DNS = dr
			return res
		}
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			res.ErrorKind = classifyErr(err)
			res.Error = err.Error()
			res.DNS = dr
			return res
		}
		respLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		respBytes = make([]byte, respLen)
		if _, err := io.ReadFull(conn, respBytes); err != nil {
			res.ErrorKind = classifyErr(err)
			res.Error = err.Error()
			res.DNS = dr
			return res
		}
	} else {
		if _, err := conn.Write(pkt); err != nil {
			res.ErrorKind = classifyErr(err)
			res.Error = err.Error()
			res.DNS = dr
			return res
		}
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			res.ErrorKind = classifyErr(err)
			res.Error = err.Error()
			res.TotalMS = durMS(time.Since(totalStart))
			res.DNS = dr
			return res
		}
		respBytes = buf[:n]
	}
	dr.QueryMS = durMS(time.Since(qStart))
	dr.TotalMS = durMS(time.Since(totalStart))

	if err := parseDNSResponse(respBytes, id, dr); err != nil {
		res.ErrorKind = "parse_error"
		res.Error = err.Error()
		res.TotalMS = dr.TotalMS
		res.DNS = dr
		return res
	}
	res.Success = dr.RCODE == 0
	if !res.Success {
		res.ErrorKind = "dns_rcode"
		res.Error = dr.RCODELabel
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = dr.QueryMS
	res.TotalMS = dr.TotalMS
	res.DNS = dr
	return res
}

func runDoT(ctx context.Context, req Request, res Result) Result {
	totalStart := time.Now()
	domain := strings.TrimSpace(req.Target)
	server := strings.TrimSpace(req.Server)
	if server == "" {
		// Allow passing resolver directly as Target (e.g. "1.1.1.1:853" or "dns.google") while querying example.com
		if strings.Contains(domain, ":853") || net.ParseIP(domain) != nil {
			server = domain
			domain = "example.com"
		} else {
			server = "1.1.1.1:853"
		}
	}
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		host = server
		port = "853"
		server = net.JoinHostPort(host, port)
	}
	sni := strings.TrimSpace(req.SNI)
	if sni == "" {
		sni = host
	}
	qtype, qname := parseQType(req.RecordType)
	dr := &DNSResult{
		Domain:     domain,
		RecordType: qname,
		Server:     server,
		Transport:  "dot",
	}

	pkt, id, err := buildDNSQuery(domain, qtype)
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		res.DNS = dr
		return res
	}

	ip, fam, _, err := resolveTargetIP(ctx, host, req.IPFamily)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	res.TargetIP = ip.String()
	res.IPFamily = fam

	tcpNet := "tcp4"
	if fam == "ipv6" {
		tcpNet = "tcp6"
	}
	cStart := time.Now()
	rawConn, err := (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, tcpNet, net.JoinHostPort(ip.String(), port))
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	dr.ConnectMS = durMS(time.Since(cStart))

	tlsCfg := &tls.Config{
		ServerName: sni,
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"dot"},
	}
	tConn := tls.Client(rawConn, tlsCfg)
	defer tConn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = tConn.SetDeadline(dl)
	} else {
		_ = tConn.SetDeadline(time.Now().Add(8 * time.Second))
	}
	tlsStart := time.Now()
	if err := tConn.HandshakeContext(ctx); err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	dr.TLSMS = durMS(time.Since(tlsStart))
	st := tConn.ConnectionState()
	dr.TLSVersion = tlsVersionStr(st.Version)
	dr.TLSCipher = tls.CipherSuiteName(st.CipherSuite)
	dr.ALPN = st.NegotiatedProtocol
	if len(st.PeerCertificates) > 0 {
		dr.CertSubject = st.PeerCertificates[0].Subject.CommonName
		dr.CertDaysLeft = int(time.Until(st.PeerCertificates[0].NotAfter).Hours() / 24)
	}

	qStart := time.Now()
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(pkt)))
	if _, err := tConn.Write(append(lenBuf[:], pkt...)); err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	if _, err := io.ReadFull(tConn, lenBuf[:]); err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	respLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	respBytes := make([]byte, respLen)
	if _, err := io.ReadFull(tConn, respBytes); err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	dr.QueryMS = durMS(time.Since(qStart))
	dr.TotalMS = durMS(time.Since(totalStart))

	if err := parseDNSResponse(respBytes, id, dr); err != nil {
		res.ErrorKind = "parse_error"
		res.Error = err.Error()
		res.TotalMS = dr.TotalMS
		res.DNS = dr
		return res
	}
	res.Success = dr.RCODE == 0
	if !res.Success {
		res.ErrorKind = "dns_rcode"
		res.Error = dr.RCODELabel
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = dr.TotalMS
	res.TotalMS = dr.TotalMS
	res.DNS = dr
	return res
}

func runDoH(ctx context.Context, req Request, res Result) Result {
	totalStart := time.Now()
	domain := strings.TrimSpace(req.Target)
	endpoint := strings.TrimSpace(req.Server)
	if endpoint == "" {
		if strings.HasPrefix(domain, "https://") || strings.HasPrefix(domain, "http://") {
			endpoint = domain
			domain = "example.com"
		} else {
			endpoint = "https://1.1.1.1/dns-query"
		}
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	qtype, qname := parseQType(req.RecordType)
	proto := strings.ToLower(strings.TrimSpace(req.Protocol))

	dr := &DNSResult{
		Domain:     domain,
		RecordType: qname,
		Server:     endpoint,
		Transport:  "doh",
	}
	pkt, id, err := buildDNSQuery(domain, qtype)
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		res.DNS = dr
		return res
	}

	var client *http.Client
	if proto == "h3" {
		tr := &http3.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13},
			QUICConfig:      &quic.Config{HandshakeIdleTimeout: 6 * time.Second},
		}
		defer tr.Close()
		client = &http.Client{Transport: tr}
	} else {
		tr := &http.Transport{
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2: true,
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()
		client = &http.Client{Transport: tr}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(pkt))
	if err != nil {
		res.ErrorKind = "invalid_request"
		res.Error = err.Error()
		res.DNS = dr
		return res
	}
	httpReq.Header.Set("Content-Type", "application/dns-message")
	httpReq.Header.Set("Accept", "application/dns-message")
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	qStart := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		res.DNS = dr
		return res
	}
	dr.QueryMS = durMS(time.Since(qStart))
	dr.TotalMS = durMS(time.Since(totalStart))
	dr.HTTPStatus = resp.StatusCode
	dr.ALPN = resp.Proto
	if resp.TLS != nil {
		dr.TLSVersion = tlsVersionStr(resp.TLS.Version)
		dr.TLSCipher = tls.CipherSuiteName(resp.TLS.CipherSuite)
		if resp.TLS.NegotiatedProtocol != "" {
			dr.ALPN = resp.TLS.NegotiatedProtocol
		}
		if len(resp.TLS.PeerCertificates) > 0 {
			dr.CertSubject = resp.TLS.PeerCertificates[0].Subject.CommonName
			dr.CertDaysLeft = int(time.Until(resp.TLS.PeerCertificates[0].NotAfter).Hours() / 24)
		}
	}
	if resp.StatusCode != http.StatusOK {
		res.ErrorKind = "http_error"
		res.Error = fmt.Sprintf("DoH HTTP %d", resp.StatusCode)
		res.TotalMS = dr.TotalMS
		res.DNS = dr
		return res
	}
	if err := parseDNSResponse(body, id, dr); err != nil {
		res.ErrorKind = "parse_error"
		res.Error = err.Error()
		res.TotalMS = dr.TotalMS
		res.DNS = dr
		return res
	}
	res.Success = dr.RCODE == 0
	if !res.Success {
		res.ErrorKind = "dns_rcode"
		res.Error = dr.RCODELabel
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = dr.QueryMS
	res.TotalMS = dr.TotalMS
	res.DNS = dr
	return res
}
