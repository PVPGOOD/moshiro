//go:build linux

package ops

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var monitoredServices = []string{
	"ssh", "sshd", "docker", "podman", "nginx", "caddy", "fail2ban", "moshiro-agent",
}

func collectAuthDelta(offsets map[string]int64, minTS int64) *AuthMinute {
	paths := []string{"/var/log/auth.log", "/var/log/secure"}
	var path string
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			path = p
			break
		}
	}
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	prev, seen := offsets[path]
	if !seen {
		// On first run start at EOF so we don't replay weeks of historical auth.log into a single minute bucket.
		offsets[path] = st.Size()
		return nil
	}
	if st.Size() < prev {
		prev = 0
	}
	if st.Size() == prev {
		return nil
	}
	if _, err := f.Seek(prev, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 512*1024))
	if err != nil {
		return nil
	}
	offsets[path] = prev + int64(len(data))

	var m AuthMinute
	m.TS = minTS
	topIPs := make(map[string]int)
	topUsers := make(map[string]int)
	for _, line := range strings.Split(string(data), "\n") {
		ev, ip, user := ParseAuthLine(line)
		switch ev {
		case "ssh_failed":
			m.SSHFailed++
			if ip != "" {
				topIPs[ip]++
			}
			if user != "" {
				topUsers[user]++
			}
		case "ssh_accepted":
			m.SSHAccepted++
			if ip != "" {
				topIPs[ip]++
			}
			if user != "" {
				topUsers[user]++
			}
		case "sudo":
			m.SudoCount++
		}
	}
	if m.SSHFailed == 0 && m.SSHAccepted == 0 && m.SudoCount == 0 {
		return nil
	}
	if len(topIPs) > 0 {
		m.TopIPs = topNCounts(topIPs, 8)
	}
	if len(topUsers) > 0 {
		m.TopUsers = topNCounts(topUsers, 5)
	}
	return &m
}

func topNCounts(in map[string]int, limit int) map[string]int {
	if len(in) <= limit {
		return in
	}
	out := make(map[string]int, limit)
	for i := 0; i < limit; i++ {
		bestK := ""
		bestV := -1
		for k, v := range in {
			if _, used := out[k]; used {
				continue
			}
			if v > bestV {
				bestK, bestV = k, v
			}
		}
		if bestK == "" {
			break
		}
		out[bestK] = bestV
	}
	return out
}

func collectDriftState(ctx context.Context) (ports, services, hashes map[string]string) {
	ports = readListeningPorts()
	services = readServiceStates(ctx)
	hashes = readCriticalFileHashes()
	return ports, services, hashes
}

func readListeningPorts() map[string]string {
	out := make(map[string]string)
	files := []struct {
		proto string
		path  string
		state string
	}{
		{"tcp", "/proc/net/tcp", "0A"},
		{"tcp6", "/proc/net/tcp6", "0A"},
		{"udp", "/proc/net/udp", "07"},
		{"udp6", "/proc/net/udp6", "07"},
	}
	for _, spec := range files {
		f, err := os.Open(spec.path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		first := true
		for sc.Scan() {
			if first {
				first = false
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) < 4 || fields[3] != spec.state {
				continue
			}
			parts := strings.Split(fields[1], ":")
			if len(parts) != 2 {
				continue
			}
			port, err := strconv.ParseUint(parts[1], 16, 16)
			if err != nil || port == 0 {
				continue
			}
			key := fmt.Sprintf("%s:%d", spec.proto, port)
			addr := parts[0]
			scope := "local"
			if addr == "00000000" || addr == "00000000000000000000000000000000" {
				scope = "all"
			}
			out[key] = scope
		}
		f.Close()
	}
	return out
}

func readServiceStates(ctx context.Context) map[string]string {
	out := make(map[string]string)
	if _, err := exec.LookPath("systemctl"); err != nil {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, svc := range monitoredServices {
		b, err := exec.CommandContext(cctx, "systemctl", "is-active", svc).Output()
		st := strings.TrimSpace(string(b))
		if err != nil && (st == "" || st == "unknown") {
			continue
		}
		if st != "" {
			out[svc] = st
		}
	}
	return out
}

func readCriticalFileHashes() map[string]string {
	out := make(map[string]string)
	for _, p := range []string{
		"/etc/ssh/sshd_config",
		"/etc/crontab",
		"/etc/hosts",
		"/etc/sudoers",
	} {
		if h := hashFileSHA256(p); h != "" {
			out[p] = h
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		ak := filepath.Join(home, ".ssh", "authorized_keys")
		if h := hashFileSHA256(ak); h != "" {
			out[ak] = h
		}
	}
	if entries, err := os.ReadDir("/etc/sudoers.d"); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			p := filepath.Join("/etc/sudoers.d", e.Name())
			if h := hashFileSHA256(p); h != "" {
				out[p] = h
			}
		}
	}
	return out
}

func collectKernelEvents(ctx context.Context, seen map[string]bool, nowTS int64) []KernelEvent {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var raw []byte
	if p, err := exec.LookPath("journalctl"); err == nil {
		raw, _ = exec.CommandContext(cctx, p, "-k", "-n", "120", "--no-pager", "-o", "short").Output()
	} else if p, err := exec.LookPath("dmesg"); err == nil {
		raw, _ = exec.CommandContext(cctx, p, "-T").Output()
	}
	if len(raw) == 0 {
		return nil
	}
	// Seed existing events on first scan so we only record new anomalies going forward.
	initial := len(seen) == 0
	if len(seen) > 2000 {
		clear(seen)
	}
	var out []KernelEvent
	lines := strings.Split(string(raw), "\n")
	if len(lines) > 120 {
		lines = lines[len(lines)-120:]
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		kind, sev := ClassifyKernelLine(line)
		if kind == "" {
			continue
		}
		sum := sha256.Sum256([]byte(line))
		key := hex.EncodeToString(sum[:8])
		if seen[key] {
			continue
		}
		seen[key] = true
		if initial {
			continue
		}
		msg, _ := TruncateOutput(line, 400)
		out = append(out, KernelEvent{TS: nowTS, Kind: kind, Severity: sev, Message: msg})
	}
	return out
}
