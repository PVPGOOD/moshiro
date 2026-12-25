package asn

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	ripeStatWhoisPrefix  = "https://stat.ripe.net/data/whois/data.json?resource="
	ripeStatTimeout      = 6 * time.Second
	ripeStatBatchTimeout = 9 * time.Second
	ripeStatHitTTL       = 24 * time.Hour
	ripeStatMissTTL      = 6 * time.Hour
	ripeStatCacheLimit   = 10_000
	ripeStatWorkers      = 6
)

type ripeStatInfo struct {
	ASN        string
	Org        string
	NetName    string
	Descr      string
	IsBackbone bool
}

type ripeStatCacheEntry struct {
	info      ripeStatInfo
	ok        bool
	expiresAt time.Time
}

type ripeStatWhoisResp struct {
	Data struct {
		Records    [][]ripeStatKV `json:"records"`
		IRRRecords [][]ripeStatKV `json:"irr_records"`
	} `json:"data"`
}

type ripeStatKV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func normalizeASN(raw string) string {
	s := strings.TrimSpace(strings.ToUpper(raw))
	s = strings.TrimPrefix(s, "AS")
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return ""
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return ""
		}
	}
	return "AS" + s
}

func detectBackbone(netname, descr string) bool {
	hay := strings.ToLower(netname + " " + descr)
	for _, kw := range []string{
		"backbone",
		"cn2-bb",
		"chinanet-bb",
		"us-pop",
		"eu-pop",
		"ap-pop",
		"hk-pop",
		"jp-pop",
		"sg-pop",
		"pop in ",
		"cmi-int",
	} {
		if strings.Contains(hay, kw) {
			return true
		}
	}
	return false
}

func parseRIPEStatWhois(r io.Reader) (ripeStatInfo, bool) {
	var resp ripeStatWhoisResp
	if err := json.NewDecoder(io.LimitReader(r, 512<<10)).Decode(&resp); err != nil {
		return ripeStatInfo{}, false
	}
	var info ripeStatInfo
	bestBits := -1
	var bestIRRDescr string

	for _, rec := range resp.Data.IRRRecords {
		var origin, descr string
		bits := 0
		for _, kv := range rec {
			switch strings.ToLower(kv.Key) {
			case "origin":
				if origin == "" {
					origin = normalizeASN(kv.Value)
				}
			case "route", "route6":
				if p, err := netip.ParsePrefix(strings.TrimSpace(kv.Value)); err == nil {
					bits = p.Bits()
				}
			case "descr":
				if descr == "" {
					descr = strings.TrimSpace(kv.Value)
				}
			}
		}
		if origin != "" && bits > bestBits {
			bestBits = bits
			info.ASN = origin
			bestIRRDescr = descr
		}
	}

	if len(resp.Data.Records) > 0 {
		for _, kv := range resp.Data.Records[0] {
			switch strings.ToLower(kv.Key) {
			case "netname":
				if info.NetName == "" {
					info.NetName = strings.TrimSpace(kv.Value)
				}
			case "descr":
				if info.Descr == "" {
					info.Descr = strings.TrimSpace(kv.Value)
				}
			}
		}
	}

	switch {
	case info.NetName != "" && info.Descr != "":
		info.Org = info.NetName + " - " + info.Descr
	case info.Descr != "":
		info.Org = info.Descr
	case bestIRRDescr != "":
		info.Org = bestIRRDescr
	case info.NetName != "":
		info.Org = info.NetName
	}
	info.IsBackbone = detectBackbone(info.NetName, info.Descr+" "+bestIRRDescr)
	if info.ASN == "" && info.Org == "" {
		return ripeStatInfo{}, false
	}
	return info, true
}

