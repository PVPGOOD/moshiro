package asn

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	dbipFile        = "dbip-city-lite.mmdb"
	dbipURLTemplate = "https://download.db-ip.com/free/dbip-city-lite-%04d-%02d.mmdb.gz"
	dbipRefresh     = 30 * 24 * time.Hour
	maxDBIPDownload = 128 << 20 // 128 MiB gzip cap
	maxDBIPUnzipped = 256 << 20 // 256 MiB decompressed cap
)

func (d *DB) loadDBIPFromDisk() {
	if d.cacheDir == "" {
		return
	}
	p := filepath.Join(d.cacheDir, dbipFile)
	if err := d.LoadDBIPFile(p); err == nil {
		d.log.Info("loaded cached db-ip city lite database", "file", dbipFile)
	}
}

// LoadDBIPFile opens an uncompressed DB-IP City Lite MMDB file from disk.
func (d *DB) LoadDBIPFile(path string) error {
	r, err := openMMDBFile(path)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.dbip
	d.dbip = r
	d.mu.Unlock()
	if prev != nil {
		prev.close()
	}
	return nil
}

func (d *DB) refreshDBIPIfNeeded(ctx context.Context) {
	if d.cacheDir == "" {
		return
	}
	target := filepath.Join(d.cacheDir, dbipFile)
	if st, err := os.Stat(target); err == nil && time.Since(st.ModTime()) < dbipRefresh {
		return
	}
	if err := d.RefreshDBIP(ctx); err != nil && ctx.Err() == nil {
		d.log.Warn("db-ip city lite refresh failed", "error", err)
	}
}

// RefreshDBIP downloads the current month's DB-IP City Lite MMDB (falling back to previous month),
// decompresses it atomically into cacheDir, and swaps the disk-backed reader.
func (d *DB) RefreshDBIP(ctx context.Context) error {
	if err := os.MkdirAll(d.cacheDir, 0o700); err != nil {
		return err
	}
	now := time.Now().UTC()
	prev := now.AddDate(0, -1, 0)
	candidates := []string{
		fmt.Sprintf(dbipURLTemplate, now.Year(), int(now.Month())),
		fmt.Sprintf(dbipURLTemplate, prev.Year(), int(prev.Month())),
	}
	target := filepath.Join(d.cacheDir, dbipFile)
	var lastErr error
	for _, rawURL := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", defaultHTTPUserAgent)
		dlClient := &http.Client{Timeout: 2 * time.Minute}
		resp, err := dlClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, rawURL)
			continue
		}
		gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxDBIPDownload))
		if err != nil {
			resp.Body.Close()
			lastErr = err
			continue
		}
		tmp := target + ".tmp"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			gz.Close()
			resp.Body.Close()
			return err
		}
		n, copyErr := io.Copy(f, io.LimitReader(gz, maxDBIPUnzipped))
		closeGz := gz.Close()
		closeFile := f.Close()
		resp.Body.Close()
		if copyErr != nil || closeGz != nil || closeFile != nil || n < 1024*1024 {
			_ = os.Remove(tmp)
			if copyErr != nil {
				lastErr = copyErr
			} else if closeGz != nil {
				lastErr = closeGz
			} else if closeFile != nil {
				lastErr = closeFile
			} else {
				lastErr = fmt.Errorf("downloaded db-ip mmdb too small: %d bytes", n)
			}
			continue
		}
		if err := d.swapMMDBFile(tmp, target, &d.dbip); err != nil {
			lastErr = err
			continue
		}
		d.log.Info("refreshed db-ip city lite database", "bytes", n)
		return nil
	}
	if lastErr == nil {
		lastErr = io.ErrUnexpectedEOF
	}
	return lastErr
}

func (d *DB) lookupDBIPRaw(addr netip.Addr) (Region, bool) {
	d.mu.RLock()
	r := d.dbip
	d.mu.RUnlock()
	if r == nil {
		return Region{}, false
	}
	m, ok := r.lookupMap(addr)
	if !ok {
		return Region{}, false
	}
	reg, _, ok := extractMMDBCity(m, "dbip-lite", false)
	return reg, ok
}

// lookupDBIPRegion looks up non-backbone IPs in the disk-backed DB-IP City Lite MMDB.
func (d *DB) lookupDBIPRegion(rawIP string) (Region, bool) {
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
	if rs, ok := d.getCachedRIPEStat(rawIP); ok && rs.IsBackbone {
		return Region{}, false
	}
	return d.lookupDBIPRaw(addr)
}
