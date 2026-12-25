package asn

import (
	"compress/bzip2"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ipmapFile          = "ripe-ipmap-geolocations.csv.bz2"
	ipmapDefaultURL    = "https://ftp.ripe.net/ripe/ipmap/geolocations-latest"
	ipmapAPIURLPrefix  = "https://ipmap-api.ripe.net/v1/locate/"
	ipmapRefresh       = 24 * time.Hour
	maxIPMapDownload   = 64 << 20 // 64 MiB safety cap
	ipmapOnlineTimeout = 2 * time.Second
	ipmapHitTTL        = 24 * time.Hour
	ipmapMissTTL       = 6 * time.Hour
	ipmapCacheLimit    = 10_000
	ipmapBatchTimeout  = 2500 * time.Millisecond
	ipmapBatchWorkers  = 6
)

// Region holds router geolocation resolved from RIPE IPmap.
type Region struct {
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	Province    string `json:"province,omitempty"`
	City        string `json:"city,omitempty"`
	Label       string `json:"label,omitempty"`
	Source      string `json:"-"`
}

type ipmapCacheEntry struct {
	reg       Region
	ok        bool
	expiresAt time.Time
}

type ipmapTable struct {
	entries   map[netip.Addr]uint32
	locations []Region
}

func (d *DB) loadIPMapFromDisk() {
	if d.cacheDir == "" {
		return
	}
	p := filepath.Join(d.cacheDir, ipmapFile)
	if err := d.LoadIPMapFile(p); err == nil {
		d.mu.RLock()
		n := 0
		if d.ipmap != nil {
			n = len(d.ipmap.entries)
		}
		d.mu.RUnlock()
		d.log.Info("loaded cached ripe ipmap database", "entries", n)
	}
}

func (d *DB) refreshIPMapIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	target := filepath.Join(d.cacheDir, ipmapFile)
	if st, err := os.Stat(target); err == nil && time.Since(st.ModTime()) < ipmapRefresh {
		return
	}
	if err := d.RefreshIPMap(ctx); err != nil && ctx.Err() == nil {
		d.log.Warn("ripe ipmap refresh failed", "error", err)
	}
}

// RefreshIPMap downloads the daily RIPE IPmap bzip2 CSV dump, atomically caches it in cacheDir, and swaps it into memory.
func (d *DB) RefreshIPMap(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ipmapDefaultURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "moshiro-backend-ipmap")
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, ipmapDefaultURL)
	}
	if err := os.MkdirAll(d.cacheDir, 0o700); err != nil {
		return err
	}
	target := filepath.Join(d.cacheDir, ipmapFile)
	tmp := target + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxIPMapDownload))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n < 1024 {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		return fmt.Errorf("downloaded ripe ipmap dump too small: %d bytes", n)
	}
	if err := d.LoadIPMapFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	d.mu.RLock()
	entries := 0
	if d.ipmap != nil {
		entries = len(d.ipmap.entries)
	}
	d.mu.RUnlock()
	d.log.Info("refreshed ripe ipmap database", "bytes", n, "entries", entries)
	return nil
}

// LoadIPMapFile parses a local bzip2-compressed RIPE IPmap CSV dump into memory.
func (d *DB) LoadIPMapFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tbl, err := parseIPMapCSV(bzip2.NewReader(f))
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.ipmap = tbl
	d.mu.Unlock()
	return nil
}

// LoadIPMapCSV parses raw uncompressed RIPE IPmap CSV data (useful for tests).
func (d *DB) LoadIPMapCSV(r io.Reader) error {
	tbl, err := parseIPMapCSV(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.ipmap = tbl
	d.mu.Unlock()
	return nil
}

// RIPE IPmap CSV columns:
// 0: cidr (/32 or /128), 1: location_id, 2: city, 3: state, 4: country_name,
// 5: country_code_alpha2, 6: country_code_alpha3, 7: lat, 8: lon, 9: score
func parseIPMapCSV(r io.Reader) (*ipmapTable, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	entries := make(map[netip.Addr]uint32, 1<<16)
	bestScore := make(map[netip.Addr]float64, 1<<16)
	locIdx := make(map[Region]uint32, 1<<13)
	locations := make([]Region, 0, 1<<13)

	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 6 {
			continue
		}
		prefixStr := strings.TrimSpace(rec[0])
		addr, ok := parseHostIP(prefixStr)
		if !ok || isNonGlobalAddr(addr) {
			continue
		}
		score := 0.0
		if len(rec) >= 10 {
			if s, parseErr := strconv.ParseFloat(strings.TrimSpace(rec[9]), 64); parseErr == nil {
				score = s
			}
		}
		if prevScore, exists := bestScore[addr]; exists && score <= prevScore {
			continue
		}
		city := strings.TrimSpace(rec[2])
		province := strings.TrimSpace(rec[3])
		country := strings.TrimSpace(rec[4])
		cc := strings.ToUpper(strings.TrimSpace(rec[5]))
		reg := Region{
			Country:     country,
			CountryCode: cc,
			Province:    province,
			City:        city,
			Label:       formatRegionLabel(country, province, city),
		}
		if reg.Label == "" && reg.CountryCode == "" {
			continue
		}
		idx, found := locIdx[reg]
		if !found {
			idx = uint32(len(locations))
			locations = append(locations, reg)
			locIdx[reg] = idx
		}
		entries[addr] = idx
		bestScore[addr] = score
	}
	return &ipmapTable{entries: entries, locations: locations}, nil
}