func (d *DB) lookupRIPEStat(ctx context.Context, rawIP string) (ripeStatInfo, bool) {
	if d == nil || d.ripeStatAPI == "" {
		return ripeStatInfo{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return ripeStatInfo{}, false
	}
	addr = addr.Unmap()
	if isNonGlobalAddr(addr) {
		return ripeStatInfo{}, false
	}
	now := time.Now()
	d.mu.RLock()
	if entry, found := d.ripeStatCache[addr]; found && now.Before(entry.expiresAt) {
		d.mu.RUnlock()
		return entry.info, entry.ok
	}
	d.mu.RUnlock()

	var resp *http.Response
	var cancelReq context.CancelFunc
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return ripeStatInfo{}, false
		}
		reqCtx, cancel := context.WithTimeout(ctx, ripeStatTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, d.ripeStatAPI+addr.String(), nil)
		if err != nil {
			cancel()
			return ripeStatInfo{}, false
		}
		req.Header.Set("User-Agent", defaultHTTPUserAgent)
		r, err := d.client.Do(req)
		if err == nil && r.StatusCode < http.StatusInternalServerError && r.StatusCode != http.StatusTooManyRequests {
			resp = r
			cancelReq = cancel
			break
		}
		if r != nil {
			r.Body.Close()
		}
		cancel()
	}
	if resp == nil {
		return ripeStatInfo{}, false
	}
	defer cancelReq()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		d.storeRIPEStatCache(addr, ripeStatInfo{}, false, now.Add(ripeStatMissTTL))
		return ripeStatInfo{}, false
	}
	info, ok := parseRIPEStatWhois(resp.Body)
	ttl := ripeStatHitTTL
	if !ok {
		ttl = ripeStatMissTTL
	}
	d.storeRIPEStatCache(addr, info, ok, now.Add(ttl))
	return info, ok
}

func (d *DB) storeRIPEStatCache(addr netip.Addr, info ripeStatInfo, ok bool, expiresAt time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ripeStatCache == nil {
		d.ripeStatCache = make(map[netip.Addr]ripeStatCacheEntry)
	}
	if len(d.ripeStatCache) >= ripeStatCacheLimit {
		d.ripeStatCache = make(map[netip.Addr]ripeStatCacheEntry)
	}
	d.ripeStatCache[addr] = ripeStatCacheEntry{info: info, ok: ok, expiresAt: expiresAt}
}

func (d *DB) getCachedRIPEStat(rawIP string) (ripeStatInfo, bool) {
	if d == nil {
		return ripeStatInfo{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return ripeStatInfo{}, false
	}
	addr = addr.Unmap()
	d.mu.RLock()
	entry, found := d.ripeStatCache[addr]
	d.mu.RUnlock()
	if found && time.Now().Before(entry.expiresAt) {
		return entry.info, entry.ok
	}
	return ripeStatInfo{}, false
}

func (d *DB) prefetchRIPEStat(ips []string) {
	if d == nil || d.ripeStatAPI == "" || len(ips) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), ripeStatBatchTimeout)
	defer cancel()
	seen := make(map[string]struct{}, len(ips))
	var pending []string
	for _, ip := range ips {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			continue
		}
		if _, dup := seen[ip]; dup {
			continue
		}
		seen[ip] = struct{}{}
		addr, err := netip.ParseAddr(ip)
		if err != nil || isNonGlobalAddr(addr.Unmap()) {
			continue
		}
		// Query RIPEstat when ASN is missing from ip2asn OR region is missing from RIPE IPmap
		// (so upstream netname/descr can identify backbone/overseas PoPs without hardcoded CIDRs).
		_, hasASN := d.Lookup(ip)
		_, hasIPMap := d.LookupRegion(ip)
		if hasASN && hasIPMap {
			continue
		}
		pending = append(pending, ip)
	}
	if len(pending) == 0 {
		return
	}
	sem := make(chan struct{}, ripeStatWorkers)
	var wg sync.WaitGroup
	for _, ip := range pending {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			_, _ = d.lookupRIPEStat(ctx, target)
		}(ip)
	}
	wg.Wait()
}
