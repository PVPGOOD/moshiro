package asn

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

const (
	ip2regionV4File = "ip2region_v4.xdb"
	ip2regionV6File = "ip2region_v6.xdb"

	ip2regionV4URL = "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb"
	ip2regionV6URL = "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb"

	ip2regionMirrorPrefix = "https://gh.qwq.lu/"
	ip2regionRefresh      = 7 * 24 * time.Hour
	maxXDBDownloadBytes   = 80 << 20 // 80 MiB safety cap
)

// Region holds parsed province/city/ISP fields from ip2region.
type Region struct {
	Country  string `json:"country,omitempty"`
	Province string `json:"province,omitempty"`
	City     string `json:"city,omitempty"`
	ISP      string `json:"isp,omitempty"`
	Label    string `json:"label,omitempty"`
}

type xdbHolder struct {
	mu       sync.Mutex
	searcher *xdb.Searcher
}

func (h *xdbHolder) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.searcher != nil {
		h.searcher.Close()
		h.searcher = nil
	}
}

func (h *xdbHolder) swap(next *xdb.Searcher) {
	h.mu.Lock()
	prev := h.searcher
	h.searcher = next
	h.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
}

func (h *xdbHolder) search(ip string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.searcher == nil {
		return "", false
	}
	raw, err := h.searcher.Search(ip)
	if err != nil || raw == "" {
		return "", false
	}
	return raw, true
}

func openVectorXDB(path string, ver *xdb.Version) (*xdb.Searcher, error) {
	vIndex, err := xdb.LoadVectorIndexFromFile(path)
	if err != nil {
		return nil, err
	}
	return xdb.NewWithVectorIndex(ver, path, vIndex)
}

// ParseRegionString parses an ip2region output line: "country|region|province|city|isp" (or v6 equivalent).
func ParseRegionString(raw string) Region {
	parts := strings.Split(strings.TrimSpace(raw), "|")
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" || s == "0" || strings.EqualFold(s, "none") {
			return ""
		}
		return s
	}
	var r Region
	if len(parts) >= 1 {
		r.Country = norm(parts[0])
	}
	if len(parts) >= 5 {
		r.Province = norm(parts[2])
		r.City = norm(parts[3])
		r.ISP = norm(parts[4])
	} else if len(parts) == 4 {
		r.Province = norm(parts[1])
		r.City = norm(parts[2])
		r.ISP = norm(parts[3])
	}
	var labelParts []string
	for _, seg := range []string{r.Country, r.Province, r.City, r.ISP} {
		if seg == "" {
			continue
		}
		if len(labelParts) > 0 && labelParts[len(labelParts)-1] == seg {
			continue
		}
		labelParts = append(labelParts, seg)
	}
	r.Label = strings.Join(labelParts, " ")
	return r
}

func (d *DB) loadIP2RegionFromDisk() {
	if d.cacheDir == "" {
		return
	}
	for _, item := range []struct {
		file   string
		ver    *xdb.Version
		holder *xdbHolder
	}{
		{ip2regionV4File, xdb.IPv4, &d.xdbV4},
		{ip2regionV6File, xdb.IPv6, &d.xdbV6},
	} {
		p := filepath.Join(d.cacheDir, item.file)
		if s, err := openVectorXDB(p, item.ver); err == nil {
			item.holder.swap(s)
			d.log.Info("loaded cached ip2region database", "file", item.file)
		}
	}
}

func (d *DB) refreshIP2RegionIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	for _, item := range []struct {
		file   string
		url    string
		ver    *xdb.Version
		holder *xdbHolder
	}{
		{ip2regionV4File, ip2regionV4URL, xdb.IPv4, &d.xdbV4},
		{ip2regionV6File, ip2regionV6URL, xdb.IPv6, &d.xdbV6},
	} {
		target := filepath.Join(d.cacheDir, item.file)
		if st, err := os.Stat(target); err == nil && time.Since(st.ModTime()) < ip2regionRefresh {
			continue
		}
		if err := d.downloadAndSwapXDB(ctx, item.url, target, item.ver, item.holder); err != nil && ctx.Err() == nil {
			d.log.Warn("ip2region refresh failed", "file", item.file, "error", err)
		}
	}
}

func (d *DB) downloadAndSwapXDB(ctx context.Context, rawURL, target string, ver *xdb.Version, holder *xdbHolder) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	candidates := []string{ip2regionMirrorPrefix + rawURL, rawURL}
	var lastErr error
	for _, candidate := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "moshiro-backend-ip2region")
		resp, err := d.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, candidate)
			continue
		}
		tmp := target + ".tmp"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			resp.Body.Close()
			return err
		}
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxXDBDownloadBytes))
		closeErr := f.Close()
		resp.Body.Close()
		if copyErr != nil || closeErr != nil || n < 1024 {
			_ = os.Remove(tmp)
			if copyErr != nil {
				lastErr = copyErr
			} else if closeErr != nil {
				lastErr = closeErr
			} else {
				lastErr = fmt.Errorf("downloaded xdb too small: %d bytes", n)
			}
			continue
		}
		if err := xdb.VerifyFromFile(tmp); err != nil {
			_ = os.Remove(tmp)
			lastErr = err
			continue
		}
		// Close old searcher before replacing file on Windows.
		holder.close()
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		s, err := openVectorXDB(target, ver)
		if err != nil {
			return err
		}
		holder.swap(s)
		d.log.Info("refreshed ip2region database", "file", filepath.Base(target), "bytes", n)
		return nil
	}
	if lastErr == nil {
		lastErr = io.ErrUnexpectedEOF
	}
	return lastErr
}

// LookupRegion resolves province/city/ISP from the runtime-downloaded ip2region xdb files.
func (d *DB) LookupRegion(rawIP string) (Region, bool) {
	if d == nil {
		return Region{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return Region{}, false
	}
	addr = addr.Unmap()
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return Region{}, false
	}
	var raw string
	var ok bool
	if addr.Is4() {
		raw, ok = d.xdbV4.search(addr.String())
	} else {
		raw, ok = d.xdbV6.search(addr.String())
	}
	if !ok {
		return Region{}, false
	}
	r := ParseRegionString(raw)
	if r.Label == "" {
		return Region{}, false
	}
	return r, true
}

// Close releases open ip2region xdb file handles.
func (d *DB) Close() {
	if d == nil {
		return
	}
	d.xdbV4.close()
	d.xdbV6.close()
}

var _ = slog.Default
