//go:build linux

package diag

import (
	"context"
	"encoding/binary"
	"net"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// executeTrace supports non-root Linux traceroute via:
//   - icmp: SOCK_DGRAM + IPPROTO_ICMP/ICMPV6 + IP_RECVERR (falls back to udp in auto mode when ping_group_range blocks ICMP)
//   - udp:  SOCK_DGRAM + IPPROTO_UDP + IP_RECVERR
//   - tcp:  non-blocking TCP SYN with IP_TTL + IP_RECVERR
func executeTrace(ctx context.Context, targetIP net.IP, protocol string, port, maxHops, queries int) (*TraceResult, error) {
	return executeTraceStream(ctx, targetIP, protocol, port, maxHops, queries, nil)
}

func executeTraceStream(ctx context.Context, targetIP net.IP, protocol string, port, maxHops, queries int, onHop func(TraceHop)) (*TraceResult, error) {
	isV6 := targetIP.To4() == nil
	mode := protocol
	if mode == "" || mode == "auto" {
		if canOpenLinuxDgramICMP(isV6) {
			mode = "icmp"
		} else {
			mode = "udp"
		}
	} else if mode == "icmp" && !canOpenLinuxDgramICMP(isV6) {
		mode = "udp"
	}
	if port <= 0 {
		port = 443
	}

	hops := make([]TraceHop, maxHops)
	reachedHop := 0
	var mu sync.Mutex

	const waveSize = 6
	for startTTL := 1; startTTL <= maxHops && ctx.Err() == nil; startTTL += waveSize {
		endTTL := startTTL + waveSize - 1
		if endTTL > maxHops {
			endTTL = maxHops
		}
		var wg sync.WaitGroup
		for ttl := startTTL; ttl <= endTTL; ttl++ {
			curTTL := ttl
			wg.Add(1)
			go func() {
				defer wg.Done()
				var samples []hopSample
				reached := false
				for q := 0; q < queries && ctx.Err() == nil; q++ {
					var peer string
					var rtt float64
					var hitTarget, ok bool
					switch mode {
					case "icmp":
						peer, rtt, hitTarget, ok = probeLinuxICMPHop(ctx, targetIP, isV6, curTTL, curTTL*10+q, 1200*time.Millisecond)
					case "tcp":
						peer, rtt, hitTarget, ok = probeLinuxTCPHop(ctx, targetIP, isV6, curTTL, port, 1400*time.Millisecond)
					default:
						peer, rtt, hitTarget, ok = probeLinuxUDPHop(ctx, targetIP, isV6, curTTL, 33434+curTTL*3+q, 1200*time.Millisecond)
					}
					if ok {
						samples = append(samples, hopSample{IP: peer, RTT: rtt})
						if hitTarget || peer == targetIP.String() {
							reached = true
						}
					}
				}
				hop := finalizeHopMulti(curTTL, queries, samples)
				mu.Lock()
				hops[curTTL-1] = hop
				if reached && (reachedHop == 0 || curTTL < reachedHop) {
					reachedHop = curTTL
				}
				mu.Unlock()
				if onHop != nil {
					onHop(hop)
				}
			}()
		}
		wg.Wait()
		if reachedHop > 0 {
			hops = hops[:reachedHop]
			break
		}
	}

	return &TraceResult{
		ProtocolUsed: mode,
		Reached:      reachedHop > 0,
		TotalHops:    len(hops),
		MaxHops:      maxHops,
		Hops:         hops,
	}, nil
}

func canOpenLinuxDgramICMP(isV6 bool) bool {
	domain := unix.AF_INET
	proto := unix.IPPROTO_ICMP
	if isV6 {
		domain = unix.AF_INET6
		proto = unix.IPPROTO_ICMPV6
	}
	fd, err := unix.Socket(domain, unix.SOCK_DGRAM, proto)
	if err != nil {
		return false
	}
	_ = unix.Close(fd)
	return true
}

func probeLinuxICMPHop(ctx context.Context, targetIP net.IP, isV6 bool, ttl, seq int, timeout time.Duration) (peerIP string, rttMS float64, reached bool, ok bool) {
	domain := unix.AF_INET
	proto := unix.IPPROTO_ICMP
	if isV6 {
		domain = unix.AF_INET6
		proto = unix.IPPROTO_ICMPV6
	}
	fd, err := unix.Socket(domain, unix.SOCK_DGRAM, proto)
	if err != nil {
		return "", 0, false, false
	}
	defer unix.Close(fd)

	if isV6 {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, ttl)
	} else {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl)
	}

	var dst unix.Sockaddr
	if isV6 {
		sa := &unix.SockaddrInet6{}
		copy(sa.Addr[:], targetIP.To16())
		dst = sa
	} else {
		sa := &unix.SockaddrInet4{}
		copy(sa.Addr[:], targetIP.To4())
		dst = sa
	}
	if err := unix.Connect(fd, dst); err != nil {
		return "", 0, false, false
	}

	pkt := make([]byte, 16)
	if isV6 {
		pkt[0] = 128 // ICMPv6 Echo Request
	} else {
		pkt[0] = 8 // ICMPv4 Echo Request
	}
	binary.BigEndian.PutUint16(pkt[6:8], uint16(seq))
	copy(pkt[8:], "moshiro!")
	if !isV6 {
		cs := icmpChecksum(pkt)
		binary.BigEndian.PutUint16(pkt[2:4], cs)
	}

	start := time.Now()
	if _, err := unix.Write(fd, pkt); err != nil {
		return "", 0, false, false
	}
	return pollLinuxErrQueueOrReply(ctx, fd, targetIP, isV6, start, timeout, false)
}

