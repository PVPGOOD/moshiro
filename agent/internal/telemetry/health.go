package telemetry

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// HostHealth holds host virtualization, oversell/contention signals, memory/disk latency,
// and real block I/O statistics. Optional zero values are omitted for cross-platform safety.
type HostHealth struct {
	Capabilities []string `json:"capabilities,omitempty"`
	TCPCount     *uint64  `json:"tcp_established,omitempty"`
	Temperature  *float64 `json:"cpu_temp_c,omitempty"`
	Queue        *uint64  `json:"processor_queue,omitempty"`
	Commit       *float64 `json:"commit_pct,omitempty"`
	Pressure     uint32   `json:"memory_pressure,omitempty"`

	VirtType        string  `json:"virt_type,omitempty"`
	CPUModel        string  `json:"cpu_model,omitempty"`
	CPUBaseMHz      float64 `json:"cpu_base_mhz,omitempty"`
	CPUStealPct     float64 `json:"cpu_steal_pct,omitempty"`
	CPUIOWaitPct    float64 `json:"cpu_iowait_pct,omitempty"`
	CPUSchedJitter  float64 `json:"cpu_sched_jitter_us,omitempty"`
	CPUSchedP99     float64 `json:"cpu_sched_p99_us,omitempty"`
	PSICPUSome10    float64 `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10    float64 `json:"psi_mem_some10,omitempty"`
	PSIMemFull10    float64 `json:"psi_mem_full10,omitempty"`
	PSIIOSome10     float64 `json:"psi_io_some10,omitempty"`
	PSIIOFull10     float64 `json:"psi_io_full10,omitempty"`
	MemLatNS        float64 `json:"mem_lat_ns,omitempty"`
	MemSwapTotal    uint64  `json:"mem_swap_total_bytes,omitempty"`
	MemSwapUsed     uint64  `json:"mem_swap_used_bytes,omitempty"`
	MemSwapPct      float64 `json:"mem_swap_pct,omitempty"`
	MemPgMajFaultPS float64 `json:"mem_pgmajfault_ps,omitempty"`
	MemSwapInPS     float64 `json:"mem_swap_in_ps,omitempty"`
	MemSwapOutPS    float64 `json:"mem_swap_out_ps,omitempty"`
	DiskReadBps     uint64  `json:"disk_read_bps,omitempty"`
	DiskWriteBps    uint64  `json:"disk_write_bps,omitempty"`
	DiskReadIOPS    float64 `json:"disk_read_iops,omitempty"`
	DiskWriteIOPS   float64 `json:"disk_write_iops,omitempty"`
	DiskAwaitMS     float64 `json:"disk_await_ms,omitempty"`
	DiskUtilPct     float64 `json:"disk_util_pct,omitempty"`
	DiskReadLatMS   float64 `json:"disk_read_lat_ms,omitempty"`
	DiskWriteLatMS  float64 `json:"disk_write_lat_ms,omitempty"`
	DiskFsyncMS     float64 `json:"disk_fsync_ms,omitempty"`
	BenchAt         string  `json:"bench_at,omitempty"`
}

// HostSnapshot bundles real-time telemetry, health/oversell signals, and Top-K processes
// for on-demand troubleshooting over WSS / MCP.
type HostSnapshot struct {
	TS        int64        `json:"ts"`
	Telemetry Snapshot     `json:"telemetry"`
	Processes ProcSnapshot `json:"processes"`
}

type rawVMStat struct {
	pgmajfault uint64
	pswpin     uint64
	pswpout    uint64
	at         time.Time
	valid      bool
}

type rawDiskStat struct {
	reads    uint64
	writes   uint64
	readSec  uint64
	writeSec uint64
	readMS   uint64
	writeMS  uint64
	ioTimeMS uint64
	at       time.Time
	valid    bool
}

type microBenchResult struct {
	schedJitterUs float64
	schedP99Us    float64
	memLatNS      float64
	diskReadLatMS float64
	diskWriteMS   float64
	diskFsyncMS   float64
	at            time.Time
}

// runCPUSchedProbe measures OS wake-up jitter across short sleeps.
// On an oversold hypervisor, vCPU scheduling stalls spike wake-up latency even when the guest is idle.
func runCPUSchedProbe() (medianUs, p99Us float64) {
	const (
		iters  = 16
		target = 2 * time.Millisecond
	)
	overs := make([]float64, 0, iters)
	for i := 0; i < iters; i++ {
		t0 := time.Now()
		time.Sleep(target)
		over := time.Since(t0) - target
		if over < 0 {
			over = 0
		}
		overs = append(overs, float64(over.Microseconds()))
	}
	sort.Float64s(overs)
	mid := len(overs) / 2
	medianUs = overs[mid]
	p99Idx := int(math.Ceil(float64(len(overs))*0.99)) - 1
	if p99Idx < 0 {
		p99Idx = 0
	}
	if p99Idx >= len(overs) {
		p99Idx = len(overs) - 1
	}
	p99Us = overs[p99Idx]
	return round1(medianUs), round1(p99Us)
}

// runMemLatencyProbe measures average random access latency (ns) over an 8 MiB pointer-chasing ring
// (larger than typical per-vCPU L2/L3 cache slices) with a deterministic xorshift stride.
func runMemLatencyProbe() float64 {
	const (
		words = 1024 * 1024 // 8 MiB of uint64
		steps = 32768
	)
	buf := make([]uint64, words)
	// Build a single randomized stride chain so the CPU prefetcher cannot predict loads.
	// Using a linear congruential permutation mod words (power of 2: a%4==1, c odd).
	const a = uint64(6364136223846793005)
	const c = uint64(1442695040888963407)
	mask := uint64(words - 1)
	x := uint64(1)
	for i := 0; i < words; i++ {
		next := (x*a + c) & mask
		buf[x] = next
		x = next
	}
	// Warm up a few hops.
	idx := uint64(0)
	for i := 0; i < 64; i++ {
		idx = buf[idx]
	}
	t0 := time.Now()
	for i := 0; i < steps; i++ {
		idx = buf[idx]
	}
	elapsed := time.Since(t0)
	// Prevent compiler dead-code elimination.
	if idx == math.MaxUint64 {
		return 0
	}
	if elapsed <= 0 {
		return 0
	}
	return round1(float64(elapsed.Nanoseconds()) / float64(steps))
}

// runDiskLatencyProbe performs a tiny bounded 64 KiB random 4 KiB read/write/fsync micro-probe
// in the OS temp dir and removes the file immediately. Total write volume is only ~32 KiB per run.
func runDiskLatencyProbe() (readMS, writeMS, fsyncMS float64) {
	dir := os.TempDir()
	path := filepath.Join(dir, ".moshiro-io-probe-"+time.Now().Format("150405.000000000"))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, 0, 0
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(path)
	}()

	const (
		blockSize = 4096
		blocks    = 16 // 64 KiB file
		ops       = 8
	)
	page := make([]byte, blockSize)
	for i := range page {
		page[i] = byte(i*31 + 7)
	}
	// Seed 64 KiB file.
	for i := 0; i < blocks; i++ {
		if _, err := f.Write(page); err != nil {
			return 0, 0, 0
		}
	}
	_ = f.Sync()

	// Measure random 4 KiB write latency (without per-op sync).
	offsets := [ops]int64{3, 11, 1, 14, 6, 9, 0, 12}
	var writeSum time.Duration
	for _, blk := range offsets {
		t0 := time.Now()
		if _, err := f.WriteAt(page, blk*blockSize); err != nil {
			break
		}
		writeSum += time.Since(t0)
	}
	writeMS = round2(float64(writeSum.Microseconds()) / (1000.0 * float64(ops)))

	// Measure a single fsync flush latency.
	t0 := time.Now()
	if err := f.Sync(); err == nil {
		fsyncMS = round2(float64(time.Since(t0).Microseconds()) / 1000.0)
	}

	// Measure random 4 KiB read latency (page cache warm or virtualized block read).
	rBuf := make([]byte, blockSize)
	var readSum time.Duration
	for _, blk := range offsets {
		rt0 := time.Now()
		if _, err := f.ReadAt(rBuf, blk*blockSize); err != nil {
			break
		}
		readSum += time.Since(rt0)
	}
	readMS = round2(float64(readSum.Microseconds()) / (1000.0 * float64(ops)))
	return readMS, writeMS, fsyncMS
}

// RunMicroProbe executes the bounded CPU scheduling jitter, memory latency, and tiny disk I/O latency probes.
func (c *Collector) RunMicroProbe() HostHealth {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.runMicroProbeLocked(now)
	return c.buildHealthLocked(now)
}

func (c *Collector) runMicroProbeLocked(now time.Time) {
	med, p99 := runCPUSchedProbe()
	memLat := runMemLatencyProbe()
	rMS, wMS, fMS := runDiskLatencyProbe()
	c.lastBench = microBenchResult{
		schedJitterUs: med,
		schedP99Us:    p99,
		memLatNS:      memLat,
		diskReadLatMS: rMS,
		diskWriteMS:   wMS,
		diskFsyncMS:   fMS,
		at:            now,
	}
}

// SetHealthProbeSec configures the automatic micro-probe interval (0 disables periodic micro-benchmarks).
func (c *Collector) SetHealthProbeSec(sec int) {
	c.mu.Lock()
	if sec < 0 {
		sec = 0
	} else if sec > 0 && sec < 30 {
		sec = 30
	}
	c.healthProbeSec = sec
	c.mu.Unlock()
}

// CollectHostSnapshot gathers a full troubleshooting snapshot: telemetry, health/oversell signals, and Top-K processes.
func (c *Collector) CollectHostSnapshot(topK int, runBench bool) HostSnapshot {
	if runBench {
		c.mu.Lock()
		c.runMicroProbeLocked(time.Now())
		c.mu.Unlock()
	}
	tel := c.Collect()
	var procs ProcSnapshot
	if topK > 0 {
		procs = c.CollectTopProcesses(topK)
	}
	return HostSnapshot{
		TS:        time.Now().UTC().Unix(),
		Telemetry: tel,
		Processes: procs,
	}
}

func (c *Collector) buildHealthLocked(now time.Time) HostHealth {
	h := HostHealth{
		VirtType:        c.virtType,
		CPUModel:        c.cpuModel,
		CPUBaseMHz:      round1(c.cpuBaseMHz),
		CPUStealPct:     c.cpuStealPct,
		CPUIOWaitPct:    c.cpuIOWaitPct,
		PSICPUSome10:    c.psiCPUSome10,
		PSIMemSome10:    c.psiMemSome10,
		PSIMemFull10:    c.psiMemFull10,
		PSIIOSome10:     c.psiIOSome10,
		PSIIOFull10:     c.psiIOFull10,
		MemSwapTotal:    c.swapTotal,
		MemSwapUsed:     c.swapUsed,
		MemSwapPct:      c.swapPct,
		MemPgMajFaultPS: c.pgMajFaultPS,
		MemSwapInPS:     c.swapInPS,
		MemSwapOutPS:    c.swapOutPS,
		DiskReadBps:     c.diskReadBps,
		DiskWriteBps:    c.diskWriteBps,
		DiskReadIOPS:    c.diskReadIOPS,
		DiskWriteIOPS:   c.diskWriteIOPS,
		DiskAwaitMS:     c.diskAwaitMS,
		DiskUtilPct:     c.diskUtilPct,
	}
	if !c.lastBench.at.IsZero() {
		h.CPUSchedJitter = c.lastBench.schedJitterUs
		h.CPUSchedP99 = c.lastBench.schedP99Us
		h.MemLatNS = c.lastBench.memLatNS
		h.DiskReadLatMS = c.lastBench.diskReadLatMS
		h.DiskWriteLatMS = c.lastBench.diskWriteMS
		h.DiskFsyncMS = c.lastBench.diskFsyncMS
		h.BenchAt = c.lastBench.at.UTC().Format(time.RFC3339)
	}
	c.addPlatform(&h)
	return h
}
