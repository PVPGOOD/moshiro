package telemetry

import (
	"encoding/binary"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Bind libSystem once so Linux release builds need neither cgo nor a macOS SDK.
var (
	hostPort       uint32
	hostStatistics func(uint32, int32, *uint32, *uint32) int32
	pidInfo        func(int32, int32, uint64, *taskInfo, int32) int32
	ticksPerSecond = 1e9
)

func init() {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW)
	if err != nil {
		return
	}
	var hostSelf func() uint32
	var timebase func(*[2]uint32) int32
	purego.RegisterLibFunc(&hostSelf, lib, "mach_host_self")
	purego.RegisterLibFunc(&hostStatistics, lib, "host_statistics")
	purego.RegisterLibFunc(&pidInfo, lib, "proc_pidinfo")
	purego.RegisterLibFunc(&pidUsage, lib, "proc_pid_rusage")
	purego.RegisterLibFunc(&timebase, lib, "mach_timebase_info")
	hostPort = hostSelf()
	var scale [2]uint32
	if timebase(&scale) == 0 && scale[0] != 0 && scale[1] != 0 {
		ticksPerSecond *= float64(scale[1]) / float64(scale[0])
	}
}

func readCPUSample() (cpuSample, bool) {
	var ticks [4]uint32
	count := uint32(len(ticks))
	if hostPort == 0 || hostStatistics(hostPort, 3, &ticks[0], &count) != 0 || count < 4 {
		return cpuSample{}, false
	}
	user, sys, idle := uint64(ticks[0])+uint64(ticks[3]), uint64(ticks[1]), uint64(ticks[2])
	return cpuSample{user: user, sys: sys, idle: idle, total: user + sys + idle, valid: true}, true
}

func readLoad1() float64 {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 20 {
		return 0
	}
	scale := binary.NativeEndian.Uint32(b[16:])
	if scale == 0 {
		return 0
	}
	return float64(binary.NativeEndian.Uint32(b)) / float64(scale)
}

func readMemory() (uint64, uint64) {
	total, err := unix.SysctlUint64("hw.memsize")
	var pages [16]uint32
	count := uint32(len(pages))
	if err != nil || hostPort == 0 || hostStatistics(hostPort, 2, &pages[0], &count) != 0 || count < 4 {
		return 0, 0
	}
	// HOST_VM_INFO: free and inactive pages can be reclaimed.
	available := (uint64(pages[0]) + uint64(pages[2])) * uint64(os.Getpagesize())
	return total, total - min(total, available)
}

func readSwapInfo() (uint64, uint64) {
	b, err := unix.SysctlRaw("vm.swapusage")
	if err != nil || len(b) < 24 {
		return 0, 0
	}
	return binary.NativeEndian.Uint64(b), binary.NativeEndian.Uint64(b[16:])
}

func readHostUptimeSec() uint64 {
	boot, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return 0
	}
	return uint64(max(0, time.Now().Unix()-boot.Sec))
}

func readNetBytes() (rx, tx uint64, ok bool) {
	data, err := syscall.RouteRIB(unix.NET_RT_IFLIST2, 0)
	if err != nil {
		return
	}
	for len(data) >= 4 {
		n := int(binary.NativeEndian.Uint16(data))
		if n < 4 || n > len(data) {
			return 0, 0, false
		}
		if data[3] == unix.RTM_IFINFO2 && n >= int(unsafe.Sizeof(unix.IfMsghdr2{})) {
			m := (*unix.IfMsghdr2)(unsafe.Pointer(&data[0]))
			if m.Flags&unix.IFF_LOOPBACK == 0 && m.Data.Type == unix.IFT_ETHER {
				rx += m.Data.Ibytes
				tx += m.Data.Obytes
				ok = true
			}
		}
		data = data[n:]
	}
	return
}

func readOSName() string {
	v, _ := unix.Sysctl("kern.osproductversion")
	return strings.TrimSpace("macOS " + v)
}

func readVirtType() string {
	v, err := unix.SysctlUint32("kern.hv_vmm_present")
	model, _ := unix.Sysctl("hw.model")
	if v != 0 || strings.Contains(strings.ToLower(model), "virtual") {
		return "vm"
	}
	if err == nil && strings.Contains(model, "Mac") {
		return "baremetal"
	}
	return ""
}

func readCPUStaticInfo() (string, float64) {
	model, _ := unix.Sysctl("machdep.cpu.brand_string")
	hz, _ := unix.SysctlUint64("hw.cpufrequency")
	return model, float64(hz) / 1e6
}

func readCPUFreqMHz() float64 { return 0 }

func procCPUTicksPerSec() float64 { return ticksPerSecond }

// Darwin proc_taskinfo (PROC_PIDTASKINFO).
type taskInfo struct {
	Virtual, Resident, User, System uint64
	_                               [2]uint64
	_                               [9]int32
	Threads                         int32
	_                               [2]int32
}

func taskForPID(pid int32) (t taskInfo, ok bool) {
	size := int32(unsafe.Sizeof(t))
	ok = pidInfo != nil && pidInfo(pid, 4, 0, &t, size) == size
	return
}

func readSelfRSS() uint64 { t, _ := taskForPID(int32(os.Getpid())); return t.Resident }

func readProcessCount() int { ps, _ := unix.SysctlKinfoProcSlice("kern.proc.all"); return len(ps) }

func readRawProcesses() []rawProcSample {
	ps, _ := unix.SysctlKinfoProcSlice("kern.proc.all")
	out := make([]rawProcSample, 0, len(ps))
	for _, p := range ps {
		pid := p.Proc.P_pid
		if pid <= 0 {
			continue
		}
		t, ok := taskForPID(pid)
		if !ok {
			continue
		}
		var usage usageV2
		if pidUsage != nil {
			pidUsage(pid, 2, &usage)
		}
		out = append(out, rawProcSample{ioRead: usage.Read, ioWrite: usage.Write, pid: pid, ppid: p.Eproc.Ppid, comm: unix.ByteSliceToString(p.Proc.P_comm[:]), threads: int(t.Threads), cpuTicks: t.User + t.System, rssBytes: t.Resident})
	}
	return out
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

func readPSI() (cpuS10, memS10, memF10, ioS10, ioF10 float64) { return 0, 0, 0, 0, 0 }

func readVMStat() rawVMStat { return rawVMStat{at: time.Now()} }

func resolveRootBlockDev() string { return "" }

func readDiskStats(string) rawDiskStat { return rawDiskStat{at: time.Now()} }
