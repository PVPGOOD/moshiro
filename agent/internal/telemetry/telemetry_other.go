//go:build !linux && !windows && !darwin

package telemetry

import "syscall"

func readCPUSample() (cpuSample, bool)     { return cpuSample{}, false }
func readLoad1() float64                   { return 0 }
func readMemory() (uint64, uint64)         { return 0, 0 }
func readProcessCount() int                { return 0 }
func readHostUptimeSec() uint64            { return 0 }
func readSelfRSS() uint64                  { return 0 }
func readNetBytes() (uint64, uint64, bool) { return 0, 0, false }
func readOSName() string                   { return "" }
func readCPUFreqMHz() float64              { return 0 }
func procCPUTicksPerSec() float64          { return 100 }
func readRawProcesses() []rawProcSample    { return nil }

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
