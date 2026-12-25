package asn

import (
	"bufio"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultSourceURL = "https://iptoasn.com/data/ip2asn-combined.tsv.gz"
	DefaultRefresh   = 24 * time.Hour
	maxDownloadBytes = 40 << 20 // 40 MiB safety cap
)

// Info describes resolved ASN and carrier metadata for an IP address.
type Info struct {
	ASN     string `json:"asn,omitempty"`
	Carrier string `json:"carrier,omitempty"`
	Org     string `json:"org,omitempty"`
	Country string `json:"country,omitempty"`
	Source  string `json:"source,omitempty"`
}

type overrideRule struct {
	prefix  netip.Prefix
	asn     string
	carrier string
	country string
}

// curatedOverrides covers major backbone ranges that public BGP dumps omit or mark unrouted (e.g. CN2 59.43.0.0/16).
var curatedOverrides = []overrideRule{
	{netip.MustParsePrefix("59.43.0.0/16"), "AS4809", "中国电信 CN2", "CN"},
	{netip.MustParsePrefix("202.97.0.0/16"), "AS4134", "中国电信 163", "CN"},
	{netip.MustParsePrefix("218.30.0.0/15"), "AS4134", "中国电信 163", "CN"},
	{netip.MustParsePrefix("59.38.0.0/15"), "AS4134", "中国电信 163", "CN"},
	{netip.MustParsePrefix("218.105.0.0/16"), "AS9929", "中国联通 9929", "CN"},
	{netip.MustParsePrefix("210.51.0.0/16"), "AS9929", "中国联通 9929", "CN"},
	{netip.MustParsePrefix("219.158.0.0/16"), "AS4837", "中国联通 4837", "CN"},
	{netip.MustParsePrefix("223.120.0.0/15"), "AS58453", "中国移动 CMI", "CN"},
	{netip.MustParsePrefix("221.176.0.0/13"), "AS9808", "中国移动", "CN"},
}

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

type ipRange struct {
	start   netip.Addr
	end     netip.Addr
	asn     string
	country string
	org     string
}

type table struct {
	v4 []ipRange
	v6 []ipRange
}

// DB holds a thread-safe offline IP-to-ASN database (curated overrides + iptoasn.com TSV.gz)
// and verified router geolocation from RIPE IPmap (daily dump + cached online fallback).
type DB struct {
	mu         sync.RWMutex
	tbl        *table
	ipmap      *ipmapTable
	ipmapAPI   string
	ipmapCache map[netip.Addr]ipmapCacheEntry
	cacheDir   string
	url        string
	client     *http.Client
	log        *slog.Logger
}

// New creates a new DB that caches ip2asn-combined.tsv.gz and RIPE IPmap inside cacheDir (if non-empty).
func New(cacheDir, sourceURL string, log *slog.Logger) *DB {
	if strings.TrimSpace(sourceURL) == "" {
		sourceURL = DefaultSourceURL
	}
	if log == nil {
		log = slog.Default()
	}
	d := &DB{
		cacheDir: cacheDir,
		url:      sourceURL,
		client:   &http.Client{Timeout: 45 * time.Second},
		log:      log,
	}
	if cacheDir != "" {
		d.ipmapAPI = ipmapAPIURLPrefix
		if err := d.LoadFile(filepath.Join(cacheDir, "ip2asn-combined.tsv.gz")); err == nil {
			d.log.Info("loaded cached ip2asn database", "entries_v4", len(d.tbl.v4), "entries_v6", len(d.tbl.v6))
		}
		d.loadIPMapFromDisk()
	}
	return d
}

// StartBackgroundRefresh loads from disk if needed and refreshes every interval until ctx is canceled.
func (d *DB) StartBackgroundRefresh(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultRefresh
	}
	go func() {
		if d.shouldRefreshNow() {
			if err := d.Refresh(ctx); err != nil && ctx.Err() == nil {
				d.log.Warn("ip2asn refresh failed", "error", err)
			}
		}
		d.refreshIPMapIfNeeded(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := d.Refresh(ctx); err != nil && ctx.Err() == nil {
					d.log.Warn("ip2asn refresh failed", "error", err)
				}
				d.refreshIPMapIfNeeded(ctx)
			}
		}
	}()
}

