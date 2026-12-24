package diag

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
	"moshiro-agent/internal/probe"
)

func runPMTU(ctx context.Context, req Request, res Result) Result {
	totalStart := time.Now()
	target := strings.TrimSpace(req.Target)
	if target == "" {
		res.ErrorKind = "invalid_request"
		res.Error = "target is required"
		return res
	}

	host := target
	port := req.Port
	if h, p, err := net.SplitHostPort(target); err == nil {
		host = h
		if pn, perr := strconv.Atoi(p); perr == nil && pn > 0 {
			port = pn
		}
	}
	if port <= 0 {
		if req.IsPeerAgent {
			port = 19400
		} else {
			port = 443
		}
	}

	ip, fam, _, err := resolveTargetIP(ctx, host, req.IPFamily)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		return res
	}
	res.TargetIP = ip.String()
	res.IPFamily = fam

	if req.IsPeerAgent {
		return runPMTUDFEcho(ctx, ip, fam, port, res, totalStart)
	}
	return runPMTUQUICInitial(ctx, host, ip, fam, port, res, totalStart)
}

// runPMTUDFEcho sends DF-flagged UDP packets to a peer Agent's PMTU echo endpoint
// and binary-searches the exact path MTU while checking QUIC 1200/1280/1452B milestones.
func runPMTUDFEcho(ctx context.Context, ip net.IP, fam string, port int, res Result, totalStart time.Time) Result {
	isV6 := fam == "ipv6"
	udpNet := "udp4"
	headerBytes := 28 // 20B IPv4 + 8B UDP
	if isV6 {
		udpNet = "udp6"
		headerBytes = 48 // 40B IPv6 + 8B UDP
	}
	conn, err := net.DialUDP(udpNet, nil, &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		return res
	}
	defer conn.Close()
	_ = setDontFragment(conn, isV6)

	pmtuRes := &PMTUResult{Method: "udp_df_echo"}
	var seq uint32
	probeSize := func(ipSize int) PMTUStep {
		payloadLen := ipSize - headerBytes
		if payloadLen < 16 {
			payloadLen = 16
		}
		seq++
		pkt := probe.BuildPMTUPacket(seq, payloadLen)
		var lastStep PMTUStep
		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				return PMTUStep{SizeBytes: ipSize, Status: "timeout", Error: ctx.Err().Error()}
			}
			_ = conn.SetDeadline(time.Now().Add(900 * time.Millisecond))
			start := time.Now()
			if _, werr := conn.Write(pkt); werr != nil {
				if isMsgSizeErr(werr) {
					return PMTUStep{SizeBytes: ipSize, Status: "too_big", Error: werr.Error()}
				}
				lastStep = PMTUStep{SizeBytes: ipSize, Status: "error", Error: werr.Error()}
				continue
			}
			var buf [64]byte
			n, rerr := conn.Read(buf[:])
			if rerr != nil {
				if isMsgSizeErr(rerr) {
					return PMTUStep{SizeBytes: ipSize, Status: "too_big", Error: rerr.Error()}
				}
				lastStep = PMTUStep{SizeBytes: ipSize, Status: "timeout", Error: rerr.Error()}
				continue
			}
			ackSeq, echoedLen, ok := probe.ParsePMTUAck(buf[:n])
			if ok && ackSeq == seq && echoedLen == payloadLen {
				return PMTUStep{SizeBytes: ipSize, Status: "ok", RTTMS: durMS(time.Since(start))}
			}
		}
		return lastStep
	}

	// Probe key checkpoints first (small baseline + QUIC minimum 1200 + IPv6 min 1280 + 1452 + 1500).
	baseStep := probeSize(576)
	pmtuRes.Steps = append(pmtuRes.Steps, baseStep)
	if baseStep.Status != "ok" {
		res.ErrorKind = "udp_blocked"
		res.Error = "baseline 576B UDP PMTU probe failed"
		res.PMTU = pmtuRes
		res.TotalMS = durMS(time.Since(totalStart))
		return res
	}

	low := 576
	high := 1500
	var firstOKRTT float64 = baseStep.RTTMS
	sawTimeout := false
	for _, cp := range []int{1200, 1280, 1452, 1500} {
		if ctx.Err() != nil {
			break
		}
		st := probeSize(cp)
		pmtuRes.Steps = append(pmtuRes.Steps, st)
		if st.Status == "ok" {
			low = cp
			if cp == 1200 {
				pmtuRes.QUIC1200OK = true
			}
			if cp == 1280 {
				pmtuRes.QUIC1280OK = true
			}
			if cp == 1452 {
				pmtuRes.QUIC1452OK = true
			}
			if st.RTTMS > 0 {
				firstOKRTT = st.RTTMS
			}
		} else {
			if st.Status == "timeout" {
				sawTimeout = true
			}
			high = cp - 1
			break
		}
	}

	// Binary search between low and high to pinpoint PMTU to within 8 bytes.
	for high-low > 8 && ctx.Err() == nil {
		mid := (low + high + 1) / 2
		st := probeSize(mid)
		pmtuRes.Steps = append(pmtuRes.Steps, st)
		if st.Status == "ok" {
			low = mid
		} else {
			if st.Status == "timeout" {
				sawTimeout = true
			}
			high = mid - 1
		}
	}

	pmtuRes.PMTUBytes = low
	if low >= 1200 {
		pmtuRes.QUIC1200OK = true
	}
	if low >= 1280 {
		pmtuRes.QUIC1280OK = true
	}
	if low >= 1452 {
		pmtuRes.QUIC1452OK = true
	}
	// Blackhole indicator: small packets pass, larger packets silently time out without ICMP Fragmentation Needed (too_big), or QUIC 1200B fails.
	pmtuRes.BlackholeDetected = !pmtuRes.QUIC1200OK || (sawTimeout && low < 1500)

	res.Success = pmtuRes.QUIC1200OK
	if !res.Success {
		res.ErrorKind = "pmtu_blackhole"
		res.Error = fmt.Sprintf("PMTU %dB below QUIC minimum 1200B", pmtuRes.PMTUBytes)
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = firstOKRTT
	res.TotalMS = durMS(time.Since(totalStart))
	res.PMTU = pmtuRes
	return res
}

