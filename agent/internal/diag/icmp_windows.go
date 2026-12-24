//go:build windows

package diag

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIphlpapi        = windows.NewLazySystemDLL("iphlpapi.dll")
	procIcmpCreateFile = modIphlpapi.NewProc("IcmpCreateFile")
	procIcmpClose      = modIphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho   = modIphlpapi.NewProc("IcmpSendEcho")
	procIcmp6Create    = modIphlpapi.NewProc("Icmp6CreateFile")
	procIcmp6SendEcho2 = modIphlpapi.NewProc("Icmp6SendEcho2")
)

const (
	ipSuccess           = 0
	ipReqTimedOut       = 11010
	ipTTLExpiredTransit = 11013
	ipTTLExpiredReassem = 11014
)

type winIPOptionInfo struct {
	Ttl         uint8
	Tos         uint8
	Flags       uint8
	OptionsSize uint8
	OptionsData uintptr
}

type winICMPEchoReply struct {
	Address       uint32
	Status        uint32
	RoundTripTime uint32
	DataSize      uint16
	Reserved      uint16
	Data          uintptr
	Options       winIPOptionInfo
}

type winSockAddrIn6 struct {
	Family   uint16
	Port     uint16
	FlowInfo uint32
	Addr     [16]byte
	ScopeID  uint32
}

// sendICMPEcho uses Windows iphlpapi.dll (works without Administrator privileges)
// for both ICMP Ping (ttl==0) and TTL-limited Traceroute probes (ttl>0).
func sendICMPEcho(ctx context.Context, ip net.IP, seq int, ttl int, timeout time.Duration) (icmpProbeReply, error) {
	if ctx.Err() != nil {
		return icmpProbeReply{Status: "timeout"}, ctx.Err()
	}
	if v4 := ip.To4(); v4 != nil {
		return sendICMPEchoV4(v4, seq, ttl, timeout)
	}
	return sendICMPEchoV6(ip.To16(), seq, ttl, timeout)
}

func sendICMPEchoV4(v4 net.IP, seq int, ttl int, timeout time.Duration) (icmpProbeReply, error) {
	h, _, err := procIcmpCreateFile.Call()
	if h == 0 || h == uintptr(syscall.InvalidHandle) {
		return icmpProbeReply{}, fmt.Errorf("%w: %v", errICMPUnavailable, err)
	}
	defer procIcmpClose.Call(h)

	payload := []byte(fmt.Sprintf("moshiro-ping-%04d", seq))
	var optPtr uintptr
	var opt winIPOptionInfo
	if ttl > 0 && ttl <= 255 {
		opt.Ttl = uint8(ttl)
		optPtr = uintptr(unsafe.Pointer(&opt))
	}

	replyBuf := make([]byte, unsafe.Sizeof(winICMPEchoReply{})+uintptr(len(payload))+128)
	timeoutMS := uint32(timeout.Milliseconds())
	if timeoutMS < 200 {
		timeoutMS = 200
	}
	destAddr := binary.LittleEndian.Uint32(v4)

	start := time.Now()
	ret, _, _ := procIcmpSendEcho.Call(
		h,
		uintptr(destAddr),
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
		optPtr,
		uintptr(unsafe.Pointer(&replyBuf[0])),
		uintptr(len(replyBuf)),
		uintptr(timeoutMS),
	)
	elapsed := durMS(time.Since(start))
	if ret == 0 {
		return icmpProbeReply{Status: "timeout"}, nil
	}

	rep := (*winICMPEchoReply)(unsafe.Pointer(&replyBuf[0]))
	var addrBytes [4]byte
	binary.LittleEndian.PutUint32(addrBytes[:], rep.Address)
	peerIP := net.IPv4(addrBytes[0], addrBytes[1], addrBytes[2], addrBytes[3]).String()
	rtt := float64(rep.RoundTripTime)
	if rtt == 0 || elapsed < rtt+2 {
		rtt = elapsed
	}
	switch rep.Status {
	case ipSuccess:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), TTL: int(rep.Options.Ttl), Status: "ok"}, nil
	case ipTTLExpiredTransit, ipTTLExpiredReassem:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), Status: "ttl_exceeded"}, nil
	default:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), Status: "timeout"}, nil
	}
}

func sendICMPEchoV6(v6 net.IP, seq int, ttl int, timeout time.Duration) (icmpProbeReply, error) {
	if len(v6) != 16 {
		return icmpProbeReply{}, errICMPUnavailable
	}
	h, _, err := procIcmp6Create.Call()
	if h == 0 || h == uintptr(syscall.InvalidHandle) {
		return icmpProbeReply{}, fmt.Errorf("%w: %v", errICMPUnavailable, err)
	}
	defer procIcmpClose.Call(h)

	src := winSockAddrIn6{Family: windows.AF_INET6}
	dst := winSockAddrIn6{Family: windows.AF_INET6}
	copy(dst.Addr[:], v6)

	payload := []byte(fmt.Sprintf("moshiro-ping-%04d", seq))
	var optPtr uintptr
	var opt winIPOptionInfo
	if ttl > 0 && ttl <= 255 {
		opt.Ttl = uint8(ttl)
		optPtr = uintptr(unsafe.Pointer(&opt))
	}

	replyBuf := make([]byte, 512)
	timeoutMS := uint32(timeout.Milliseconds())
	if timeoutMS < 200 {
		timeoutMS = 200
	}

	start := time.Now()
	ret, _, _ := procIcmp6SendEcho2.Call(
		h,
		0, 0, 0,
		uintptr(unsafe.Pointer(&src)),
		uintptr(unsafe.Pointer(&dst)),
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
		optPtr,
		uintptr(unsafe.Pointer(&replyBuf[0])),
		uintptr(len(replyBuf)),
		uintptr(timeoutMS),
	)
	elapsed := durMS(time.Since(start))
	if ret == 0 || len(replyBuf) < 36 {
		return icmpProbeReply{Status: "timeout"}, nil
	}
	// ICMPV6_ECHO_REPLY_LH: Port(2), FlowInfo(4), Addr(16), ScopeID(4) [+2 pad], Status(4)@28, RTT(4)@32
	peerIP := net.IP(replyBuf[6:22]).String()
	status := binary.LittleEndian.Uint32(replyBuf[28:32])
	rtt := float64(binary.LittleEndian.Uint32(replyBuf[32:36]))
	if rtt == 0 || elapsed < rtt+2 {
		rtt = elapsed
	}
	switch status {
	case ipSuccess:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), Status: "ok"}, nil
	case ipTTLExpiredTransit, ipTTLExpiredReassem:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), Status: "ttl_exceeded"}, nil
	default:
		return icmpProbeReply{PeerIP: peerIP, RTTMS: round3(rtt), Status: "timeout"}, nil
	}
}
