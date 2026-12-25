package asn

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	dbipFile        = "dbip-city-lite.mmdb"
	dbipURLTemplate = "https://download.db-ip.com/free/dbip-city-lite-%04d-%02d.mmdb.gz"
	dbipRefresh     = 30 * 24 * time.Hour
	maxDBIPDownload = 128 << 20 // 128 MiB gzip cap
	maxDBIPUnzipped = 256 << 20 // 256 MiB decompressed cap
)

// mmdbReader is a minimal, zero-dependency, disk-backed MaxMind DB (MMDB) reader.
// It uses os.File.ReadAt so the database stays on disk instead of occupying ~125 MiB of Go heap.
type mmdbReader struct {
	mu         sync.RWMutex
	file       *os.File
	nodeCount  int
	recordSize int
	nodeBytes  int
	dataStart  int64
}

var mmdbMetadataMarker = []byte("\xab\xcd\xefMaxMind.com")

func openMMDBFile(path string) (*mmdbReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	tailSize := int64(128 << 10)
	if st.Size() < tailSize {
		tailSize = st.Size()
	}
	tail := make([]byte, tailSize)
	if _, err := f.ReadAt(tail, st.Size()-tailSize); err != nil {
		f.Close()
		return nil, err
	}
	idx := bytes.LastIndex(tail, mmdbMetadataMarker)
	if idx < 0 {
		f.Close()
		return nil, fmt.Errorf("mmdb metadata marker not found in %s", path)
	}
	metaStart := st.Size() - tailSize + int64(idx) + int64(len(mmdbMetadataMarker))
	r := &mmdbReader{file: f, dataStart: metaStart}
	meta, _, err := r.decode(metaStart, metaStart)
	if err != nil {
		f.Close()
		return nil, err
	}
	mm, ok := meta.(map[string]any)
	if !ok {
		f.Close()
		return nil, fmt.Errorf("invalid mmdb metadata")
	}
	nc, ok1 := mm["node_count"].(uint64)
	rs, ok2 := mm["record_size"].(uint64)
	if !ok1 || !ok2 || nc == 0 || (rs != 24 && rs != 28 && rs != 32) {
		f.Close()
		return nil, fmt.Errorf("unsupported mmdb geometry: nodes=%v record_size=%v", mm["node_count"], mm["record_size"])
	}
	r.nodeCount = int(nc)
	r.recordSize = int(rs)
	r.nodeBytes = r.recordSize * 2 / 8
	r.dataStart = int64(r.nodeCount)*int64(r.nodeBytes) + 16
	return r, nil
}

func (r *mmdbReader) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

func (r *mmdbReader) readBytes(off int64, buf []byte) error {
	_, err := r.file.ReadAt(buf, off)
	return err
}

func (r *mmdbReader) readNode(node, bit int) (int, error) {
	var buf [8]byte
	off := int64(node) * int64(r.nodeBytes)
	if err := r.readBytes(off, buf[:r.nodeBytes]); err != nil {
		return 0, err
	}
	switch r.recordSize {
	case 24:
		if bit == 0 {
			return int(buf[0])<<16 | int(buf[1])<<8 | int(buf[2]), nil
		}
		return int(buf[3])<<16 | int(buf[4])<<8 | int(buf[5]), nil
	case 28:
		mid := int(buf[3])
		if bit == 0 {
			return ((mid & 0xf0) << 20) | int(buf[0])<<16 | int(buf[1])<<8 | int(buf[2]), nil
		}
		return ((mid & 0x0f) << 24) | int(buf[4])<<16 | int(buf[5])<<8 | int(buf[6]), nil
	case 32:
		if bit == 0 {
			return int(binary.BigEndian.Uint32(buf[0:4])), nil
		}
		return int(binary.BigEndian.Uint32(buf[4:8])), nil
	default:
		return 0, fmt.Errorf("unsupported record size %d", r.recordSize)
	}
}

func (r *mmdbReader) lookup(addr netip.Addr) (Region, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.file == nil {
		return Region{}, false
	}
	b := addr.As16()
	node := 0
	for i := 0; i < 128 && node < r.nodeCount; i++ {
		bit := int((b[i/8] >> uint(7-i%8)) & 1)
		next, err := r.readNode(node, bit)
		if err != nil {
			return Region{}, false
		}
		node = next
	}
	if node <= r.nodeCount {
		return Region{}, false
	}
	off := int64(node-r.nodeCount) - 16 + r.dataStart
	val, _, err := r.decode(off, r.dataStart)
	if err != nil {
		return Region{}, false
	}
	m, ok := val.(map[string]any)
	if !ok {
		return Region{}, false
	}
	var country, cc, province, city string
	if c, ok := m["country"].(map[string]any); ok {
		cc, _ = c["iso_code"].(string)
		country = pickMMDBName(c)
	}
	if ss, ok := m["subdivisions"].([]any); ok && len(ss) > 0 {
		if s0, ok := ss[0].(map[string]any); ok {
			province = pickMMDBName(s0)
		}
	}
	if c, ok := m["city"].(map[string]any); ok {
		city = pickMMDBName(c)
	}
	reg := Region{
		Country:     country,
		CountryCode: cc,
		Province:    province,
		City:        city,
		Label:       formatRegionLabel(country, province, city),
		Source:      "dbip-lite",
	}
	if reg.Label == "" && reg.CountryCode == "" {
		return Region{}, false
	}
	return reg, true
}

