package diag

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

type ipMeta struct {
	RDNS     string
	ASN      string
	Org      string
	Carrier  string
	Country  string
	Prefix   string
	cachedAt time.Time
}

const ipMetaTTL = 24 * time.Hour

var (
	ipMetaMu    sync.RWMutex
	ipMetaCache = make(map[string]ipMeta)
)

// knownCarriers maps well-known backbone & cloud ASNs to concise route labels.
var knownCarriers = map[string]string{
	"AS4134":   "中国电信 163",
	"AS4809":   "中国电信 CN2",
	"AS4812":   "上海电信",
	"AS4837":   "中国联通 4837",
	"AS9929":   "中国联通 9929",
	"AS10099":  "中国联通国际 CUG",
	"AS9808":   "中国移动",
	"AS58453":  "中国移动 CMI",
	"AS58807":  "中国移动 CMIN2",
	"AS4538":   "教育网 CERNET",
	"AS7497":   "科技网 CSTNET",
	"AS2914":   "NTT",
	"AS2497":   "IIJ",
	"AS2516":   "KDDI",
	"AS17676":  "SoftBank",
	"AS4766":   "KT",
	"AS9318":   "SK Broadband",
	"AS3462":   "HiNet",
	"AS4637":   "Telstra",
	"AS7473":   "Singtel",
	"AS3491":   "PCCW",
	"AS1299":   "Arelion",
	"AS174":    "Cogent",
	"AS3356":   "Lumen",
	"AS3257":   "GTT",
	"AS6939":   "Hurricane Electric",
	"AS6453":   "TATA",
	"AS13335":  "Cloudflare",
	"AS15169":  "Google",
	"AS16509":  "Amazon AWS",
	"AS8075":   "Microsoft",
	"AS20940":  "Akamai",
	"AS54113":  "Fastly",
	"AS31898":  "Oracle Cloud",
	"AS45102":  "Alibaba Cloud",
	"AS132203": "Tencent Cloud",
}

func detectCarrier(asn string, ip net.IP, org string) string {
	// 59.43.0.0/16 is China Telecom CN2 backbone even when Cymru reports AS4809 or omits ASN.
	if v4 := ip.To4(); v4 != nil && v4[0] == 59 && v4[1] == 43 {
		return "中国电信 CN2"
	}
	if asn != "" {
		if label, ok := knownCarriers[strings.ToUpper(asn)]; ok {
			return label
		}
	}
	lowerOrg := strings.ToLower(org)
	switch {
	case strings.Contains(lowerOrg, "cn2"):
		return "中国电信 CN2"
	case strings.Contains(lowerOrg, "chinanet"):
		return "中国电信 163"
	case strings.Contains(lowerOrg, "china169"):
		return "中国联通 4837"
	case strings.Contains(lowerOrg, "cmi") || strings.Contains(lowerOrg, "china mobile international"):
		return "中国移动 CMI"
	case strings.Contains(lowerOrg, "cloudflare"):
		return "Cloudflare"
	}
	return ""
}

func classifySpecialIP(ip net.IP) (org string, ok bool) {
	if ip == nil {
		return "", false
	}
	if ip.IsLoopback() {
		return "Loopback", true
	}
	if ip.IsPrivate() {
		return "RFC1918 Private", true
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return "Link-Local", true
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 CGNAT (RFC 6598)
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return "CGNAT (RFC6598)", true
		}
	}
	return "", false
}

func reverseIPForCymru(ip net.IP) (string, bool) {
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com", v4[3], v4[2], v4[1], v4[0]), true
	}
	v6 := ip.To16()
	if v6 == nil {
		return "", false
	}
	var nibbles []string
	for i := len(v6) - 1; i >= 0; i-- {
		nibbles = append(nibbles, fmt.Sprintf("%x", v6[i]&0x0F))
		nibbles = append(nibbles, fmt.Sprintf("%x", v6[i]>>4))
	}
	return strings.Join(nibbles, ".") + ".origin6.asn.cymru.com", true
}

func enrichIP(ctx context.Context, rawIP string) ipMeta {
	ip := net.ParseIP(strings.TrimSpace(rawIP))
	if ip == nil {
		return ipMeta{}
	}
	key := ip.String()
	ipMetaMu.RLock()
	if cached, ok := ipMetaCache[key]; ok && time.Since(cached.cachedAt) < ipMetaTTL {
		ipMetaMu.RUnlock()
		return cached
	}
	ipMetaMu.RUnlock()

	var m ipMeta
	if special, ok := classifySpecialIP(ip); ok {
		m.Org = special
		cacheIPMeta(key, m)
		return m
	}

	var wg sync.WaitGroup
	// 1. Reverse DNS
	wg.Add(1)
	go func() {
		defer wg.Done()
		lctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
		defer cancel()
		if names, err := net.DefaultResolver.LookupAddr(lctx, key); err == nil && len(names) > 0 {
			m.RDNS = strings.TrimSuffix(names[0], ".")
		}
	}()

	// 2. Team Cymru DNS TXT ASN + Country + Prefix + Org lookup (lightweight, zero API key)
	var asnNum string
	wg.Add(1)
	go func() {
		defer wg.Done()
		qname, ok := reverseIPForCymru(ip)
		if !ok {
			return
		}
		lctx, cancel := context.WithTimeout(ctx, 1300*time.Millisecond)
		defer cancel()
		txts, err := net.DefaultResolver.LookupTXT(lctx, qname)
		if err != nil || len(txts) == 0 {
			return
		}
		// Format: "13335 | 1.1.1.0/24 | AU | apnic | 2011-08-11"
		parts := strings.Split(txts[0], "|")
		if len(parts) >= 3 {
			asn := strings.Fields(strings.TrimSpace(parts[0]))
			if len(asn) > 0 && asn[0] != "" {
				asnNum = asn[0]
				m.ASN = "AS" + asnNum
			}
			m.Prefix = strings.TrimSpace(parts[1])
			m.Country = strings.TrimSpace(parts[2])
		}
		if asnNum != "" {
			octx, ocancel := context.WithTimeout(ctx, 1000*time.Millisecond)
			defer ocancel()
			if otxts, oerr := net.DefaultResolver.LookupTXT(octx, "AS"+asnNum+".asn.cymru.com"); oerr == nil && len(otxts) > 0 {
				// Format: "13335 | US | arin | 2010-07-14 | CLOUDFLARENET, US"
				oparts := strings.Split(otxts[0], "|")
				if len(oparts) >= 5 {
					m.Org = strings.TrimSpace(oparts[4])
				}
			}
		}
	}()

	wg.Wait()
	m.Carrier = detectCarrier(m.ASN, ip, m.Org)
	cacheIPMeta(key, m)
	return m
}

func cacheIPMeta(key string, m ipMeta) {
	m.cachedAt = time.Now()
	ipMetaMu.Lock()
	defer ipMetaMu.Unlock()
	if len(ipMetaCache) > 2048 {
		ipMetaCache = make(map[string]ipMeta)
	}
	ipMetaCache[key] = m
}
