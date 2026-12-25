//go:build windows

package diag

import (
	"context"
	"net"
	"sync"
	"time"
)

// executeTrace probes TTL 1..maxHops concurrently in waves using Windows iphlpapi.dll
// (no Administrator privileges required) while recording ECMP multi-path replies.
func executeTrace(ctx context.Context, targetIP net.IP, protocol string, port, maxHops, queries int) (*TraceResult, error) {
	return executeTraceStream(ctx, targetIP, protocol, port, maxHops, queries, nil)
}

func executeTraceStream(ctx context.Context, targetIP net.IP, _ string, _ int, maxHops, queries int, onHop func(TraceHop)) (*TraceResult, error) {
	hops := make([]TraceHop, maxHops)
	reachedHop := 0
	var mu sync.Mutex

	// Probe in waves of 6 TTLs for speed without overwhelming intermediate routers.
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
					rep, err := sendICMPEcho(ctx, targetIP, curTTL*10+q, curTTL, 1200*time.Millisecond)
					if err != nil {
						continue
					}
					if rep.Status == "ok" || rep.Status == "ttl_exceeded" {
						samples = append(samples, hopSample{IP: rep.PeerIP, RTT: rep.RTTMS})
						if rep.Status == "ok" || rep.PeerIP == targetIP.String() {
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
		ProtocolUsed: "icmp",
		Reached:      reachedHop > 0,
		TotalHops:    len(hops),
		MaxHops:      maxHops,
		Hops:         hops,
	}, nil
}
