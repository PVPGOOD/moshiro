package asn

import (
	"bufio"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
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

// DB holds upstream IP-to-ASN and router geolocation sources with zero hardcoded CIDR tables:
// - iptoasn.com (daily offline BGP TSV.gz) + GeoLite2-ASN + Merged-IP ASN + RIPEstat IRR/WHOIS
// - bgp.tools/asns.csv (daily offline operator name & network class directory: T1/Carrier/Content/Eyeball)
// - RIPE IPmap (daily offline dump + cached online fallback) + disk-backed GeoLite2-City / Merged-IP / DB-IP City Lite.
type DB struct {
	mu            sync.RWMutex
	tbl           *sql.DB
	refreshMu     sync.Mutex
	demand        chan struct{}
	lazy          sync.Once
	asns          map[string]ASNMeta
	ipmap         *sql.DB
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
		d.demand = make(chan struct{}, 1)
	}
	return d
}

// Open previously built data only when a lookup or explicit refresh needs it.
func (d *DB) openCached() {
	if d.cacheDir == "" {
		return
	}
	d.lazy.Do(func() {
		d.refreshMu.Lock()
		defer d.refreshMu.Unlock()
		d.openExisting()
		d.loadDBIPFromDisk()
		d.loadGeoLiteFromDisk()
		d.loadMergedIPFromDisk()
		d.loadASNCatalogFromDisk()
	})
}

func (d *DB) activate() {
	d.openCached()
	select {
	case d.demand <- struct{}{}:
	default:
	}
}

func (d *DB) StartBackgroundRefresh(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultRefresh
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		runAll := func() {
			d.refreshMu.Lock()
			defer d.refreshMu.Unlock()
			if ctx.Err() != nil {
				return
			}
			d.buildMissing(ctx)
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
		for {
			select {
			case <-ctx.Done():
				return
			case <-d.demand:
			}
			runAll()
			// Requests served during the cooldown do not queue another refresh.
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			select {
			case <-d.demand:
			default:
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

func (d *DB) Refresh(ctx context.Context) error {
	return d.downloadIndex(ctx, false, d.url, maxDownloadBytes)
}

func (d *DB) LoadTSV(r io.Reader) error { return d.buildIndex(context.Background(), false, r, "", "") }

func scanRanges(r io.Reader, put func(...any) error) error {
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
		start, end = start.Unmap(), end.Unmap()
		if start.BitLen() != end.BitLen() || start.Compare(end) > 0 {
			continue
		}
		if err := put(start.AsSlice(), end.AsSlice(), "AS"+asnNum, country, org); err != nil {
			return err
		}
	}
	return sc.Err()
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
	d.activate()
	d.mu.RLock()
	if d.tbl != nil {
		var info Info
		var end []byte
		err := d.tbl.QueryRow("SELECT last,asn,country,org FROM ranges WHERE family=? AND first<=? ORDER BY first DESC LIMIT 1", addr.BitLen()/8, addr.AsSlice()).Scan(&end, &info.ASN, &info.Country, &info.Org)
		if hi, ok := netip.AddrFromSlice(end); err == nil && ok && addr.Compare(hi) <= 0 {
			d.mu.RUnlock()
			info.Source = "ip2asn"
			info.Carrier = info.Org
			return info, true
		}
	}
	d.mu.RUnlock()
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
