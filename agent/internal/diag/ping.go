package diag

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

var errICMPUnavailable = errors.New("icmp unavailable")

type icmpProbeReply struct {
	PeerIP string
	RTTMS  float64
	TTL    int
	Status string // ok / ttl_exceeded / timeout
}

func runPing(ctx context.Context, req Request, res Result) Result {
	return runPingStream(ctx, req, res, nil)
}

func runPingStream(ctx context.Context, req Request, res Result, emit func(Event)) Result {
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
	count := req.Count
	if count <= 0 {
		count = 8
	}
	if count > 30 {
		count = 30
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

	mode := strings.ToLower(strings.TrimSpace(req.Protocol))
	if mode == "" || mode == "auto" {
		mode = "icmp"
	}

	pr := &PingResult{Sent: count}
	var samples []float64
	var lastTTL int

	if mode == "icmp" {
		pr.ModeUsed = "icmp"
		fallbackTCP := false
		for i := 0; i < count && ctx.Err() == nil; i++ {
			reply, perr := sendICMPEcho(ctx, ip, i+1, 0, 1500*time.Millisecond)
			if errors.Is(perr, errICMPUnavailable) {
				fallbackTCP = true
				break
			}
			if perr == nil && reply.Status == "ok" {
				samples = append(samples, reply.RTTMS)
				if reply.TTL > 0 {
					lastTTL = reply.TTL
				}
				if emit != nil {
					emit(Event{Stage: "ping", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Ping: &PingSample{Seq: i + 1, OK: true, RTTMS: reply.RTTMS, TTL: reply.TTL, Mode: "icmp"}})
				}
			} else if emit != nil {
				emit(Event{Stage: "ping", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Ping: &PingSample{Seq: i + 1, OK: false, Mode: "icmp"}})
			}
			if i+1 < count {
				select {
				case <-ctx.Done():
				case <-time.After(150 * time.Millisecond):
				}
			}
		}
		if fallbackTCP {
			mode = "tcp"
		}
	}

	if mode == "tcp" {
		pr.ModeUsed = "tcp"
		if port <= 0 {
			port = 443
		}
		tcpNet := "tcp4"
		if fam == "ipv6" {
			tcpNet = "tcp6"
		}
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		dialer := net.Dialer{Timeout: 2 * time.Second}
		for i := 0; i < count && ctx.Err() == nil; i++ {
			start := time.Now()
			c, derr := dialer.DialContext(ctx, tcpNet, addr)
			if derr == nil {
				rtt := durMS(time.Since(start))
				samples = append(samples, rtt)
				_ = c.Close()
				if emit != nil {
					emit(Event{Stage: "ping", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Ping: &PingSample{Seq: i + 1, OK: true, RTTMS: rtt, Mode: "tcp"}})
				}
			} else if emit != nil {
				emit(Event{Stage: "ping", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Ping: &PingSample{Seq: i + 1, OK: false, Mode: "tcp"}})
			}
			if i+1 < count {
				select {
				case <-ctx.Done():
				case <-time.After(120 * time.Millisecond):
				}
			}
		}
	}

	pr.Received = len(samples)
	pr.TTL = lastTTL
	pr.SamplesMS = samples
	if pr.Sent > 0 {
		pr.LossRate = round4(float64(pr.Sent-pr.Received) / float64(pr.Sent))
	}
	if len(samples) > 0 {
		pr.MinMS, pr.AvgMS, pr.P50MS, pr.P95MS, pr.P99MS, pr.MaxMS, pr.StdDevMS, pr.JitterMS = calcRTTStats(samples)
		res.Success = true
		res.ErrorKind = "ok"
		res.LatencyMS = pr.AvgMS
	} else {
		res.Success = false
		res.ErrorKind = "timeout"
		res.Error = fmt.Sprintf("100%% packet loss (%s)", pr.ModeUsed)
	}
	res.TotalMS = durMS(time.Since(totalStart))
	res.Ping = pr
	return res
}
