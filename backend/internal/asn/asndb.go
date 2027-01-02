package asn

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	asnCatalogFile       = "bgp-tools-asns.csv"
	asnCatalogDefaultURL = "https://bgp.tools/asns.csv"
	asnCatalogRefresh    = 24 * time.Hour
	maxASNCatalogBytes   = 24 << 20 // 24 MiB safety cap
)

// ASNMeta describes an autonomous system from the daily bgp.tools/asns.csv directory.
type ASNMeta struct {
	Name  string
	Class string
	CC    string
}

func (d *DB) loadASNCatalogFromDisk() {
	if d.cacheDir == "" {
		return
	}
	p := filepath.Join(d.cacheDir, asnCatalogFile)
	if err := d.LoadASNCatalogFile(p); err == nil {
		d.mu.RLock()
		n := len(d.asns)
		d.mu.RUnlock()
		d.log.Info("loaded cached bgp.tools asn catalog", "entries", n)
	}
}

func (d *DB) refreshASNCatalogIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	target := filepath.Join(d.cacheDir, asnCatalogFile)
	if st, err := os.Stat(target); err == nil && time.Since(st.ModTime()) < asnCatalogRefresh {
		return
	}
	if err := d.RefreshASNCatalog(ctx); err != nil && ctx.Err() == nil {
		d.log.Warn("bgp.tools asn catalog refresh failed", "error", err)
	}
}

// RefreshASNCatalog downloads https://bgp.tools/asns.csv, atomically caches it in cacheDir, and swaps it into memory.
func (d *DB) RefreshASNCatalog(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asnCatalogDefaultURL, nil)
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
		return fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, asnCatalogDefaultURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxASNCatalogBytes))
	if err != nil {
		return err
	}
	parsed, err := parseASNCatalogCSV(strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	if len(parsed) < 1000 {
		return fmt.Errorf("bgp.tools asn catalog too small: %d entries", len(parsed))
	}
	if d.cacheDir != "" {
		if err := os.MkdirAll(d.cacheDir, 0o700); err == nil {
			target := filepath.Join(d.cacheDir, asnCatalogFile)
			tmp := target + ".tmp"
			if writeErr := os.WriteFile(tmp, data, 0o600); writeErr == nil {
				_ = os.Rename(tmp, target)
			}
		}
	}
	d.mu.Lock()
	d.asns = parsed
	d.mu.Unlock()
	d.log.Info("refreshed bgp.tools asn catalog", "bytes", len(data), "entries", len(parsed))
	return nil
}

// LoadASNCatalogFile loads a local bgp.tools asns.csv file into memory.
func (d *DB) LoadASNCatalogFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	parsed, err := parseASNCatalogCSV(f)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.asns = parsed
	d.mu.Unlock()
	return nil
}

// LoadASNCatalogCSV parses raw bgp.tools asns.csv data (useful for tests).
func (d *DB) LoadASNCatalogCSV(r io.Reader) error {
	parsed, err := parseASNCatalogCSV(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.asns = parsed
	d.mu.Unlock()
	return nil
}

// bgp.tools/asns.csv columns: asn,name,class,cc
func parseASNCatalogCSV(r io.Reader) (map[string]ASNMeta, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	out := make(map[string]ASNMeta, 130_000)
	first := true
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if first {
			first = false
			if len(rec) > 0 && strings.EqualFold(strings.TrimSpace(rec[0]), "asn") {
				continue
			}
		}
		if len(rec) < 2 {
			continue
		}
		asn := normalizeASN(rec[0])
		if asn == "" {
			continue
		}
		name := strings.TrimSpace(rec[1])
		class := ""
		cc := ""
		if len(rec) >= 3 {
			c := strings.TrimSpace(rec[2])
			if c != "" && !strings.EqualFold(c, "Unknown") {
				class = c
			}
		}
		if len(rec) >= 4 {
			cc = strings.ToUpper(strings.TrimSpace(rec[3]))
		}
		if name == "" && class == "" {
			continue
		}
		out[asn] = ASNMeta{Name: name, Class: class, CC: cc}
	}
	return out, nil
}

// LookupASNMeta returns the upstream operator name, network class (e.g. T1, Carrier, Content), and registered country for an ASN.
func (d *DB) LookupASNMeta(rawASN string) (ASNMeta, bool) {
	if d == nil {
		return ASNMeta{}, false
	}
	asn := normalizeASN(rawASN)
	if asn == "" {
		return ASNMeta{}, false
	}
	d.activate()
	d.mu.RLock()
	meta, ok := d.asns[asn]
	d.mu.RUnlock()
	return meta, ok
}
