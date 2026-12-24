//go:build !linux

package probe

import "net"

type tcpInfoResult struct {
	TCPState         string
	CAState          string
	CwndBytes        int64
	InFlightBytes    int64
	PMTUBytes        int
	CongestionAlgo   string
	DeliveryRateMbps float64
	PacingRateMbps   float64
	LossRate         float64
	Retransmits      int64
	RTTMS            float64
	MinRTTMS         float64
	Meta             map[string]any
}

func readTCPInfo(_ *net.TCPConn) (tcpInfoResult, bool) {
	return tcpInfoResult{}, false
}