func (d *DB) shouldRefreshNow() bool {
	if d.cacheDir == "" {
		return true
	}
	st, err := os.Stat(filepath.Join(d.cacheDir, "ip2asn-combined.tsv.gz"))
	if err != nil {
		return true
	}
	return time.Since(st.ModTime()) >= DefaultRefresh
}

// Refresh downloads the latest ip2asn-combined.tsv.gz, atomically writes it to cacheDir, and swaps it into memory.
func (d *DB) Refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "moshiro-backend-asn")
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return io.ErrUnexpectedEOF
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadBytes))
	if err != nil {
		return err
	}
	tbl, err := parseGzipTSV(strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	if d.cacheDir != "" {
		if err := os.MkdirAll(d.cacheDir, 0o700); err == nil {
			target := filepath.Join(d.cacheDir, "ip2asn-combined.tsv.gz")
			tmp := target + ".tmp"
			if writeErr := os.WriteFile(tmp, data, 0o600); writeErr == nil {
				_ = os.Rename(tmp, target)
			}
		}
	}
	d.mu.Lock()
	d.tbl = tbl
	d.mu.Unlock()
	d.log.Info("refreshed ip2asn database", "bytes", len(data), "entries_v4", len(tbl.v4), "entries_v6", len(tbl.v6))
	return nil
}

// LoadFile loads a local gzip-compressed ip2asn TSV file into memory.
func (d *DB) LoadFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tbl, err := parseGzipTSV(f)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.tbl = tbl
	d.mu.Unlock()
	return nil
}

