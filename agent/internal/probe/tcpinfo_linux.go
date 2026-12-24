//go:build linux

package probe

import (
	"net"

	"golang.org/x/sys/unix"
)

type tcpInfoResult struct {
	CwndBytes   int64
	Retransmits int64
	RTTMS       float64
	Meta        map[string]any
}

func readTCPInfo(conn *net.TCPConn) (tcpInfoResult, bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return tcpInfoResult{}, false
	}
	var info *unix.TCPInfo
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		info, sockErr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
	}); err != nil || sockErr != nil || info == nil {
		return tcpInfoResult{}, false
	}
	cwndBytes := int64(info.Snd_cwnd) * int64(info.Snd_mss)
	rttMS := round3(float64(info.Rtt) / 1000.0)
	rttVarMS := round3(float64(info.Rttvar) / 1000.0)
	return tcpInfoResult{
		CwndBytes:   cwndBytes,
		Retransmits: int64(info.Total_retrans),
		RTTMS:       rttMS,
		Meta: map[string]any{
			"rtt_ms":        rttMS,
			"rtt_var_ms":    rttVarMS,
			"snd_cwnd":      info.Snd_cwnd,
			"snd_mss":       info.Snd_mss,
			"cwnd_bytes":    cwndBytes,
			"total_retrans": info.Total_retrans,
			"lost":          info.Lost,
			"reordering":    info.Reordering,
			"pmtu":          info.Pmtu,
		},
	}, true
}
