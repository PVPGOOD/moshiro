//go:build linux

package probe

import (
	"net"
	"strings"

	"golang.org/x/sys/unix"
)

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

func linuxTCPStateName(s uint8) string {
	switch s {
	case 1:
		return "ESTABLISHED"
	case 2:
		return "SYN_SENT"
	case 3:
		return "SYN_RECV"
	case 4:
		return "FIN_WAIT1"
	case 5:
		return "FIN_WAIT2"
	case 6:
		return "TIME_WAIT"
	case 7:
		return "CLOSE"
	case 8:
		return "CLOSE_WAIT"
	case 9:
		return "LAST_ACK"
	case 10:
		return "LISTEN"
	case 11:
		return "CLOSING"
	default:
		return "UNKNOWN"
	}
}

func linuxCAStateName(s uint8) string {
	switch s {
	case 0:
		return "open"
	case 1:
		return "disorder"
	case 2:
		return "cwr"
	case 3:
		return "recovery"
	case 4:
		return "loss"
	default:
		return "unknown"
	}
}

func readTCPInfo(conn *net.TCPConn) (tcpInfoResult, bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return tcpInfoResult{}, false
	}
	var info *unix.TCPInfo
	var ccAlgo string
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		info, sockErr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		if cc, ccErr := unix.GetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION); ccErr == nil {
			ccAlgo = strings.TrimRight(cc, "\x00")
		}
	}); err != nil || sockErr != nil || info == nil {
		return tcpInfoResult{}, false
	}

	cwndBytes := int64(info.Snd_cwnd) * int64(info.Snd_mss)
	inFlightBytes := int64(info.Unacked) * int64(info.Snd_mss)
	rttMS := round3(float64(info.Rtt) / 1000.0)
	rttVarMS := round3(float64(info.Rttvar) / 1000.0)
	minRTTMS := round3(float64(info.Min_rtt) / 1000.0)
	deliveryMbps := round2(float64(info.Delivery_rate) * 8.0 / 1_000_000.0)
	pacingMbps := round2(float64(info.Pacing_rate) * 8.0 / 1_000_000.0)
	var lossRate float64
	if info.Segs_out > 0 {
		lossCount := info.Total_retrans
		if info.Lost > lossCount {
			lossCount = info.Lost
		}
		lossRate = round4(float64(lossCount) / float64(info.Segs_out))
	}

	tcpState := linuxTCPStateName(info.State)
	caState := linuxCAStateName(info.Ca_state)
	return tcpInfoResult{
		TCPState:         tcpState,
		CAState:          caState,
		CwndBytes:        cwndBytes,
		InFlightBytes:    inFlightBytes,
		PMTUBytes:        int(info.Pmtu),
		CongestionAlgo:   ccAlgo,
		DeliveryRateMbps: deliveryMbps,
		PacingRateMbps:   pacingMbps,
		LossRate:         lossRate,
		Retransmits:      int64(info.Total_retrans),
		RTTMS:            rttMS,
		MinRTTMS:         minRTTMS,
		Meta: map[string]any{
			"tcp_state":          tcpState,
			"ca_state":           caState,
			"rtt_ms":             rttMS,
			"min_rtt_ms":         minRTTMS,
			"rtt_var_ms":         rttVarMS,
			"snd_cwnd":           info.Snd_cwnd,
			"snd_mss":            info.Snd_mss,
			"rcv_mss":            info.Rcv_mss,
			"snd_ssthresh":       info.Snd_ssthresh,
			"cwnd_bytes":         cwndBytes,
			"in_flight_bytes":    inFlightBytes,
			"unacked":            info.Unacked,
			"sacked":             info.Sacked,
			"retrans":            info.Retrans,
			"total_retrans":      info.Total_retrans,
			"lost":               info.Lost,
			"reordering":         info.Reordering,
			"segs_out":           info.Segs_out,
			"segs_in":            info.Segs_in,
			"data_segs_out":      info.Data_segs_out,
			"bytes_acked":        info.Bytes_acked,
			"bytes_sent":         info.Bytes_sent,
			"bytes_received":     info.Bytes_received,
			"notsent_bytes":      info.Notsent_bytes,
			"delivered":          info.Delivered,
			"delivered_ce":       info.Delivered_ce,
			"delivery_rate_mbps": deliveryMbps,
			"pacing_rate_mbps":   pacingMbps,
			"busy_time_us":       info.Busy_time,
			"rwnd_limited_us":    info.Rwnd_limited,
			"sndbuf_limited_us":  info.Sndbuf_limited,
			"pmtu":               info.Pmtu,
			"congestion_algo":    ccAlgo,
		},
	}, true
}
