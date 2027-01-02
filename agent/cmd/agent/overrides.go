package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"moshiro-agent/internal/enroll"
)

const overrideName = "moshiro-agent.json"
const overrideLimit = 16 << 10

// Only network settings are overridable. Never turn JSON keys into arbitrary flags.
type overrides struct {
	present bool
	proxy   *string
	mirror  string
	api     string
	listen  string
}

func localOverrides() (overrides, error) {
	exe, err := os.Executable()
	if err != nil {
		return overrides{}, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return overrides{}, err
	}
	return readOverrides(filepath.Join(filepath.Dir(exe), overrideName))
}

func readOverrides(path string) (overrides, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return overrides{}, nil
	}
	if err != nil {
		return overrides{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > overrideLimit {
		return overrides{}, errors.New("只允许不超过 16 KiB 的普通文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return overrides{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !trustedOverride(f, actual) {
		return overrides{}, errors.New("文件所有者或写入权限不安全")
	}
	b, err := io.ReadAll(io.LimitReader(f, overrideLimit+1))
	if err != nil || len(b) > overrideLimit {
		return overrides{}, errors.New("无法读取配置或配置过大")
	}
	return decodeOverrides(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}))
}

func decodeOverrides(data []byte) (overrides, error) {
	var out overrides
	d := json.NewDecoder(bytes.NewReader(data))
	bad := errors.New("配置必须为单个 JSON 对象，键名不可重复，值必须是字符串")
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return overrides{}, bad
	}
	seen := make(map[string]bool)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return overrides{}, bad
		}
		seen[key] = true
		val, err := d.Token()
		s, ok := val.(string)
		if err != nil || !ok {
			return overrides{}, bad
		}
		s = strings.TrimSpace(s)
		switch key {
		case "backend-proxy":
			if s == "off" {
				s = ""
			}
			if _, err := enroll.BackendTransport(s); err != nil {
				return overrides{}, err
			}
			out.proxy = &s
		case "listen":
			addr, err := netip.ParseAddrPort(s)
			if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
				return overrides{}, errors.New("listen 必须是环回 IP 和有效端口")
			}
			out.listen = s
		case "github-mirror", "update-api":
			if key == "github-mirror" && s == "off" {
				out.mirror = "off"
				continue
			}
			u, err := url.Parse(s)
			if err != nil || !validBackend(s) || u.Scheme != "https" || u.ForceQuery || strings.Contains(s, "#") {
				return overrides{}, fmt.Errorf("%s 需要不含凭据的 HTTPS 地址", key)
			}
			if key == "github-mirror" {
				out.mirror = s
			} else {
				out.api = s
			}
		default:
			return overrides{}, errors.New("仅允许 backend-proxy、github-mirror、update-api 和 listen")
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return overrides{}, bad
	}
	if _, err := d.Token(); err != io.EOF {
		return overrides{}, bad
	}
	out.present = true
	return out, nil
}