func pickMMDBName(m map[string]any) string {
	names, ok := m["names"].(map[string]any)
	if !ok {
		return ""
	}
	if en, ok := names["en"].(string); ok && en != "" {
		return en
	}
	if zh, ok := names["zh-CN"].(string); ok && zh != "" {
		return zh
	}
	return ""
}

func (r *mmdbReader) decode(off, base int64) (any, int64, error) {
	var b1 [1]byte
	if err := r.readBytes(off, b1[:]); err != nil {
		return nil, off, err
	}
	ctrl := b1[0]
	off++
	typ := int(ctrl >> 5)
	if typ == 1 { // pointer
		pSize := int((ctrl >> 3) & 3)
		val := int64(ctrl & 7)
		var buf [4]byte
		var ptr int64
		switch pSize {
		case 0:
			if err := r.readBytes(off, buf[:1]); err != nil {
				return nil, off, err
			}
			ptr = (val << 8) + int64(buf[0])
			off++
		case 1:
			if err := r.readBytes(off, buf[:2]); err != nil {
				return nil, off, err
			}
			ptr = (val << 16) + int64(buf[0])<<8 + int64(buf[1]) + 2048
			off += 2
		case 2:
			if err := r.readBytes(off, buf[:3]); err != nil {
				return nil, off, err
			}
			ptr = (val << 24) + int64(buf[0])<<16 + int64(buf[1])<<8 + int64(buf[2]) + 526336
			off += 3
		case 3:
			if err := r.readBytes(off, buf[:4]); err != nil {
				return nil, off, err
			}
			ptr = int64(binary.BigEndian.Uint32(buf[:4]))
			off += 4
		}
		v, _, err := r.decode(base+ptr, base)
		return v, off, err
	}
	if typ == 0 {
		if err := r.readBytes(off, b1[:]); err != nil {
			return nil, off, err
		}
		typ = int(b1[0]) + 7
		off++
	}
	size := int(ctrl & 31)
	var sbuf [3]byte
	switch size {
	case 29:
		if err := r.readBytes(off, sbuf[:1]); err != nil {
			return nil, off, err
		}
		size = 29 + int(sbuf[0])
		off++
	case 30:
		if err := r.readBytes(off, sbuf[:2]); err != nil {
			return nil, off, err
		}
		size = 285 + int(sbuf[0])<<8 + int(sbuf[1])
		off += 2
	case 31:
		if err := r.readBytes(off, sbuf[:3]); err != nil {
			return nil, off, err
		}
		size = 65821 + int(sbuf[0])<<16 + int(sbuf[1])<<8 + int(sbuf[2])
		off += 3
	}
	switch typ {
	case 2: // utf8_string
		buf := make([]byte, size)
		if err := r.readBytes(off, buf); err != nil {
			return nil, off, err
		}
		return string(buf), off + int64(size), nil
	case 3, 8, 15: // double, int32, float (unused by region lookup)
		return nil, off + int64(size), nil
	case 4: // bytes
		buf := make([]byte, size)
		if err := r.readBytes(off, buf); err != nil {
			return nil, off, err
		}
		return buf, off + int64(size), nil
	case 5, 6, 9, 10: // uint16/32/64/128
		buf := make([]byte, size)
		if err := r.readBytes(off, buf); err != nil {
			return nil, off, err
		}
		var v uint64
		for _, bt := range buf {
			v = (v << 8) | uint64(bt)
		}
		return v, off + int64(size), nil
	case 7: // map
		m := make(map[string]any, size)
		for i := 0; i < size; i++ {
			k, next, err := r.decode(off, base)
			if err != nil {
				return nil, off, err
			}
			off = next
			val, next, err := r.decode(off, base)
			if err != nil {
				return nil, off, err
			}
			off = next
			if ks, ok := k.(string); ok {
				m[ks] = val
			}
		}
		return m, off, nil
	case 11: // array
		arr := make([]any, size)
		for i := 0; i < size; i++ {
			val, next, err := r.decode(off, base)
			if err != nil {
				return nil, off, err
			}
			arr[i] = val
			off = next
		}
		return arr, off, nil
	case 14: // bool
		return size != 0, off, nil
	default:
		return nil, off + int64(size), nil
	}
}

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
		req.Header.Set("User-Agent", "moshiro-backend-dbip")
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
		reader, err := openMMDBFile(tmp)
		if err != nil {
			_ = os.Remove(tmp)
			lastErr = err
			continue
		}
		reader.close()
		// Release old reader before replacing file (required on Windows).
		d.mu.Lock()
		old := d.dbip
		d.dbip = nil
		d.mu.Unlock()
		if old != nil {
			old.close()
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if err := d.LoadDBIPFile(target); err != nil {
			return err
		}
		d.log.Info("refreshed db-ip city lite database", "bytes", n)
		return nil
	}
	if lastErr == nil {
		lastErr = io.ErrUnexpectedEOF
	}
	return lastErr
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
	d.mu.RLock()
	r := d.dbip
	d.mu.RUnlock()
	if r == nil {
		return Region{}, false
	}
	return r.lookup(addr)
}
