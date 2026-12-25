package console

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	dnsToolTimeout    = 4 * time.Second
	dnsToolMaxTargets = 30
)

type dnsLookupResult struct {
	Query   string   `json:"query"`
	Type    string   `json:"type"`
	Records []string `json:"records,omitempty"`
	Error   string   `json:"error,omitempty"`
}

func runDNSLookup(ctx context.Context, targets []string, recordType string) []dnsLookupResult {
	rt := strings.ToUpper(strings.TrimSpace(recordType))
	if rt == "" {
		rt = "ALL"
	}
	seen := make(map[string]struct{}, len(targets))
	var clean []string
	for _, raw := range targets {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		clean = append(clean, s)
		if len(clean) >= dnsToolMaxTargets {
			break
		}
	}
	if len(clean) == 0 {
		return nil
	}

	out := make([]dnsLookupResult, len(clean))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for i, target := range clean {
		wg.Add(1)
		go func(idx int, q string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				out[idx] = dnsLookupResult{Query: q, Type: rt, Error: "dns lookup canceled"}
				return
			}
			dCtx, cancel := context.WithTimeout(ctx, dnsToolTimeout)
			defer cancel()
			out[idx] = queryOneDNS(dCtx, q, rt)
		}(i, target)
	}
	wg.Wait()
	return out
}

func queryOneDNS(ctx context.Context, q, rt string) dnsLookupResult {
	res := dnsLookupResult{Query: q, Type: rt}
	if _, err := netip.ParseAddr(q); err == nil {
		// Literal IP -> reverse DNS (PTR) lookup automatically.
		res.Type = "PTR"
		names, err := net.DefaultResolver.LookupAddr(ctx, q)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		res.Records = trimTrailingDots(names)
		return res
	}

	var recs []string
	var lastErr error
	add := func(vals []string, err error) {
		if err != nil {
			lastErr = err
			return
		}
		recs = append(recs, vals...)
	}

	switch rt {
	case "A":
		addrs, err := net.DefaultResolver.LookupIP(ctx, "ip4", q)
		var ips []string
		for _, a := range addrs {
			ips = append(ips, a.String())
		}
		add(ips, err)
	case "AAAA":
		addrs, err := net.DefaultResolver.LookupIP(ctx, "ip6", q)
		var ips []string
		for _, a := range addrs {
			ips = append(ips, a.String())
		}
		add(ips, err)
	case "CNAME":
		c, err := net.DefaultResolver.LookupCNAME(ctx, q)
		if err != nil {
			lastErr = err
		} else if c != "" {
			recs = append(recs, strings.TrimSuffix(c, "."))
		}
	case "TXT":
		txts, err := net.DefaultResolver.LookupTXT(ctx, q)
		add(txts, err)
	case "MX":
		mxs, err := net.DefaultResolver.LookupMX(ctx, q)
		var vals []string
		for _, m := range mxs {
			vals = append(vals, strings.TrimSuffix(m.Host, "."))
		}
		add(vals, err)
	case "NS":
		nss, err := net.DefaultResolver.LookupNS(ctx, q)
		var vals []string
		for _, n := range nss {
			vals = append(vals, strings.TrimSuffix(n.Host, "."))
		}
		add(vals, err)
	case "PTR":
		names, err := net.DefaultResolver.LookupAddr(ctx, q)
		add(trimTrailingDots(names), err)
	default: // "ALL": A + AAAA + CNAME
		res.Type = "ALL"
		if ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", q); err == nil {
			for _, a := range ips {
				recs = append(recs, "A:"+a.String())
			}
		} else {
			lastErr = err
		}
		if ips, err := net.DefaultResolver.LookupIP(ctx, "ip6", q); err == nil {
			for _, a := range ips {
				recs = append(recs, "AAAA:"+a.String())
			}
		} else if lastErr == nil {
			lastErr = err
		}
		if c, err := net.DefaultResolver.LookupCNAME(ctx, q); err == nil && c != "" {
			trimmed := strings.TrimSuffix(c, ".")
			if !strings.EqualFold(trimmed, strings.TrimSuffix(q, ".")) {
				recs = append(recs, "CNAME:"+trimmed)
			}
		}
	}

	if len(recs) == 0 && lastErr != nil {
		res.Error = lastErr.Error()
		return res
	}
	res.Records = recs
	return res
}

func trimTrailingDots(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if t := strings.TrimSuffix(strings.TrimSpace(v), "."); t != "" {
			out = append(out, t)
		}
	}
	return out
}