// LoadTSV loads raw uncompressed ip2asn TSV data (useful for tests).
func (d *DB) LoadTSV(r io.Reader) error {
	tbl, err := parseTSV(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.tbl = tbl
	d.mu.Unlock()
	return nil
}

func parseGzipTSV(r io.Reader) (*table, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	return parseTSV(gz)
}

func parseTSV(r io.Reader) (*table, error) {
	tbl := &table{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) < 5 {
			continue
		}
		asnNum := strings.TrimSpace(parts[2])
		if asnNum == "" || asnNum == "0" {
			continue
		}
		start, err1 := netip.ParseAddr(strings.TrimSpace(parts[0]))
		end, err2 := netip.ParseAddr(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || start.Is4() != end.Is4() {
			continue
		}
		country := strings.TrimSpace(parts[3])
		if strings.EqualFold(country, "none") {
			country = ""
		}
		org := strings.TrimSpace(parts[4])
		if strings.EqualFold(org, "not routed") {
			org = ""
		}
		rec := ipRange{
			start:   start.Unmap(),
			end:     end.Unmap(),
			asn:     "AS" + asnNum,
			country: country,
			org:     org,
		}
		if rec.start.Is4() {
			tbl.v4 = append(tbl.v4, rec)
		} else {
			tbl.v6 = append(tbl.v6, rec)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Slice(tbl.v4, func(i, j int) bool { return tbl.v4[i].start.Compare(tbl.v4[j].start) < 0 })
	sort.Slice(tbl.v6, func(i, j int) bool { return tbl.v6[i].start.Compare(tbl.v6[j].start) < 0 })
	return tbl, nil
}

// Lookup resolves an IP using Tier 1 curated backbone rules first, then Tier 2 ip2asn binary search.
func (d *DB) Lookup(rawIP string) (Info, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Info{}, false
	}
	addr = addr.Unmap()
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return Info{}, false
	}
	// Tier 1: curated backbone overrides (e.g. 59.43.0.0/16 -> AS4809 CN2).
	for _, rule := range curatedOverrides {
		if rule.prefix.Contains(addr) {
			return Info{
				ASN:     rule.asn,
				Carrier: rule.carrier,
				Country: rule.country,
				Source:  "override",
			}, true
		}
	}
	if d == nil {
		return Info{}, false
	}
	d.mu.RLock()
	tbl := d.tbl
	d.mu.RUnlock()
	if tbl == nil {
		return Info{}, false
	}
	list := tbl.v4
	if addr.Is6() {
		list = tbl.v6
	}
	idx := sort.Search(len(list), func(i int) bool {
		return list[i].start.Compare(addr) > 0
	}) - 1
	if idx < 0 || idx >= len(list) {
		return Info{}, false
	}
	rec := list[idx]
	if addr.Compare(rec.end) > 0 {
		return Info{}, false
	}
	carrier := knownCarriers[rec.asn]
	if carrier == "" {
		lo := strings.ToLower(rec.org)
		switch {
		case strings.Contains(lo, "cn2"):
			carrier = "中国电信 CN2"
		case strings.Contains(lo, "chinanet"):
			carrier = "中国电信 163"
		case strings.Contains(lo, "china169"):
			carrier = "中国联通 4837"
		case strings.Contains(lo, "cmi") || strings.Contains(lo, "china mobile international"):
			carrier = "中国移动 CMI"
		case strings.Contains(lo, "cloudflare"):
			carrier = "Cloudflare"
		}
	}
	return Info{
		ASN:     rec.asn,
		Carrier: carrier,
		Org:     rec.org,
		Country: rec.country,
		Source:  "ip2asn",
	}, true
}

// EnrichTrace fills missing or unrouted hop ASN/carrier/country/org fields using the local DB.
func (d *DB) EnrichTrace(trace map[string]any) {
	if trace == nil {
		return
	}
	hops, ok := trace["hops"].([]any)
	if !ok {
		return
	}
	var allIPs []string
	for _, rawHop := range hops {
		hop, ok := rawHop.(map[string]any)
		if !ok {
			continue
		}
		if ipStr, _ := hop["ip"].(string); ipStr != "" {
			allIPs = append(allIPs, ipStr)
		}
		if peers, ok := hop["peers"].([]any); ok {
			for _, rawPeer := range peers {
				if peer, ok := rawPeer.(map[string]any); ok {
					if ipStr, _ := peer["ip"].(string); ipStr != "" {
						allIPs = append(allIPs, ipStr)
					}
				}
			}
		}
	}
	d.prefetchOnlineRegions(allIPs)
	for _, rawHop := range hops {
		hop, ok := rawHop.(map[string]any)
		if !ok {
			continue
		}
		d.enrichHopMap(hop)
		if peers, ok := hop["peers"].([]any); ok {
			for _, rawPeer := range peers {
				if peer, ok := rawPeer.(map[string]any); ok {
					d.enrichHopMap(peer)
				}
			}
		}
	}
}

func (d *DB) enrichHopMap(m map[string]any) {
	ipStr, _ := m["ip"].(string)
	if ipStr == "" {
		return
	}
	if reg, ok := d.LookupRegionAny(ipStr); ok {
		if reg.Province != "" {
			if cur, _ := m["province"].(string); cur == "" {
				m["province"] = reg.Province
			}
		}
		if reg.City != "" {
			if cur, _ := m["city"].(string); cur == "" {
				m["city"] = reg.City
			}
		}
		if reg.CountryCode != "" {
			m["country"] = reg.CountryCode
		}
		if reg.Label != "" {
			if cur, _ := m["region_label"].(string); cur == "" {
				m["region_label"] = reg.Label
			}
		}
		if reg.Source != "" {
			m["region_source"] = reg.Source
		}
	}
	info, ok := d.Lookup(ipStr)
	if !ok {
		return
	}
	// Overrides always win (e.g. 59.43.x.x -> AS4809 CN2); ip2asn fills empty fields without overwriting richer agent values.
	if info.Source == "override" {
		m["asn"] = info.ASN
		m["carrier"] = info.Carrier
		if cur, _ := m["country"].(string); cur == "" && info.Country != "" {
			m["country"] = info.Country
		}
		m["asn_source"] = info.Source
		return
	}
	updated := false
	if cur, _ := m["asn"].(string); cur == "" && info.ASN != "" {
		m["asn"] = info.ASN
		updated = true
	}
	if cur, _ := m["carrier"].(string); cur == "" && info.Carrier != "" {
		m["carrier"] = info.Carrier
		updated = true
	}
	if cur, _ := m["org"].(string); cur == "" && info.Org != "" {
		m["org"] = info.Org
		updated = true
	}
	if cur, _ := m["country"].(string); cur == "" && info.Country != "" {
		m["country"] = info.Country
		updated = true
	}
	if updated {
		m["asn_source"] = info.Source
	}
}
