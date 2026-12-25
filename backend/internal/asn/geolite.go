package asn

import (
	"context"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"
)

const (
	geoLiteCityFile = "GeoLite2-City.mmdb"
	geoLiteCityURL  = "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-City.mmdb"
	maxGeoLiteCity  = 96 << 20 // 96 MiB safety cap

	geoLiteASNFile = "GeoLite2-ASN.mmdb"
	geoLiteASNURL  = "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-ASN.mmdb"
	maxGeoLiteASN  = 32 << 20 // 32 MiB safety cap

	mergedIPFile = "Merged-IP.mmdb"
	mergedIPURL  = "https://github.com/NetworkCats/Merged-IP-Data/releases/latest/download/Merged-IP.mmdb"
	maxMergedIP  = 160 << 20 // 160 MiB safety cap

	mmdbDailyRefresh = 24 * time.Hour
	mmdbMinFileBytes = 512 << 10
)

func (d *DB) loadGeoLiteFromDisk() {
	if d.cacheDir == "" {
		return
	}
	if err := d.LoadGeoLiteCityFile(filepath.Join(d.cacheDir, geoLiteCityFile)); err == nil {
		d.log.Info("loaded cached geolite2 city database", "file", geoLiteCityFile)
	}
	if err := d.LoadGeoLiteASNFile(filepath.Join(d.cacheDir, geoLiteASNFile)); err == nil {
		d.log.Info("loaded cached geolite2 asn database", "file", geoLiteASNFile)
	}
}

func (d *DB) loadMergedIPFromDisk() {
	if d.cacheDir == "" {
		return
	}
	if err := d.LoadMergedIPFile(filepath.Join(d.cacheDir, mergedIPFile)); err == nil {
		d.log.Info("loaded cached merged-ip database", "file", mergedIPFile)
	}
}

// LoadGeoLiteCityFile opens a local GeoLite2-City.mmdb file from disk.
func (d *DB) LoadGeoLiteCityFile(path string) error {
	r, err := openMMDBFile(path)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.geoCity
	d.geoCity = r
	d.mu.Unlock()
	if prev != nil {
		prev.close()
	}
	return nil
}

// LoadGeoLiteASNFile opens a local GeoLite2-ASN.mmdb file from disk.
func (d *DB) LoadGeoLiteASNFile(path string) error {
	r, err := openMMDBFile(path)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.geoASN
	d.geoASN = r
	d.mu.Unlock()
	if prev != nil {
		prev.close()
	}
	return nil
}

// LoadMergedIPFile opens a local Merged-IP.mmdb file from disk.
func (d *DB) LoadMergedIPFile(path string) error {
	r, err := openMMDBFile(path)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.mergedIP
	d.mergedIP = r
	d.mu.Unlock()
	if prev != nil {
		prev.close()
	}
	return nil
}

func (d *DB) refreshGeoLiteIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	cityPath := filepath.Join(d.cacheDir, geoLiteCityFile)
	if st, err := os.Stat(cityPath); err != nil || time.Since(st.ModTime()) >= mmdbDailyRefresh {
		if err := d.refreshRemoteMMDB(ctx, geoLiteCityURL, geoLiteCityFile, maxGeoLiteCity, &d.geoCity); err != nil && ctx.Err() == nil {
			d.log.Warn("geolite2 city refresh failed", "error", err)
		}
	}
	asnPath := filepath.Join(d.cacheDir, geoLiteASNFile)
	if st, err := os.Stat(asnPath); err != nil || time.Since(st.ModTime()) >= mmdbDailyRefresh {
		if err := d.refreshRemoteMMDB(ctx, geoLiteASNURL, geoLiteASNFile, maxGeoLiteASN, &d.geoASN); err != nil && ctx.Err() == nil {
			d.log.Warn("geolite2 asn refresh failed", "error", err)
		}
	}
}

func (d *DB) refreshMergedIPIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	p := filepath.Join(d.cacheDir, mergedIPFile)
	if st, err := os.Stat(p); err != nil || time.Since(st.ModTime()) >= mmdbDailyRefresh {
		if err := d.refreshRemoteMMDB(ctx, mergedIPURL, mergedIPFile, maxMergedIP, &d.mergedIP); err != nil && ctx.Err() == nil {
			d.log.Warn("merged-ip refresh failed", "error", err)
		}
	}
}

func (d *DB) refreshRemoteMMDB(ctx context.Context, rawURL, fileName string, maxBytes int64, field **mmdbReader) error {
	if err := os.MkdirAll(d.cacheDir, 0o700); err != nil {
		return err
	}
	target := filepath.Join(d.cacheDir, fileName)
	tmp := target + ".tmp"
	dlClient := &http.Client{Timeout: 3 * time.Minute}
	n, err := downloadFileWithMirror(ctx, dlClient, rawURL, defaultHTTPUserAgent, tmp, maxBytes, mmdbMinFileBytes)
	if err != nil {
		return err
	}
	if err := d.swapMMDBFile(tmp, target, field); err != nil {
		return err
	}
	d.log.Info("refreshed mmdb database", "file", fileName, "bytes", n)
	return nil
}

func (d *DB) lookupGeoCityRaw(addr netip.Addr) (Region, mmdbCityMeta, bool) {
	d.mu.RLock()
	r := d.geoCity
	d.mu.RUnlock()
	if r == nil {
		return Region{}, mmdbCityMeta{}, false
	}
	m, ok := r.lookupMap(addr)
	if !ok {
		return Region{}, mmdbCityMeta{}, false
	}
	return extractMMDBCity(m, "geolite2-city", true)
}

func (d *DB) lookupMergedCityRaw(addr netip.Addr) (Region, mmdbCityMeta, bool) {
	d.mu.RLock()
	r := d.mergedIP
	d.mu.RUnlock()
	if r == nil {
		return Region{}, mmdbCityMeta{}, false
	}
	m, ok := r.lookupMap(addr)
	if !ok {
		return Region{}, mmdbCityMeta{}, false
	}
	return extractMMDBCity(m, "merged-ip", true)
}

func (d *DB) lookupGeoASN(addr netip.Addr) (Info, bool) {
	d.mu.RLock()
	r := d.geoASN
	d.mu.RUnlock()
	if r == nil {
		return Info{}, false
	}
	m, ok := r.lookupMap(addr)
	if !ok {
		return Info{}, false
	}
	return extractMMDBASN(m, "geolite2-asn")
}

func (d *DB) lookupMergedASN(addr netip.Addr) (Info, bool) {
	d.mu.RLock()
	r := d.mergedIP
	d.mu.RUnlock()
	if r == nil {
		return Info{}, false
	}
	m, ok := r.lookupMap(addr)
	if !ok {
		return Info{}, false
	}
	return extractMMDBASN(m, "merged-ip")
}
