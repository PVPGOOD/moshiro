package asn

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
)

const (
	defaultGitHubMirror  = "https://gh.qwq.lu/"
	defaultHTTPUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// mmdbReader is a minimal, zero-dependency, disk-backed MaxMind DB (MMDB) reader.
// It uses os.File.ReadAt so large databases stay on disk instead of occupying Go heap.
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

func (r *mmdbReader) lookupMap(addr netip.Addr) (map[string]any, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.file == nil {
		return nil, false
	}
	b := addr.As16()
	node := 0
	for i := 0; i < 128 && node < r.nodeCount; i++ {
		bit := int((b[i/8] >> uint(7-i%8)) & 1)
		next, err := r.readNode(node, bit)
		if err != nil {
			return nil, false
		}
		node = next
	}
	if node <= r.nodeCount {
		return nil, false
	}
	off := int64(node-r.nodeCount) - 16 + r.dataStart
	val, _, err := r.decode(off, r.dataStart)
	if err != nil {
		return nil, false
	}
	m, ok := val.(map[string]any)
	return m, ok
}

func (r *mmdbReader) decode(off, base int64) (any, int64, error) {
	// Share a budget across nested values, including repeated pointer targets.
	budget := 1 << 20
	return r.decodeValue(off, base, 0, &budget)
}

func (r *mmdbReader) decodeValue(off, base int64, depth int, budget *int) (any, int64, error) {
	*budget -= 32
	if depth >= 32 || *budget < 0 {
		return nil, off, fmt.Errorf("mmdb record too complex")
	}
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
		v, _, err := r.decodeValue(base+ptr, base, depth+1, budget)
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
	cost := size
	if typ == 7 || typ == 11 {
		cost *= 64
	}
	if cost > *budget {
		return nil, off, fmt.Errorf("mmdb record too large")
	}
	*budget -= cost
	switch typ {
	case 2: // utf8_string
		buf := make([]byte, size)
		if err := r.readBytes(off, buf); err != nil {
			return nil, off, err
		}
		return string(buf), off + int64(size), nil
	case 3, 8, 15: // double, int32, float (unused by region/asn lookup)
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
			k, next, err := r.decodeValue(off, base, depth+1, budget)
			if err != nil {
				return nil, off, err
			}
			off = next
			val, next, err := r.decodeValue(off, base, depth+1, budget)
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
			val, next, err := r.decodeValue(off, base, depth+1, budget)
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

type mmdbCityMeta struct {
	RegisteredCountryCode string
	AccuracyRadiusKM      int
	HasSubOrCity          bool
	Flags                 []string
}

func pickMMDBName(m map[string]any, preferZH bool) string {
	names, ok := m["names"].(map[string]any)
	if !ok {
		return ""
	}
	if preferZH {
		if zh, ok := names["zh-CN"].(string); ok && zh != "" {
			return zh
		}
		if en, ok := names["en"].(string); ok && en != "" {
			return en
		}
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

func extractMMDBCity(m map[string]any, source string, preferZH bool) (Region, mmdbCityMeta, bool) {
	if m == nil {
		return Region{}, mmdbCityMeta{}, false
	}
	var meta mmdbCityMeta
	var country, cc, province, city string
	if c, ok := m["country"].(map[string]any); ok {
		cc, _ = c["iso_code"].(string)
		cc = strings.ToUpper(strings.TrimSpace(cc))
		country = pickMMDBName(c, preferZH)
	}
	if rc, ok := m["registered_country"].(map[string]any); ok {
		if rcc, ok := rc["iso_code"].(string); ok {
			meta.RegisteredCountryCode = strings.ToUpper(strings.TrimSpace(rcc))
		}
	}
	if ss, ok := m["subdivisions"].([]any); ok && len(ss) > 0 {
		if s0, ok := ss[0].(map[string]any); ok {
			province = pickMMDBName(s0, preferZH)
		}
	}
	cityEN := ""
	if c, ok := m["city"].(map[string]any); ok {
		cityEN = pickMMDBName(c, false)
		city = pickMMDBName(c, preferZH)
	}
	if loc, ok := m["location"].(map[string]any); ok {
		if rad, ok := loc["accuracy_radius"].(uint64); ok && rad > 0 {
			meta.AccuracyRadiusKM = int(rad)
		}
	}
	meta.HasSubOrCity = province != "" || city != ""
	meta.Flags = extractMMDBProxyFlags(m)

	reg := Region{
		Country:          country,
		CountryCode:      cc,
		Province:         province,
		City:             city,
		cityEN:           cityEN,
		Label:            formatRegionLabel(country, province, city),
		Source:           source,
		AccuracyRadiusKM: meta.AccuracyRadiusKM,
		NetworkFlags:     meta.Flags,
	}
	if reg.Label == "" && reg.CountryCode == "" && meta.RegisteredCountryCode == "" {
		return Region{}, meta, false
	}
	return reg, meta, true
}

func extractMMDBASN(m map[string]any, source string) (Info, bool) {
	if m == nil {
		return Info{}, false
	}
	target := m
	if nested, ok := m["asn"].(map[string]any); ok {
		target = nested
	}
	num, _ := target["autonomous_system_number"].(uint64)
	org, _ := target["autonomous_system_organization"].(string)
	org = strings.TrimSpace(org)
	if num == 0 {
		return Info{}, false
	}
	cc := ""
	if c, ok := m["country"].(map[string]any); ok {
		cc, _ = c["iso_code"].(string)
		cc = strings.ToUpper(strings.TrimSpace(cc))
	}
	return Info{
		ASN:     fmt.Sprintf("AS%d", num),
		Carrier: org,
		Org:     org,
		Country: cc,
		Source:  source,
	}, true
}

func extractMMDBProxyFlags(m map[string]any) []string {
	p, ok := m["proxy"].(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	for _, key := range []string{"is_cdn", "is_hosting", "is_proxy", "is_vpn", "is_tor", "is_school", "is_anonymous"} {
		if b, _ := p[key].(bool); b {
			out = append(out, strings.TrimPrefix(key, "is_"))
		}
	}
	return out
}

func hasFlag(flags []string, want string) bool {
	for _, f := range flags {
		if f == want {
			return true
		}
	}
	return false
}

func normalizeGitHubMirror(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return defaultGitHubMirror
	}
	switch strings.ToLower(s) {
	case "none", "off", "false", "0":
		return ""
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		s = "https://" + s
	}
	if !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

func githubCandidates(rawURL string) []string {
	prefix := normalizeGitHubMirror(os.Getenv("MOSHIRO_GITHUB_MIRROR"))
	if prefix == "" || !strings.HasPrefix(rawURL, "https://github.com/") {
		return []string{rawURL}
	}
	return []string{prefix + rawURL, rawURL}
}

func downloadFileWithMirror(ctx context.Context, client *http.Client, rawURL, userAgent, tmpPath string, maxBytes, minBytes int64) (int64, error) {
	candidates := githubCandidates(rawURL)
	var lastErr error
	for _, target := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, target)
			continue
		}
		f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			resp.Body.Close()
			return 0, err
		}
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxBytes))
		closeErr := f.Close()
		resp.Body.Close()
		if copyErr != nil || closeErr != nil || n < minBytes {
			_ = os.Remove(tmpPath)
			if copyErr != nil {
				lastErr = copyErr
			} else if closeErr != nil {
				lastErr = closeErr
			} else {
				lastErr = fmt.Errorf("downloaded file too small from %s: %d bytes", target, n)
			}
			continue
		}
		return n, nil
	}
	if lastErr == nil {
		lastErr = io.ErrUnexpectedEOF
	}
	return 0, lastErr
}

// swapMMDBFile releases the previous reader before renaming (required on Windows), then reopens target.
func (d *DB) swapMMDBFile(tmpPath, targetPath string, field **mmdbReader) error {
	probe, err := openMMDBFile(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	probe.close()

	d.mu.Lock()
	old := *field
	*field = nil
	d.mu.Unlock()
	if old != nil {
		old.close()
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	next, err := openMMDBFile(targetPath)
	if err != nil {
		return err
	}
	d.mu.Lock()
	*field = next
	d.mu.Unlock()
	return nil
}
