package asn

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	maxLookupTargets = 50
	dnsLookupTimeout = 3 * time.Second
)

// LookupResult holds unified DNS + ASN + geolocation info for a single IP or resolved domain entry.
type LookupResult struct {
	Query            string   `json:"query"`
	ResolvedFrom     string   `json:"resolved_from,omitempty"`
	IP               string   `json:"ip,omitempty"`
	Private          bool     `json:"private,omitempty"`
	ASN              string   `json:"asn,omitempty"`
	ASNClass         string   `json:"asn_class,omitempty"`
	Carrier          string   `json:"carrier,omitempty"`
	NetName          string   `json:"netname,omitempty"`
	Org              string   `json:"org,omitempty"`
	Country          string   `json:"country,omitempty"`
	Province         string   `json:"province,omitempty"`
	City             string   `json:"city,omitempty"`
	RegionLabel      string   `json:"region_label,omitempty"`
	AccuracyRadiusKM int      `json:"accuracy_radius_km,omitempty"`
	RegionAlt        string   `json:"region_alt,omitempty"`
	NetworkFlags     []string `json:"network_flags,omitempty"`
	ASNSource        string   `json:"asn_source,omitempty"`
	RegionSource     string   `json:"region_source,omitempty"`
	Error            string   `json:"error,omitempty"`
}

// LookupTargets resolves domains via DNS first, then concurrently enriches all IPs using upstream sources.
func (d *DB) LookupTargets(ctx context.Context, rawTargets []string) []LookupResult {
	seen := make(map[string]struct{}, min(len(rawTargets), maxLookupTargets))
	var targets []string
	for _, t := range rawTargets {
		s := strings.TrimSpace(t)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		targets = append(targets, s)
		if len(targets) >= maxLookupTargets {
			break
		}
	}
	if len(targets) == 0 {
		return nil
	}

	type resolvedItem struct {
		query  string
		domain string
		ip     string
		err    string
	}
	var mu sync.Mutex
	var resolved []resolvedItem
	var publicIPs []string
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for _, target := range targets {
		if addr, err := netip.ParseAddr(target); err == nil {
			ip := addr.Unmap().String()
			mu.Lock()
			resolved = append(resolved, resolvedItem{query: target, ip: ip})
			if !isNonGlobalAddr(addr.Unmap()) {
				publicIPs = append(publicIPs, ip)
			}
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				resolved = append(resolved, resolvedItem{query: host, domain: host, err: "dns lookup canceled"})
				mu.Unlock()
				return
			}
			dCtx, cancel := context.WithTimeout(ctx, dnsLookupTimeout)
			defer cancel()
			addrs, err := net.DefaultResolver.LookupIPAddr(dCtx, host)
			mu.Lock()
			defer mu.Unlock()
			if err != nil || len(addrs) == 0 {
				msg := "dns resolution returned no addresses"
				if err != nil {
					msg = err.Error()
				}
				resolved = append(resolved, resolvedItem{query: host, domain: host, err: msg})
				return
			}
			seenIP := make(map[string]struct{}, len(addrs))
			for _, a := range addrs {
				parsed, ok := netip.AddrFromSlice(a.IP)
				if !ok {
					continue
				}
				parsed = parsed.Unmap()
				ip := parsed.String()
				if _, dup := seenIP[ip]; dup {
					continue
				}
				seenIP[ip] = struct{}{}
				resolved = append(resolved, resolvedItem{query: host, domain: host, ip: ip})
				if !isNonGlobalAddr(parsed) {
					publicIPs = append(publicIPs, ip)
				}
			}
		}(target)
	}
	wg.Wait()

	if len(publicIPs) > 0 && d != nil {
		var pwg sync.WaitGroup
		pwg.Add(2)
		go func() { defer pwg.Done(); d.prefetchOnlineRegions(publicIPs) }()
		go func() { defer pwg.Done(); d.prefetchRIPEStat(publicIPs) }()
		pwg.Wait()
	}

	out := make([]LookupResult, 0, len(resolved))
	for _, item := range resolved {
		if item.err != "" {
			out = append(out, LookupResult{Query: item.query, ResolvedFrom: item.domain, Error: item.err})
			continue
		}
		addr, err := netip.ParseAddr(item.ip)
		if err != nil {
			out = append(out, LookupResult{Query: item.query, ResolvedFrom: item.domain, IP: item.ip, Error: "invalid ip"})
			continue
		}
		if isNonGlobalAddr(addr.Unmap()) {
			out = append(out, LookupResult{Query: item.query, ResolvedFrom: item.domain, IP: item.ip, Private: true})
			continue
		}
		m := map[string]any{"ip": item.ip}
		d.enrichHopMap(m)
		str := func(k string) string { v, _ := m[k].(string); return v }
		intVal := func(k string) int { v, _ := m[k].(int); return v }
		strSlice := func(k string) []string { v, _ := m[k].([]string); return v }
		out = append(out, LookupResult{
			Query:            item.query,
			ResolvedFrom:     item.domain,
			IP:               item.ip,
			ASN:              str("asn"),
			ASNClass:         str("asn_class"),
			Carrier:          str("carrier"),
			NetName:          str("netname"),
			Org:              str("org"),
			Country:          str("country"),
			Province:         str("province"),
			City:             str("city"),
			RegionLabel:      str("region_label"),
			AccuracyRadiusKM: intVal("accuracy_radius_km"),
			RegionAlt:        str("region_alt"),
			NetworkFlags:     strSlice("network_flags"),
			ASNSource:        str("asn_source"),
			RegionSource:     str("region_source"),
		})
	}
	return out
}
