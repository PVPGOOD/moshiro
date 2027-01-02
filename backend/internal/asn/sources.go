package asn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// SourceMeta describes one managed IP/ASN cache file on disk.
type SourceMeta struct {
	Code      string `json:"code"`
	File      string `json:"file"`
	Label     string `json:"label"`
	Exists    bool   `json:"exists"`
	Bytes     int64  `json:"bytes"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

var managedSources = []SourceMeta{
	{Code: "ip2asn", File: "ip2asn-combined.tsv.gz", Label: "iptoasn BGP 库"},
	{Code: "bgp_asns", File: asnCatalogFile, Label: "bgp.tools AS 目录"},
	{Code: "ripe_ipmap", File: ipmapFile, Label: "RIPE IPmap 地理库"},
	{Code: "dbip", File: dbipFile, Label: "DB-IP City Lite"},
	{Code: "geolite_city", File: geoLiteCityFile, Label: "GeoLite2 City"},
	{Code: "geolite_asn", File: geoLiteASNFile, Label: "GeoLite2 ASN"},
	{Code: "merged_ip", File: mergedIPFile, Label: "Merged-IP 融合库"},
}

// ManagedSourceFiles returns the static catalog of active IP/ASN cache files.
func ManagedSourceFiles() []SourceMeta {
	out := make([]SourceMeta, len(managedSources))
	copy(out, managedSources)
	return out
}

// SourceCodeForFile maps a basename in data/ to its managed ASN source code (empty if not matched).
func SourceCodeForFile(base string) string {
	for _, s := range managedSources {
		if s.File == base {
			return s.Code
		}
	}
	return ""
}

// ListSources inspects the cache directory and reports live presence, size, and modification time.
func (d *DB) ListSources() []SourceMeta {
	out := ManagedSourceFiles()
	if d == nil || d.cacheDir == "" {
		return out
	}
	for i := range out {
		p := filepath.Join(d.cacheDir, out[i].File)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			out[i].Exists = true
			out[i].Bytes = st.Size()
			out[i].UpdatedAt = st.ModTime().UTC().Format(time.RFC3339)
		}
	}
	return out
}

// RefreshSource re-downloads either a single source code or "all" managed IP/ASN sources.
func (d *DB) RefreshSource(ctx context.Context, code string) (map[string]string, error) {
	if d == nil {
		return nil, errors.New("asn database unavailable")
	}
	d.openCached()
	if !d.refreshMu.TryLock() {
		return nil, errors.New("IP cache busy")
	}
	defer d.refreshMu.Unlock()
	runOne := func(c string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch c {
		case "ip2asn":
			return d.Refresh(ctx)
		case "bgp_asns":
			return d.RefreshASNCatalog(ctx)
		case "ripe_ipmap":
			return d.RefreshIPMap(ctx)
		case "dbip":
			return d.RefreshDBIP(ctx)
		case "geolite_city":
			return d.refreshRemoteMMDB(ctx, geoLiteCityURL, geoLiteCityFile, maxGeoLiteCity, &d.geoCity)
		case "geolite_asn":
			return d.refreshRemoteMMDB(ctx, geoLiteASNURL, geoLiteASNFile, maxGeoLiteASN, &d.geoASN)
		case "merged_ip":
			return d.refreshRemoteMMDB(ctx, mergedIPURL, mergedIPFile, maxMergedIP, &d.mergedIP)
		default:
			return errors.New("unknown asn source: " + c)
		}
	}
	results := make(map[string]string)
	if code == "" || code == "all" {
		var firstErr error
		for _, s := range managedSources {
			if err := runOne(s.Code); err != nil {
				results[s.Code] = err.Error()
				if firstErr == nil {
					firstErr = err
				}
			} else {
				results[s.Code] = "ok"
			}
		}
		return results, firstErr
	}
	if err := runOne(code); err != nil {
		results[code] = err.Error()
		return results, err
	}
	results[code] = "ok"
	return results, nil
}

// RemoveSourceFile releases any open reader handle (important on Windows) and removes the cache file.
func (d *DB) RemoveSourceFile(code string) error {
	if d == nil || d.cacheDir == "" {
		return errors.New("asn database unavailable")
	}
	if !d.refreshMu.TryLock() {
		return errors.New("IP cache busy")
	}
	defer d.refreshMu.Unlock()
	var fileName string
	for _, s := range managedSources {
		if s.Code == code {
			fileName = s.File
			break
		}
	}
	if fileName == "" {
		return errors.New("unknown asn source: " + code)
	}
	d.mu.Lock()
	var toClose *mmdbReader
	switch code {
	case "ip2asn":
		if d.tbl != nil {
			d.tbl.Close()
			d.tbl = nil
		}
	case "bgp_asns":
		if d.asns != nil {
			d.asns.Close()
			d.asns = nil
		}
	case "ripe_ipmap":
		if d.ipmap != nil {
			d.ipmap.Close()
			d.ipmap = nil
		}
	case "dbip":
		toClose, d.dbip = d.dbip, nil
	case "geolite_city":
		toClose, d.geoCity = d.geoCity, nil
	case "geolite_asn":
		toClose, d.geoASN = d.geoASN, nil
	case "merged_ip":
		toClose, d.mergedIP = d.mergedIP, nil
	}
	d.mu.Unlock()
	if toClose != nil {
		toClose.close()
	}
	if code == "ip2asn" || code == "ripe_ipmap" || code == "bgp_asns" {
		if err := os.Remove(filepath.Join(d.cacheDir, fileName+".sqlite")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	err := os.Remove(filepath.Join(d.cacheDir, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
