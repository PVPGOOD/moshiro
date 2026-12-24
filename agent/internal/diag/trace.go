package diag

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

func runTrace(ctx context.Context, req Request, res Result) Result {
	totalStart := time.Now()
	target := strings.TrimSpace(req.Target)
	if target == "" {
		res.ErrorKind = "invalid_request"
		res.Error = "target is required"
		return res
	}
	host := target
	if h, _, err := net.SplitHostPort(target); err == nil && h != "" {
		host = h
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

	trRes, err := executeTrace(ctx, ip, maxHops, queries)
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

	// Concurrently enrich unique responding hop IPs with rDNS + ASN + Country + Org.
	enrichTraceHops(ctx, trRes.Hops)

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
		if hops[i].IP == "" {
			continue
		}
		if m, ok := results[hops[i].IP]; ok {
			hops[i].RDNS = m.RDNS
			hops[i].ASN = m.ASN
			hops[i].Org = m.Org
			hops[i].Country = m.Country
			hops[i].Prefix = m.Prefix
		}
	}
}

func finalizeHop(hopNum int, queries int, ip string, rtts []float64) TraceHop {
	h := TraceHop{
		Hop:    hopNum,
		IP:     ip,
		RTTsMS: rtts,
	}
	if len(rtts) == 0 {
		h.Timeout = true
		h.LossRate = 1
		return h
	}
	minV, avgV, _, _, _, maxV, _, _ := calcRTTStats(rtts)
	h.MinMS = minV
	h.AvgMS = avgV
	h.MaxMS = maxV
	h.LossRate = round4(float64(queries-len(rtts)) / float64(queries))
	return h
}