func probeLinuxUDPHop(ctx context.Context, targetIP net.IP, isV6 bool, ttl int, dstPort int, timeout time.Duration) (peerIP string, rttMS float64, reached bool, ok bool) {
	domain := unix.AF_INET
	if isV6 {
		domain = unix.AF_INET6
	}
	fd, err := unix.Socket(domain, unix.SOCK_DGRAM, unix.IPPROTO_UDP)
	if err != nil {
		return "", 0, false, false
	}
	defer unix.Close(fd)

	if isV6 {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, ttl)
	} else {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl)
	}

	var dst unix.Sockaddr
	if isV6 {
		sa := &unix.SockaddrInet6{Port: dstPort}
		copy(sa.Addr[:], targetIP.To16())
		dst = sa
	} else {
		sa := &unix.SockaddrInet4{Port: dstPort}
		copy(sa.Addr[:], targetIP.To4())
		dst = sa
	}
	if err := unix.Connect(fd, dst); err != nil {
		return "", 0, false, false
	}

	start := time.Now()
	if _, err := unix.Write(fd, []byte("moshiro-trace")); err != nil {
		return "", 0, false, false
	}
	return pollLinuxErrQueueOrReply(ctx, fd, targetIP, isV6, start, timeout, false)
}

func probeLinuxTCPHop(ctx context.Context, targetIP net.IP, isV6 bool, ttl int, dstPort int, timeout time.Duration) (peerIP string, rttMS float64, reached bool, ok bool) {
	domain := unix.AF_INET
	if isV6 {
		domain = unix.AF_INET6
	}
	fd, err := unix.Socket(domain, unix.SOCK_STREAM|unix.SOCK_NONBLOCK, unix.IPPROTO_TCP)
	if err != nil {
		return "", 0, false, false
	}
	defer unix.Close(fd)

	if isV6 {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, ttl)
	} else {
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1)
		_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl)
	}

	var dst unix.Sockaddr
	if isV6 {
		sa := &unix.SockaddrInet6{Port: dstPort}
		copy(sa.Addr[:], targetIP.To16())
		dst = sa
	} else {
		sa := &unix.SockaddrInet4{Port: dstPort}
		copy(sa.Addr[:], targetIP.To4())
		dst = sa
	}

	start := time.Now()
	err = unix.Connect(fd, dst)
	if err == nil {
		return targetIP.String(), durMS(time.Since(start)), true, true
	}
	if err != unix.EINPROGRESS {
		return "", 0, false, false
	}
	return pollLinuxErrQueueOrReply(ctx, fd, targetIP, isV6, start, timeout, true)
}

