//go:build linux || darwin

package diag

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i : i+2]))
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

func sendICMPEcho(ctx context.Context, ip net.IP, seq int, ttl int, timeout time.Duration) (icmpProbeReply, error) {
	if ctx.Err() != nil {
		return icmpProbeReply{Status: "timeout"}, ctx.Err()
	}
	v4 := ip.To4()
	isV6 := v4 == nil

	domain := unix.AF_INET
	proto := unix.IPPROTO_ICMP
	if isV6 {
		domain = unix.AF_INET6
		proto = unix.IPPROTO_ICMPV6
	}

	// Prefer unprivileged SOCK_DGRAM ICMP socket, fallback to SOCK_RAW.
	fd, err := unix.Socket(domain, unix.SOCK_DGRAM, proto)
	isRaw := false
	if err != nil {
		fd, err = unix.Socket(domain, unix.SOCK_RAW, proto)
		if err != nil {
			return icmpProbeReply{}, errICMPUnavailable
		}
		isRaw = true
	}
	defer unix.Close(fd)

	if ttl > 0 && ttl <= 255 {
		if isV6 {
			_ = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, ttl)
		} else {
			_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl)
		}
	}
	tv := unix.NsecToTimeval(timeout.Nanoseconds())
	_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv)

	id := uint16(os.Getpid() & 0xFFFF)
	pkt := make([]byte, 16)
	if isV6 {
		pkt[0] = 128 // ICMPv6 Echo Request
	} else {
		pkt[0] = 8 // ICMPv4 Echo Request
	}
	binary.BigEndian.PutUint16(pkt[4:6], id)
	binary.BigEndian.PutUint16(pkt[6:8], uint16(seq))
	rand.Read(pkt[8:])
	if !isV6 {
		binary.BigEndian.PutUint16(pkt[2:4], icmpChecksum(pkt))
	}

	var dst unix.Sockaddr
	if isV6 {
		sa := &unix.SockaddrInet6{}
		copy(sa.Addr[:], ip.To16())
		dst = sa
	} else {
		sa := &unix.SockaddrInet4{}
		copy(sa.Addr[:], v4)
		dst = sa
	}

	start := time.Now()
	if err := unix.Sendto(fd, pkt, 0, dst); err != nil {
		return icmpProbeReply{Status: "timeout"}, err
	}

	buf := make([]byte, 1500)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		n, from, rerr := unix.Recvfrom(fd, buf, 0)
		if rerr != nil {
			return icmpProbeReply{Status: "timeout"}, nil
		}
		rtt := durMS(time.Since(start))
		peerIP := sockaddrIP(from)
		var respTTL int
		payload := buf[:n]
		if !isV6 && len(payload) >= 20 && payload[0]>>4 == 4 {
			ihl := int(payload[0]&0x0F) * 4
			respTTL = int(payload[8])
			if ihl < len(payload) {
				payload = payload[ihl:]
			}
		}
		if len(payload) < 8 {
			continue
		}
		typ := payload[0]
		if (!isV6 && typ == 0) || (isV6 && typ == 129) {
			rseq := int(binary.BigEndian.Uint16(payload[6:8]))
			if peerIP == ip.String() && rseq == int(uint16(seq)) && len(payload) >= 16 && bytes.Equal(payload[8:16], pkt[8:]) && (!isRaw || binary.BigEndian.Uint16(payload[4:6]) == id) {
				return icmpProbeReply{PeerIP: peerIP, RTTMS: rtt, TTL: respTTL, Status: "ok"}, nil
			}
		}
		if (!isV6 && typ == 11) || (isV6 && typ == 3) {
			return icmpProbeReply{PeerIP: peerIP, RTTMS: rtt, Status: "ttl_exceeded"}, nil
		}
	}
	return icmpProbeReply{Status: "timeout"}, nil
}

func sockaddrIP(sa unix.Sockaddr) string {
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		return net.IP(a.Addr[:]).String()
	case *unix.SockaddrInet6:
		return net.IP(a.Addr[:]).String()
	default:
		return ""
	}
}
