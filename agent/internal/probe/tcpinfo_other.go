//go:build !linux

package probe

import "net"

type tcpInfoResult struct {
	CwndBytes   int64
	Retransmits int64
	RTTMS       float64
	Meta        map[string]any
}

func readTCPInfo(_ *net.TCPConn) (tcpInfoResult, bool) {
	return tcpInfoResult{}, false
}