func pollLinuxErrQueueOrReply(ctx context.Context, fd int, targetIP net.IP, isV6 bool, start time.Time, timeout time.Duration, isTCP bool) (peerIP string, rttMS float64, reached bool, ok bool) {
	deadline := time.Now().Add(timeout)
	dataBuf := make([]byte, 256)
	oobBuf := make([]byte, 512)
	events := int16(unix.POLLERR | unix.POLLIN)
	if isTCP {
		events = unix.POLLERR | unix.POLLOUT
	}
	for time.Now().Before(deadline) && ctx.Err() == nil {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		pollMs := int(rem.Milliseconds())
		if pollMs > 250 {
			pollMs = 250
		}
		pfds := []unix.PollFd{{Fd: int32(fd), Events: events}}
		n, perr := unix.Poll(pfds, pollMs)
		if perr != nil || n <= 0 {
			continue
		}
		if pfds[0].Revents&unix.POLLERR != 0 {
			_, oobn, _, _, rerr := unix.Recvmsg(fd, dataBuf, oobBuf, unix.MSG_ERRQUEUE)
			if rerr == nil && oobn > 0 {
				rtt := durMS(time.Since(start))
				cmsgs, cerr := unix.ParseSocketControlMessage(oobBuf[:oobn])
				if cerr == nil {
					for _, cm := range cmsgs {
						if (cm.Header.Level == unix.SOL_IP && cm.Header.Type == unix.IP_RECVERR) ||
							(cm.Header.Level == unix.SOL_IPV6 && cm.Header.Type == unix.IPV6_RECVERR) {
							ipStr, isReached := parseSockExtendedErr(cm.Data, isV6)
							if ipStr != "" {
								return ipStr, rtt, isReached, true
							}
						}
					}
				}
			}
			if isTCP {
				soErr, serr := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
				if serr == nil && unix.Errno(soErr) == unix.ECONNREFUSED {
					// Target host answered SYN with RST — reached!
					return targetIP.String(), durMS(time.Since(start)), true, true
				}
				return "", 0, false, false
			}
		}
		if isTCP && pfds[0].Revents&unix.POLLOUT != 0 {
			soErr, serr := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
			if serr == nil && soErr == 0 {
				return targetIP.String(), durMS(time.Since(start)), true, true
			}
			if serr == nil && unix.Errno(soErr) == unix.ECONNREFUSED {
				return targetIP.String(), durMS(time.Since(start)), true, true
			}
			return "", 0, false, false
		}
		if !isTCP && pfds[0].Revents&unix.POLLIN != 0 {
			return targetIP.String(), durMS(time.Since(start)), true, true
		}
	}
	return "", 0, false, false
}

// parseSockExtendedErr extracts offender IP and reached status from Linux sock_extended_err + trailing sockaddr.
func parseSockExtendedErr(data []byte, isV6 bool) (ipStr string, reached bool) {
	// struct sock_extended_err is 16 bytes:
	// [0:4] ee_errno, [4] ee_origin, [5] ee_type, [6] ee_code, [7] ee_pad, [8:12] ee_info, [12:16] ee_data
	if len(data) < 16 {
		return "", false
	}
	origin := data[4]
	icmpType := data[5]
	// SO_EE_ORIGIN_ICMP = 2, SO_EE_ORIGIN_ICMP6 = 3
	if origin == 2 {
		// ICMPv4: type 3 (Dest Unreachable) means target reached; type 11 = Time Exceeded.
		reached = icmpType == 3
	} else if origin == 3 {
		// ICMPv6: type 1 (Dest Unreachable) means target reached; type 3 = Time Exceeded.
		reached = icmpType == 1
	}
	sa := data[16:]
	if len(sa) < 2 {
		return "", reached
	}
	family := binary.LittleEndian.Uint16(sa[0:2])
	if family == unix.AF_INET && len(sa) >= 8 {
		return net.IPv4(sa[4], sa[5], sa[6], sa[7]).String(), reached
	}
	if (family == unix.AF_INET6 || isV6) && len(sa) >= 24 {
		return net.IP(sa[8:24]).String(), reached
	}
	return "", reached
}
