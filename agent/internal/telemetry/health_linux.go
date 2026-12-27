//go:build linux

package telemetry

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func readVirtType() string {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			return ""
		}
		return strings.ToLower(strings.TrimSpace(string(b)))
	}
	vendor := read("/sys/class/dmi/id/sys_vendor")
	product := read("/sys/class/dmi/id/product_name")
	combined := vendor + " " + product
	switch {
	case strings.Contains(combined, "qemu") || strings.Contains(combined, "kvm"):
		return "kvm"
	case strings.Contains(combined, "vmware"):
		return "vmware"
	case strings.Contains(combined, "microsoft corporation") || strings.Contains(combined, "virtual machine"):
		if strings.Contains(vendor, "microsoft") {
			return "hyperv"
		}
	case strings.Contains(combined, "xen") || fileExists("/proc/xen/capabilities"):
		return "xen"
	case strings.Contains(combined, "oracle") || strings.Contains(combined, "virtualbox"):
		return "virtualbox"
	case strings.Contains(combined, "amazon ec2"):
		return "kvm"
	case strings.Contains(combined, "google compute"):
		return "kvm"
	case strings.Contains(combined, "digitalocean") || strings.Contains(combined, "hetzner") || strings.Contains(combined, "vultr") || strings.Contains(combined, "openstack"):
		return "kvm"
	}
	if fileExists("/proc/vz/veinfo") && !fileExists("/proc/vz/version") {
		return "openvz"
	}
	if cg, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := strings.ToLower(string(cg))
		if strings.Contains(s, "lxc") {
			return "lxc"
		}
		if strings.Contains(s, "docker") || strings.Contains(s, "containerd") || strings.Contains(s, "libpod") {
			return "container"
		}
	}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		if strings.Contains(strings.ToLower(string(b)), "hypervisor") {
			return "vm"
		}
	}
	return "baremetal"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readCPUStaticInfo() (model string, baseMHz float64) {
	if b, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/base_frequency"); err == nil {
		if khz, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil && khz > 0 {
			baseMHz = khz / 1000.0
		}
	}
	if baseMHz == 0 {
		if b, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq"); err == nil {
			if khz, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil && khz > 0 {
				baseMHz = khz / 1000.0
			}
		}
	}
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "", baseMHz
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		low := strings.ToLower(strings.TrimSpace(line))
		if model == "" && strings.HasPrefix(low, "model name") {
			if idx := strings.IndexByte(line, ':'); idx >= 0 {
				model = strings.TrimSpace(line[idx+1:])
			}
		} else if baseMHz == 0 && strings.HasPrefix(low, "cpu mhz") {
			if idx := strings.IndexByte(line, ':'); idx >= 0 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(line[idx+1:]), 64); err == nil && v > 0 {
					baseMHz = v
				}
			}
		}
		if model != "" && baseMHz > 0 {
			break
		}
	}
	return model, baseMHz
}

func parsePSIFile(path string) (some10, full10 float64) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kind := fields[0]
		for _, tok := range fields[1:] {
			if strings.HasPrefix(tok, "avg10=") {
				v, err := strconv.ParseFloat(strings.TrimPrefix(tok, "avg10="), 64)
				if err == nil {
					if kind == "some" {
						some10 = v
					} else if kind == "full" {
						full10 = v
					}
				}
				break
			}
		}
	}
	return some10, full10
}

func readPSI() (cpuSome10, memSome10, memFull10, ioSome10, ioFull10 float64) {
	cpuSome10, _ = parsePSIFile("/proc/pressure/cpu")
	memSome10, memFull10 = parsePSIFile("/proc/pressure/memory")
	ioSome10, ioFull10 = parsePSIFile("/proc/pressure/io")
	return
}

func readSwapInfo() (total, used uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var swapFree uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "SwapTotal:":
			total = v * 1024
		case "SwapFree:":
			swapFree = v * 1024
		}
	}
	if total > swapFree {
		used = total - swapFree
	}
	return total, used
}

func readVMStat() rawVMStat {
	f, err := os.Open("/proc/vmstat")
	if err != nil {
		return rawVMStat{}
	}
	defer f.Close()
	var st rawVMStat
	st.at = time.Now()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "pgmajfault":
			st.pgmajfault = v
			st.valid = true
		case "pswpin":
			st.pswpin = v
		case "pswpout":
			st.pswpout = v
		}
	}
	return st
}

// resolveRootBlockDev finds the primary block device name matching "/" from /proc/mounts.
func resolveRootBlockDev() string {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || fields[1] != "/" {
			continue
		}
		src := fields[0]
		if !strings.HasPrefix(src, "/dev/") {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(src); err == nil {
			src = resolved
		}
		return filepath.Base(src)
	}
	return ""
}

func isWholeDiskName(name string) bool {
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "sr") {
		return false
	}
	if strings.HasPrefix(name, "nvme") && strings.Contains(name, "p") {
		return false
	}
	if strings.HasPrefix(name, "vd") || strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "hd") || strings.HasPrefix(name, "xvd") {
		if len(name) > 0 && name[len(name)-1] >= '0' && name[len(name)-1] <= '9' {
			return false
		}
	}
	return true
}

func readDiskStats(rootDev string) rawDiskStat {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return rawDiskStat{}
	}
	defer f.Close()
	var sum rawDiskStat
	sum.at = time.Now()
	var matchedRoot bool
	var fallback rawDiskStat
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		reads, _ := strconv.ParseUint(fields[3], 10, 64)
		readSec, _ := strconv.ParseUint(fields[5], 10, 64)
		readMS, _ := strconv.ParseUint(fields[6], 10, 64)
		writes, _ := strconv.ParseUint(fields[7], 10, 64)
		writeSec, _ := strconv.ParseUint(fields[9], 10, 64)
		writeMS, _ := strconv.ParseUint(fields[10], 10, 64)
		ioTimeMS, _ := strconv.ParseUint(fields[12], 10, 64)

		if rootDev != "" && name == rootDev {
			matchedRoot = true
			sum = rawDiskStat{
				reads: reads, writes: writes,
				readSec: readSec, writeSec: writeSec,
				readMS: readMS, writeMS: writeMS,
				ioTimeMS: ioTimeMS, at: sum.at, valid: true,
			}
			break
		}
		if isWholeDiskName(name) {
			fallback.reads += reads
			fallback.writes += writes
			fallback.readSec += readSec
			fallback.writeSec += writeSec
			fallback.readMS += readMS
			fallback.writeMS += writeMS
			if ioTimeMS > fallback.ioTimeMS {
				fallback.ioTimeMS = ioTimeMS
			}
			fallback.valid = true
		}
	}
	if matchedRoot {
		return sum
	}
	fallback.at = sum.at
	return fallback
}
