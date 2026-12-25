package diag

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

type hopSample struct {
	IP  string
	RTT float64
}

func runTrace(ctx context.Context, req Request, res Result) Result {
	return runTraceStream(ctx, req, res, nil)
}

func runTraceStream(ctx context.Context, req Request, res Result, emit func(Event)) Result {
	totalStart := time.Now()
	target := strings.TrimSpace(req.Target)
	if target == "" {
		res.ErrorKind = "invalid_request"
		res.Error = "target is required"
		return res
	}
	host := target
	port := req.Port
	if h, p, err := net.SplitHostPort(target); err == nil && h != "" {
		host = h
		if port <= 0 && p != "" {
			_, _ = fmt.Sscanf(p, "%d", &port)
		}
	}
	if port <= 0 {
		port = 443
	}
	proto := strings.ToLower(strings.TrimSpace(req.Protocol))
	switch proto {
	case "icmp", "udp", "tcp":
	default:
		proto = "auto"
	}
	maxHops := req.MaxHops
	if maxHops <= 0 {
		maxHops = 24
	}
	if maxHops > 32 {
		maxHops = 32
	}
	queries := req.Queries
	if queries <= 0 {
		queries = 3
	}
	if queries > 5 {
		queries = 5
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
	if emit != nil {
		emit(Event{Stage: "start", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Message: "已解析目标，开始逐跳追踪"})
	}

	var onHop func(TraceHop)
	if emit != nil {
		onHop = func(h TraceHop) {
			hc := h
			emit(Event{Stage: "hop", TargetIP: res.TargetIP, IPFamily: res.IPFamily, Hop: &hc})
		}
	}
	trRes, err := executeTraceStream(ctx, ip, proto, port, maxHops, queries, onHop)
	if err != nil {
		res.ErrorKind = classifyErr(err)
		res.Error = err.Error()
		res.TotalMS = durMS(time.Since(totalStart))
		return res
	}

	// Trim trailing timeout-only hops beyond the last responding hop (keep at most 2 if not reached).
	lastResp := -1
	for i, h := range trRes.Hops {
		if h.IP != "" {
			lastResp = i
		}
	}
	if trRes.Reached && lastResp >= 0 {
		trRes.Hops = trRes.Hops[:lastResp+1]
	} else if lastResp >= 0 && lastResp+3 < len(trRes.Hops) {
		trRes.Hops = trRes.Hops[:lastResp+3]
	}
	trRes.TotalHops = len(trRes.Hops)

	// Concurrently enrich all unique responding hop & ECMP peer IPs with rDNS + ASN + Carrier + Country + Org.
	enrichTraceHops(ctx, trRes.Hops)
	trRes.ASPath, trRes.RouteSummary = buildTraceSummary(trRes)

	res.Success = trRes.Reached || lastResp >= 0
	if res.Success {
		res.ErrorKind = "ok"
	} else {
		res.ErrorKind = "timeout"
		res.Error = "no hops responded"
	}
	if lastResp >= 0 && lastResp < len(trRes.Hops) {
		res.LatencyMS = trRes.Hops[lastResp].AvgMS
	}
	res.TotalMS = durMS(time.Since(totalStart))
	res.Trace = trRes
	return res
}

func enrichTraceHops(ctx context.Context, hops []TraceHop) {
	unique := make(map[string]struct{})
	for _, h := range hops {
		if h.IP != "" {
			unique[h.IP] = struct{}{}
		}
		for _, p := range h.Peers {
			if p.IP != "" {
				unique[p.IP] = struct{}{}
			}
		}
	}
	results := make(map[string]ipMeta, len(unique))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for ip := range unique {
		ipAddr := ip
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			meta := enrichIP(ctx, ipAddr)
			mu.Lock()
			results[ipAddr] = meta
			mu.Unlock()
		}()
	}
	wg.Wait()

	for i := range hops {
		if hops[i].IP != "" {
			if m, ok := results[hops[i].IP]; ok {
				hops[i].RDNS = m.RDNS
				hops[i].ASN = m.ASN
				hops[i].Org = m.Org
				hops[i].Carrier = m.Carrier
				hops[i].Country = m.Country
				hops[i].Prefix = m.Prefix
			}
		}
		for j := range hops[i].Peers {
			if m, ok := results[hops[i].Peers[j].IP]; ok {
				hops[i].Peers[j].RDNS = m.RDNS
				hops[i].Peers[j].ASN = m.ASN
				hops[i].Peers[j].Org = m.Org
				hops[i].Peers[j].Carrier = m.Carrier
				hops[i].Peers[j].Country = m.Country
				hops[i].Peers[j].Prefix = m.Prefix
			}
		}
	}
}

func buildTraceSummary(tr *TraceResult) (asPath []string, summary string) {
	var parts []string
	var lastASN string
	for _, h := range tr.Hops {
		if h.ASN == "" {
			continue
		}
		if h.ASN == lastASN {
			continue
		}
		lastASN = h.ASN
		asPath = append(asPath, h.ASN)
		if h.Carrier != "" {
			parts = append(parts, fmt.Sprintf("%s(%s)", h.ASN, h.Carrier))
		} else if h.Country != "" {
			parts = append(parts, fmt.Sprintf("%s[%s]", h.ASN, h.Country))
		} else {
			parts = append(parts, h.ASN)
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Sprintf("%d 跳 (%s)", tr.TotalHops, strings.ToUpper(tr.ProtocolUsed))
	}
	return asPath, fmt.Sprintf("%d 跳 · %s", tr.TotalHops, strings.Join(parts, " → "))
}

// finalizeHopMulti builds a TraceHop from multiple probe replies while preserving ECMP branch IPs.
func finalizeHopMulti(hopNum int, queries int, samples []hopSample) TraceHop {
	if len(samples) == 0 {
		return TraceHop{
			Hop:      hopNum,
			Timeout:  true,
			LossRate: 1,
		}
	}
	var order []string
	byIP := make(map[string][]float64)
	allRTTs := make([]float64, 0, len(samples))
	for _, s := range samples {
		allRTTs = append(allRTTs, s.RTT)
		if s.IP == "" {
			continue
		}
		if _, ok := byIP[s.IP]; !ok {
			order = append(order, s.IP)
		}
		byIP[s.IP] = append(byIP[s.IP], s.RTT)
	}
	// Primary IP is the one with the most replies (first seen on tie).
	primaryIP := ""
	bestCount := -1
	for _, ip := range order {
		if len(byIP[ip]) > bestCount {
			bestCount = len(byIP[ip])
			primaryIP = ip
		}
	}
	minV, avgV, _, _, _, maxV, _, _ := calcRTTStats(allRTTs)
	h := TraceHop{
		Hop:      hopNum,
		IP:       primaryIP,
		RTTsMS:   allRTTs,
		MinMS:    minV,
		AvgMS:    avgV,
		MaxMS:    maxV,
		LossRate: round4(float64(queries-len(samples)) / float64(queries)),
	}
	if h.LossRate < 0 {
		h.LossRate = 0
	}
	if len(order) > 1 {
		peers := make([]TraceHopPeer, 0, len(order))
		for _, ip := range order {
			rtts := byIP[ip]
			_, pAvg, _, _, _, _, _, _ := calcRTTStats(rtts)
			peers = append(peers, TraceHopPeer{
				IP:     ip,
				RTTsMS: rtts,
				AvgMS:  pAvg,
			})
		}
		h.Peers = peers
	}
	return h
}
