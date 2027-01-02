package asn

import (
	"context"
	"encoding/csv"
	"io"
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

func (d *DB) RefreshASNCatalog(ctx context.Context) error {
	return d.downloadIndex(ctx, catalog, asnCatalogDefaultURL, maxASNCatalogBytes)
}

func (d *DB) LoadASNCatalogCSV(r io.Reader) error {
	return d.buildIndex(context.Background(), catalog, r, "", "")
}

// bgp.tools/asns.csv columns: asn,name,class,cc
func scanCatalog(r io.Reader, put func(...any) error) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	first := true
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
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
		if err := put(asn, name, class, cc); err != nil {
			return err
		}
	}
	return nil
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
	defer d.mu.RUnlock()
	if d.asns == nil {
		return ASNMeta{}, false
	}
	var meta ASNMeta
	err := d.asns.QueryRow("SELECT name,class,cc FROM catalog WHERE asn=?", asn).Scan(&meta.Name, &meta.Class, &meta.CC)
	return meta, err == nil
}
