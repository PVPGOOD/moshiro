//go:build linux

package telemetry

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func readCPUSample() (cpuSample, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuSample{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return cpuSample{}, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuSample{}, false
	}
	var total, user, sys, softirq, idle, iowait, steal uint64
	for i, raw := range fields[1:] {
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			continue
		}
		total += v
		switch i {
		case 0, 1: // user + nice
			user += v
		case 2: // system
			sys = v
		case 3: // idle
			idle += v
		case 4: // iowait
			idle += v
			iowait = v
		case 6: // softirq
			softirq = v
		case 7: // steal
			steal = v
		}
	}
	return cpuSample{user: user, sys: sys, softirq: softirq, idle: idle, iowait: iowait, steal: steal, total: total, valid: total > 0}, total > 0
}

func readLoad1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

func readMemory() (total, used uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var memTotal, memAvail, memFree, buffers, cached uint64
	var hasAvail bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		bytes := val * 1024
		switch fields[0] {
		case "MemTotal:":
			memTotal = bytes
		case "MemAvailable:":
			memAvail = bytes
			hasAvail = true
		case "MemFree:":
			memFree = bytes
		case "Buffers:":
			buffers = bytes
		case "Cached:":
			cached = bytes
		}
	}
	if memTotal == 0 {
		return 0, 0
	}
	avail := memAvail
	if !hasAvail {
		avail = memFree + buffers + cached
	}
	if avail > memTotal {
		avail = memTotal
	}
	return memTotal, memTotal - avail
}

func readDisk() (path string, total, used uint64) {
	path = "/"
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return path, 0, 0
	}
	bsize := uint64(st.Bsize)
	total = st.Blocks * bsize
	free := st.Bfree * bsize
	if free > total {
		free = total
	}
	return path, total, total - free
}

func readProcessCount() int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) > 0 && name[0] >= '0' && name[0] <= '9' {
			count++
		}
	}
	return count
}

func readHostUptimeSec() uint64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	if v < 0 {
		return 0
	}
	return uint64(v)
}

func readSelfRSS() uint64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return pages * uint64(os.Getpagesize())
}

func readNetBytes() (rx, tx uint64, ok bool) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		if iface == "lo" || strings.HasPrefix(iface, "lo") {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 9 {
			continue
		}
		r, err1 := strconv.ParseUint(fields[0], 10, 64)
		t, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 == nil && err2 == nil {
			rx += r
			tx += t
			ok = true
		}
	}
	return rx, tx, ok
}

func readOSName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "NAME=") {
			val := strings.Trim(strings.TrimPrefix(line, "NAME="), `"'`)
			if val != "" {
				return val
			}
		}
	}
	return "Linux"
}

func readCPUFreqMHz() float64 {
	// Prefer cpufreq scaling_cur_freq (kHz) averaged across online cores.
	matches, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	if len(matches) > 0 {
		var sum float64
		var cnt int
		for _, p := range matches {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			khz, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
			if err == nil && khz > 0 {
				sum += khz / 1000.0
				cnt++
			}
		}
		if cnt > 0 {
			return sum / float64(cnt)
		}
	}
	// Fallback: parse "cpu MHz" from /proc/cpuinfo.
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	var sum float64
	var cnt int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(strings.ToLower(line), "cpu mhz") {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		mhz, err := strconv.ParseFloat(strings.TrimSpace(line[idx+1:]), 64)
		if err == nil && mhz > 0 {
			sum += mhz
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

func procCPUTicksPerSec() float64 { return 100.0 } // Linux USER_HZ is typically 100

func init() {
	commandLine = func(pid int32) string {
		f, err := os.Open("/proc/" + strconv.Itoa(int(pid)) + "/cmdline")
		if err != nil {
			return ""
		}
		defer f.Close()
		b := make([]byte, 4096)
		n, _ := f.Read(b)
		if n == 0 {
			return ""
		}
		args := strings.Split(strings.TrimRight(string(b[:n]), "\x00"), "\x00")
		return commandSummary(filepath.Base(args[0]), args[1:])
	}
}

func readRawProcesses() []rawProcSample {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	pageSize := uint64(os.Getpagesize())
	out := make([]rawProcSample, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid64, err := strconv.ParseInt(name, 10, 32)
		if err != nil || pid64 <= 0 {
			continue
		}
		dir := "/proc/" + name
		statBytes, err := os.ReadFile(dir + "/stat")
		if err != nil {
			continue
		}
		statStr := string(statBytes)
		lp := strings.IndexByte(statStr, '(')
		rp := strings.LastIndexByte(statStr, ')')
		if lp < 0 || rp <= lp+1 || rp+2 >= len(statStr) {
			continue
		}
		comm := statStr[lp+1 : rp]
		fields := strings.Fields(statStr[rp+2:])
		if len(fields) < 22 {
			continue
		}
		state := fields[0]
		ppid, _ := strconv.ParseInt(fields[1], 10, 32)
		utime, _ := strconv.ParseUint(fields[11], 10, 64)
		stime, _ := strconv.ParseUint(fields[12], 10, 64)
		threads, _ := strconv.Atoi(fields[17])
		rssPages, _ := strconv.ParseUint(fields[21], 10, 64)

		var ioRead, ioWrite uint64
		if ioBytes, err := os.ReadFile(dir + "/io"); err == nil {
			for _, ln := range strings.Split(string(ioBytes), "\n") {
				if strings.HasPrefix(ln, "read_bytes:") {
					ioRead, _ = strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(ln, "read_bytes:")), 10, 64)
				} else if strings.HasPrefix(ln, "write_bytes:") {
					ioWrite, _ = strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(ln, "write_bytes:")), 10, 64)
				}
			}
		}
		out = append(out, rawProcSample{
			pid:  int32(pid64),
			ppid: int32(ppid),
			comm: comm,

			state:    state,
			threads:  threads,
			cpuTicks: utime + stime,
			rssBytes: rssPages * pageSize,
			ioRead:   ioRead,
			ioWrite:  ioWrite,
		})
	}
	return out
}