func parseHostIP(raw string) (netip.Addr, bool) {
	if p, err := netip.ParsePrefix(raw); err == nil {
		addr := p.Addr().Unmap()
		if (addr.Is4() && p.Bits() == 32) || (addr.Is6() && p.Bits() == 128) {
			return addr, true
		}
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func isNonGlobalAddr(addr netip.Addr) bool {
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified()
}

func formatRegionLabel(country, province, city string) string {
	var parts []string
	for _, seg := range []string{country, province, city} {
		if seg == "" {
			continue
		}
		if len(parts) > 0 && parts[len(parts)-1] == seg {
			continue
		}
		parts = append(parts, seg)
	}
	return strings.Join(parts, " ")
}

// LookupRegion resolves verified router geolocation from the cached RIPE IPmap dump.
func (d *DB) LookupRegion(rawIP string) (Region, bool) {
	if d == nil {
		return Region{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Region{}, false
	}
	addr = addr.Unmap()
	if isNonGlobalAddr(addr) {
		return Region{}, false
	}
	d.mu.RLock()
	tbl := d.ipmap
	d.mu.RUnlock()
	if tbl == nil {
		return Region{}, false
	}
	idx, ok := tbl.entries[addr]
	if !ok || int(idx) >= len(tbl.locations) {
		return Region{}, false
	}
	reg := tbl.locations[idx]
	reg.Source = "ripe-ipmap"
	return reg, true
}

type ipmapAPIResponse struct {
	Locations []struct {
		CityName          string `json:"cityName"`
		StateName         string `json:"stateName"`
		CountryName       string `json:"countryName"`
		CountryCodeAlpha2 string `json:"countryCodeAlpha2"`
	} `json:"locations"`
}

// lookupOnlineRegion queries ipmap-api.ripe.net/v1/locate/<ip> (no ?client= param) with bounded cache.
func (d *DB) lookupOnlineRegion(ctx context.Context, rawIP string) (Region, bool) {
	if d == nil || d.ipmapAPI == "" {
		return Region{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Region{}, false
	}
	addr = addr.Unmap()
	if isNonGlobalAddr(addr) {
		return Region{}, false
	}
	now := time.Now()
	d.mu.RLock()
	if entry, found := d.ipmapCache[addr]; found && now.Before(entry.expiresAt) {
		d.mu.RUnlock()
		return entry.reg, entry.ok
	}
	d.mu.RUnlock()

	reqCtx, cancel := context.WithTimeout(ctx, ipmapOnlineTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, d.ipmapAPI+addr.String(), nil)
	if err != nil {
		return Region{}, false
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return Region{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		d.storeOnlineCache(addr, Region{}, false, now.Add(ipmapMissTTL))
		return Region{}, false
	}
	var payload ipmapAPIResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&payload); err != nil {
		d.storeOnlineCache(addr, Region{}, false, now.Add(ipmapMissTTL))
		return Region{}, false
	}
	if len(payload.Locations) == 0 {
		d.storeOnlineCache(addr, Region{}, false, now.Add(ipmapMissTTL))
		return Region{}, false
	}
	loc := payload.Locations[0]
	country := strings.TrimSpace(loc.CountryName)
	province := strings.TrimSpace(loc.StateName)
	city := strings.TrimSpace(loc.CityName)
	cc := strings.ToUpper(strings.TrimSpace(loc.CountryCodeAlpha2))
	reg := Region{
		Country:     country,
		CountryCode: cc,
		Province:    province,
		City:        city,
		Label:       formatRegionLabel(country, province, city),
		Source:      "ripe-ipmap-api",
	}
	if reg.Label == "" && reg.CountryCode == "" {
		d.storeOnlineCache(addr, Region{}, false, now.Add(ipmapMissTTL))
		return Region{}, false
	}
	d.storeOnlineCache(addr, reg, true, now.Add(ipmapHitTTL))
	return reg, true
}

func (d *DB) storeOnlineCache(addr netip.Addr, reg Region, ok bool, expiresAt time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ipmapCache == nil {
		d.ipmapCache = make(map[netip.Addr]ipmapCacheEntry)
	}
	if len(d.ipmapCache) >= ipmapCacheLimit {
		d.ipmapCache = make(map[netip.Addr]ipmapCacheEntry)
	}
	d.ipmapCache[addr] = ipmapCacheEntry{reg: reg, ok: ok, expiresAt: expiresAt}
}

func (d *DB) prefetchOnlineRegions(ips []string) {
	if d == nil || d.ipmapAPI == "" || len(ips) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), ipmapBatchTimeout)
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
		if _, ok := d.LookupRegion(ip); ok {
			continue
		}
		pending = append(pending, ip)
	}
	if len(pending) == 0 {
		return
	}
	sem := make(chan struct{}, ipmapBatchWorkers)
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
			_, _ = d.lookupOnlineRegion(ctx, target)
		}(ip)
	}
	wg.Wait()
}

// LookupRegionAny checks the offline RIPE IPmap dump first, then cached ipmap-api.ripe.net results,
// and finally disk-backed DB-IP City Lite for non-backbone IPs.
func (d *DB) LookupRegionAny(rawIP string) (Region, bool) {
	if reg, ok := d.LookupRegion(rawIP); ok {
		return reg, true
	}
	if d == nil {
		return Region{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Region{}, false
	}
	addr = addr.Unmap()
	d.mu.RLock()
	entry, found := d.ipmapCache[addr]
	d.mu.RUnlock()
	if found && time.Now().Before(entry.expiresAt) && entry.ok {
		return entry.reg, true
	}
	return d.lookupDBIPRegion(rawIP)
}

// Close releases open database file handles.
func (d *DB) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	r := d.dbip
	d.dbip = nil
	d.mu.Unlock()
	if r != nil {
		r.close()
	}
}
