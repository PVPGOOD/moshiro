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

// DB holds upstream IP-to-ASN and router geolocation sources with zero hardcoded CIDR tables:
// - iptoasn.com (daily offline BGP TSV.gz) + GeoLite2-ASN + Merged-IP ASN + RIPEstat IRR/WHOIS
// - bgp.tools/asns.csv (daily offline operator name & network class directory: T1/Carrier/Content/Eyeball)
// - RIPE IPmap (daily offline dump + cached online fallback) + disk-backed GeoLite2-City / Merged-IP / DB-IP City Lite.
type DB struct {
	mu            sync.RWMutex
	tbl           *table
	asns          map[string]ASNMeta
	ipmap         *ipmapTable
	ipmapAPI      string
	ipmapCache    map[netip.Addr]ipmapCacheEntry
	ripeStatAPI   string
	ripeStatCache map[netip.Addr]ripeStatCacheEntry
	dbip          *mmdbReader
	geoCity       *mmdbReader
	geoASN        *mmdbReader
	mergedIP      *mmdbReader
	cacheDir      string
	url           string
	client        *http.Client
	log           *slog.Logger
	wg            sync.WaitGroup
}

// New creates a new DB that caches upstream databases inside cacheDir (if non-empty).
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
		d.ripeStatAPI = ripeStatWhoisPrefix
		if err := d.LoadFile(filepath.Join(cacheDir, "ip2asn-combined.tsv.gz")); err == nil {
			d.log.Info("loaded cached ip2asn database", "entries_v4", len(d.tbl.v4), "entries_v6", len(d.tbl.v6))
		}
		d.loadIPMapFromDisk()
		d.loadDBIPFromDisk()
		d.loadGeoLiteFromDisk()
		d.loadMergedIPFromDisk()
		d.loadASNCatalogFromDisk()
	}
	return d
}

// StartBackgroundRefresh loads from disk if needed and refreshes every interval until ctx is canceled.
func (d *DB) StartBackgroundRefresh(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultRefresh
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		runAll := func() {
			if ctx.Err() == nil && d.shouldRefreshNow() {
				if err := d.Refresh(ctx); err != nil && ctx.Err() == nil {
					d.log.Warn("ip2asn refresh failed", "error", err)
				}
			}
			if ctx.Err() == nil {
				d.refreshIPMapIfNeeded(ctx)
			}
			if ctx.Err() == nil {
				d.refreshDBIPIfNeeded(ctx)
			}
			if ctx.Err() == nil {
				d.refreshGeoLiteIfNeeded(ctx)
			}
			if ctx.Err() == nil {
				d.refreshMergedIPIfNeeded(ctx)
			}
			if ctx.Err() == nil {
				d.refreshASNCatalogIfNeeded(ctx)
			}
		}
		runAll()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runAll()
			}
		}
	}()
}

// Wait blocks until any background refresh goroutine has exited after context cancellation.
func (d *DB) Wait() {
	if d == nil {
		return
	}
	d.wg.Wait()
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
	req.Header.Set("User-Agent", defaultHTTPUserAgent)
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

// Lookup resolves an IP using offline ASN databases: ip2asn -> GeoLite2-ASN -> Merged-IP.
func (d *DB) Lookup(rawIP string) (Info, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Info{}, false
	}
	addr = addr.Unmap()
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return Info{}, false
	}
	if d == nil {
		return Info{}, false
	}
	d.mu.RLock()
	tbl := d.tbl
	d.mu.RUnlock()
	if tbl != nil {
		list := tbl.v4
		if addr.Is6() {
			list = tbl.v6
		}
		idx := sort.Search(len(list), func(i int) bool {
			return list[i].start.Compare(addr) > 0
		}) - 1
		if idx >= 0 && idx < len(list) {
			rec := list[idx]
			if addr.Compare(rec.end) <= 0 {
				return Info{
					ASN:     rec.asn,
					Carrier: rec.org,
					Org:     rec.org,
					Country: rec.country,
					Source:  "ip2asn",
				}, true
			}
		}
	}
	if info, ok := d.lookupGeoASN(addr); ok {
		return info, true
	}
	return d.lookupMergedASN(addr)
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
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); d.prefetchOnlineRegions(allIPs) }()
	go func() { defer wg.Done(); d.prefetchRIPEStat(allIPs) }()
	wg.Wait()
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
	info, hasOfflineASN := d.Lookup(ipStr)
	rs, hasRS := d.getCachedRIPEStat(ipStr)
	if reg, ok := d.lookupRegionWithHint(ipStr, info.Country); ok {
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
		if reg.AccuracyRadiusKM > 0 {
			m["accuracy_radius_km"] = reg.AccuracyRadiusKM
		}
		if reg.RegionAlt != "" {
			m["region_alt"] = reg.RegionAlt
		}
		if len(reg.NetworkFlags) > 0 {
			m["network_flags"] = reg.NetworkFlags
		}
	}
	if hasRS {
		if rs.NetName != "" {
			if cur, _ := m["netname"].(string); cur == "" {
				m["netname"] = rs.NetName
			}
		}
		if rs.Org != "" {
			if cur, _ := m["org"].(string); cur == "" {
				m["org"] = rs.Org
			}
		}
	}
	if hasOfflineASN {
		updated := false
		if cur, _ := m["asn"].(string); cur == "" && info.ASN != "" {
			m["asn"] = info.ASN
			updated = true
		}
		if cur, _ := m["org"].(string); cur == "" && info.Org != "" {
			m["org"] = info.Org
			updated = true
		}
		if cur, _ := m["country"].(string); cur == "" && info.Country != "" && !(hasRS && rs.IsBackbone) {
			m["country"] = info.Country
			updated = true
		}
		if updated {
			m["asn_source"] = info.Source
		}
	} else if hasRS && rs.ASN != "" {
		if cur, _ := m["asn"].(string); cur == "" {
			m["asn"] = rs.ASN
			m["asn_source"] = "ripestat-irr"
		}
	}
	// Enrich operator name and network class (T1/Carrier/Content/Eyeball) from upstream bgp.tools/asns.csv.
	asnStr, _ := m["asn"].(string)
	if meta, ok := d.LookupASNMeta(asnStr); ok {
		if meta.Name != "" {
			if cur, _ := m["carrier"].(string); cur == "" {
				m["carrier"] = meta.Name
			}
		}
		if meta.Class != "" {
			if cur, _ := m["asn_class"].(string); cur == "" {
				m["asn_class"] = meta.Class
			}
		}
	}
	// Fallback carrier from upstream org text when bgp.tools catalog is not yet loaded.
	if cur, _ := m["carrier"].(string); cur == "" {
		if orgStr, _ := m["org"].(string); orgStr != "" {
			m["carrier"] = orgStr
		}
	}
}