// runPMTUQUICInitial tests QUIC handshake at progressive InitialPacketSize values
// (1200, 1280, 1350, 1452) with DPLPMTUD disabled to detect QUIC 1200B or PMTU blackholes
// against external QUIC/HTTP3 servers (e.g. cloudflare.com:443).
func runPMTUQUICInitial(ctx context.Context, host string, ip net.IP, fam string, port int, res Result, totalStart time.Time) Result {
	udpNet := "udp4"
	headerBytes := 28
	if fam == "ipv6" {
		udpNet = "udp6"
		headerBytes = 48
	}
	udpAddr := &net.UDPAddr{IP: ip, Port: port}
	pmtuRes := &PMTUResult{Method: "quic_initial"}
	sni := host
	if net.ParseIP(host) != nil {
		sni = ""
	}

	sizes := []uint16{1200, 1280, 1350, 1452}
	bestQUIC := 0
	var bestRTT float64
	sawTimeoutAfter1200 := false

	for _, sz := range sizes {
		if ctx.Err() != nil {
			break
		}
		pc, err := net.ListenUDP(udpNet, nil)
		if err != nil {
			pmtuRes.Steps = append(pmtuRes.Steps, PMTUStep{SizeBytes: int(sz) + headerBytes, Status: "error", Error: err.Error()})
			break
		}
		_ = setDontFragment(pc, fam == "ipv6")
		tlsCfg := &tls.Config{
			ServerName:         sni,
			InsecureSkipVerify: sni == "",
			NextProtos:         []string{"h3"},
			MinVersion:         tls.VersionTLS13,
		}
		qCfg := &quic.Config{
			InitialPacketSize:       sz,
			DisablePathMTUDiscovery: true,
			HandshakeIdleTimeout:    2500 * time.Millisecond,
			MaxIdleTimeout:          5 * time.Second,
		}
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		start := time.Now()
		qc, qerr := quic.Dial(dctx, pc, udpAddr, tlsCfg, qCfg)
		elapsed := durMS(time.Since(start))
		cancel()
		if qerr == nil {
			_ = qc.CloseWithError(0, "pmtu-done")
			_ = pc.Close()
			bestQUIC = int(sz)
			if bestRTT == 0 {
				bestRTT = elapsed
			}
			pmtuRes.Steps = append(pmtuRes.Steps, PMTUStep{SizeBytes: int(sz) + headerBytes, Status: "ok", RTTMS: elapsed})
			if sz == 1200 {
				pmtuRes.QUIC1200OK = true
			}
			if sz == 1280 {
				pmtuRes.QUIC1280OK = true
			}
			if sz == 1452 {
				pmtuRes.QUIC1452OK = true
			}
			continue
		}
		_ = pc.Close()
		st := "timeout"
		if isMsgSizeErr(qerr) {
			st = "too_big"
		} else if classifyErr(qerr) != "timeout" {
			st = "error"
		}
		if st == "timeout" && bestQUIC >= 1200 {
			sawTimeoutAfter1200 = true
		}
		pmtuRes.Steps = append(pmtuRes.Steps, PMTUStep{SizeBytes: int(sz) + headerBytes, Status: st, RTTMS: elapsed, Error: qerr.Error()})
		break
	}

	if bestQUIC > 0 {
		pmtuRes.PMTUBytes = bestQUIC + headerBytes
	}
	pmtuRes.BlackholeDetected = !pmtuRes.QUIC1200OK || sawTimeoutAfter1200
	res.Success = pmtuRes.QUIC1200OK
	if !res.Success {
		res.ErrorKind = "pmtu_blackhole"
		res.Error = "QUIC 1200B initial handshake failed"
	} else {
		res.ErrorKind = "ok"
	}
	res.LatencyMS = bestRTT
	res.TotalMS = durMS(time.Since(totalStart))
	res.PMTU = pmtuRes
	return res
}
