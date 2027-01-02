package telemetry

import (
	"encoding/json"
	"math"
	"net"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"
)

const (
	diskRefreshTTL  = 30 * time.Second
	procRefreshTTL  = 15 * time.Second
	ifFamRefreshTTL = 60 * time.Second
)

// ProcEntry matches backend metrics.ProcEntry.
type ProcEntry struct {
	PID        int32   `json:"pid"`
	PPID       int32   `json:"ppid,omitempty"`
	Comm       string  `json:"comm"`
	Cmdline    string  `json:"cmdline,omitempty"`
	State      string  `json:"state,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	CPUPercent float64 `json:"cpu_percent"`
	RSSBytes   uint64  `json:"rss_bytes"`
	IOReadBps  uint64  `json:"io_read_bps,omitempty"`
	IOWriteBps uint64  `json:"io_write_bps,omitempty"`
	NetRxBps   uint64  `json:"net_rx_bps,omitempty"`
	NetTxBps   uint64  `json:"net_tx_bps,omitempty"`
}

// ProcSnapshot captures the host's Top-K processes at a single timestamp.
type ProcSnapshot struct {
	Total   int         `json:"total,omitempty"`
	TS      int64       `json:"ts"`
	Entries []ProcEntry `json:"entries"`
}

type rawProcSample struct {
	pid  int32
	ppid int32
	comm string

	state    string
	threads  int
	cpuTicks uint64 // OS-specific CPU time units (Linux jiffies / Windows 100ns)
	rssBytes uint64
	ioRead   uint64
	ioWrite  uint64
}

// Tick is a compact 1-second telemetry sample batched in heartbeats for sub-3s resolution at minimal bandwidth.
type Tick struct {
	TS               int64   `json:"ts"`
	CPUPercent       float64 `json:"cpu"`
	CPUUserPct       float64 `json:"cpu_user,omitempty"`
	CPUSysPct        float64 `json:"cpu_sys,omitempty"`
	CPUSoftIRQPct    float64 `json:"cpu_softirq,omitempty"`
	CPUIOWaitPct     float64 `json:"cpu_iowait,omitempty"`
	CPUStealPct      float64 `json:"cpu_steal,omitempty"`
	CPUFreqMHz       float64 `json:"cpu_freq_mhz,omitempty"`
	MemPercent       float64 `json:"mem"`
	DiskPercent      float64 `json:"disk"`
	ProcessCount     int     `json:"proc,omitempty"`
	NetRxBytesPerSec uint64  `json:"rx"`
	NetTxBytesPerSec uint64  `json:"tx"`
	// Lightweight /proc health signals sampled every tick (zero disk writes) + carried-forward micro-bench values.
	PSICPUSome10   float64 `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10   float64 `json:"psi_mem_some10,omitempty"`
	PSIMemFull10   float64 `json:"psi_mem_full10,omitempty"`
	PSIIOSome10    float64 `json:"psi_io_some10,omitempty"`
	PSIIOFull10    float64 `json:"psi_io_full10,omitempty"`
	MemSwapPct     float64 `json:"mem_swap_pct,omitempty"`
	DiskReadBps    uint64  `json:"disk_read_bps,omitempty"`
	DiskWriteBps   uint64  `json:"disk_write_bps,omitempty"`
	DiskReadIOPS   float64 `json:"disk_read_iops,omitempty"`
	DiskWriteIOPS  float64 `json:"disk_write_iops,omitempty"`
	DiskAwaitMS    float64 `json:"disk_await_ms,omitempty"`
	DiskUtilPct    float64 `json:"disk_util_pct,omitempty"`
	CPUSchedP99    float64 `json:"cpu_sched_p99_us,omitempty"`
	MemLatNS       float64 `json:"mem_lat_ns,omitempty"`
	DiskReadLatMS  float64 `json:"disk_read_lat_ms,omitempty"`
	DiskWriteLatMS float64 `json:"disk_write_lat_ms,omitempty"`
	DiskFsyncMS    float64 `json:"disk_fsync_ms,omitempty"`
}

// Snapshot matches backend agent.Telemetry.
type Snapshot struct {
	CPUCores         int         `json:"cpu_cores,omitempty"`
	CPUPercent       float64     `json:"cpu_percent"`
	CPUFreqMHz       float64     `json:"cpu_freq_mhz,omitempty"`
	Load1            float64     `json:"load1,omitempty"`
	MemTotalBytes    uint64      `json:"mem_total_bytes,omitempty"`
	MemUsedBytes     uint64      `json:"mem_used_bytes"`
	MemPercent       float64     `json:"mem_percent"`
	DiskTotalBytes   uint64      `json:"disk_total_bytes,omitempty"`
	DiskUsedBytes    uint64      `json:"disk_used_bytes"`
	DiskPercent      float64     `json:"disk_percent"`
	DiskPath         string      `json:"disk_path,omitempty"`
	ProcessCount     int         `json:"process_count"`
	HostUptimeSec    uint64      `json:"host_uptime_sec"`
	HostBootTime     string      `json:"host_boot_time,omitempty"`
	OSName           string      `json:"os_name,omitempty"`
	NetRxBytesPerSec uint64      `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec uint64      `json:"net_tx_bytes_per_sec"`
	NetRxTotalBytes  uint64      `json:"net_rx_total_bytes,omitempty"`
	NetTxTotalBytes  uint64      `json:"net_tx_total_bytes,omitempty"`
	AgentPID         int         `json:"agent_pid,omitempty"`
	AgentRSSBytes    uint64      `json:"agent_rss_bytes,omitempty"`
	AgentGoroutines  int         `json:"agent_goroutines,omitempty"`
	AgentUptimeSec   uint64      `json:"agent_uptime_sec,omitempty"`
	HasIPv4          bool        `json:"has_ipv4,omitempty"`
	HasIPv6          bool        `json:"has_ipv6,omitempty"`
	PublicIPv4       string      `json:"public_ipv4,omitempty"`
	PublicIPv6       string      `json:"public_ipv6,omitempty"`
	CollectedAt      string      `json:"collected_at,omitempty"`
	Health           *HostHealth `json:"health,omitempty"`
}

type cpuSample struct {
	user    uint64
	sys     uint64
	softirq uint64
	idle    uint64
	iowait  uint64
	steal   uint64
	total   uint64
	valid   bool
}

type netSample struct {
	rx    uint64
	tx    uint64
	at    time.Time
	valid bool
}

// Collector gathers lightweight cross-platform host & agent runtime telemetry.
type Collector struct {
	mu        sync.Mutex
	startedAt time.Time
	prevCPU   cpuSample
	prevCPUAt time.Time
	prevNet   netSample
	pubIP     *publicIPCache

	bootTime  string
	osName    string
	diskPath  string
	diskTotal uint64
	diskUsed  uint64
	diskPct   float64
	diskAt    time.Time
	procCount int
	procAt    time.Time
	hasV4     bool
	hasV6     bool
	ifFamAt   time.Time

	processMu   sync.Mutex
	prevProcs   map[int32]rawProcSample
	prevProcsAt time.Time
	cpuFreqOn   bool

	// Host health / oversell & I/O latency state
	virtType       string
	cpuModel       string
	cpuBaseMHz     float64
	rootDev        string
	cpuStealPct    float64
	cpuIOWaitPct   float64
	cpuUserPct     float64
	cpuSysPct      float64
	cpuSoftIRQPct  float64
	psiCPUSome10   float64
	psiMemSome10   float64
	psiMemFull10   float64
	psiIOSome10    float64
	psiIOFull10    float64
	swapTotal      uint64
	swapUsed       uint64
	swapPct        float64
	prevVM         rawVMStat
	pgMajFaultPS   float64
	swapInPS       float64
	swapOutPS      float64
	platform       platformCache
	diskReady      bool
	prevDisk       rawDiskStat
	diskReadBps    uint64
	diskWriteBps   uint64
	diskReadIOPS   float64
	diskWriteIOPS  float64
	diskAwaitMS    float64
	diskUtilPct    float64
	lastBench      microBenchResult
	healthProbeSec int
}

func NewCollector() *Collector {
	cpuModel, cpuBaseMHz := readCPUStaticInfo()
	c := &Collector{
		startedAt:      time.Now(),
		pubIP:          newPublicIPCache(),
		osName:         readOSName(),
		cpuFreqOn:      true,
		virtType:       readVirtType(),
		cpuModel:       cpuModel,
		cpuBaseMHz:     cpuBaseMHz,
		rootDev:        resolveRootBlockDev(),
		healthProbeSec: 300,
	}
	if s, ok := readCPUSample(); ok {
		c.prevCPU = s
		c.prevCPUAt = time.Now()
	}
	if rx, tx, ok := readNetBytes(); ok {
		c.prevNet = netSample{rx: rx, tx: tx, at: time.Now(), valid: true}
	}
	if vm := readVMStat(); vm.valid {
		c.prevVM = vm
	}
	c.prevDisk = readDiskStats(c.rootDev)
	return c
}

func (c *Collector) sampleFastLocked(now time.Time) (cpuPct, memPct float64, memTotal, memUsed, rxBps, txBps, rxTotal, txTotal uint64) {
	if cur, ok := readCPUSample(); ok {
		dtCPU := now.Sub(c.prevCPUAt)
		if c.prevCPU.valid && dtCPU >= 200*time.Millisecond && cur.total > c.prevCPU.total {
			dTotal := cur.total - c.prevCPU.total
			dIdle := uint64(0)
			if cur.idle >= c.prevCPU.idle {
				dIdle = cur.idle - c.prevCPU.idle
			}
			if dTotal > 0 {
				busy := float64(dTotal-dIdle) * 100.0 / float64(dTotal)
				if busy < 0 {
					busy = 0
				} else if busy > 100 {
					busy = 100
				}
				cpuPct = round1(busy)
				if cur.steal >= c.prevCPU.steal {
					c.cpuStealPct = round2(float64(cur.steal-c.prevCPU.steal) * 100.0 / float64(dTotal))
				}
				if cur.iowait >= c.prevCPU.iowait {
					c.cpuIOWaitPct = round2(float64(cur.iowait-c.prevCPU.iowait) * 100.0 / float64(dTotal))
				}
				if cur.user >= c.prevCPU.user {
					c.cpuUserPct = round2(float64(cur.user-c.prevCPU.user) * 100.0 / float64(dTotal))
				}
				if cur.sys >= c.prevCPU.sys {
					c.cpuSysPct = round2(float64(cur.sys-c.prevCPU.sys) * 100.0 / float64(dTotal))
				}
				if cur.softirq >= c.prevCPU.softirq {
					c.cpuSoftIRQPct = round2(float64(cur.softirq-c.prevCPU.softirq) * 100.0 / float64(dTotal))
				}
			}
			c.prevCPU = cur
			c.prevCPUAt = now
		} else if !c.prevCPU.valid {
			c.prevCPU = cur
			c.prevCPUAt = now
		}
	}

	if rx, tx, ok := readNetBytes(); ok {
		rxTotal, txTotal = rx, tx
		if c.prevNet.valid {
			dt := now.Sub(c.prevNet.at).Seconds()
			if dt >= 0.05 {
				if rx >= c.prevNet.rx {
					rxBps = uint64(float64(rx-c.prevNet.rx) / dt)
				}
				if tx >= c.prevNet.tx {
					txBps = uint64(float64(tx-c.prevNet.tx) / dt)
				}
			}
		}
		c.prevNet = netSample{rx: rx, tx: tx, at: now, valid: true}
	}

	memTotal, memUsed = readMemory()
	if memTotal > 0 {
		memPct = round1(float64(memUsed) * 100.0 / float64(memTotal))
	}

	if c.diskAt.IsZero() || now.Sub(c.diskAt) >= diskRefreshTTL {
		c.diskPath, c.diskTotal, c.diskUsed = readDisk()
		c.diskPct = 0
		if c.diskTotal > 0 {
			c.diskPct = round1(float64(c.diskUsed) * 100.0 / float64(c.diskTotal))
		}
		c.diskAt = now
	}
	if c.procAt.IsZero() || now.Sub(c.procAt) >= procRefreshTTL {
		c.procCount = readProcessCount()
		c.procAt = now
	}
	return cpuPct, memPct, memTotal, memUsed, rxBps, txBps, rxTotal, txTotal
}

// SetCPUFreqEnabled toggles CPU frequency sampling dynamically via config.sync.
func (c *Collector) SetCPUFreqEnabled(enabled bool) {
	c.mu.Lock()
	c.cpuFreqOn = enabled
	c.mu.Unlock()
}

// sampleHealthProcLocked refreshes lightweight /proc health metrics (PSI, swap, vmstat, block diskstats) with zero disk writes.
func (c *Collector) sampleHealthProcLocked() {
	c.psiCPUSome10, c.psiMemSome10, c.psiMemFull10, c.psiIOSome10, c.psiIOFull10 = readPSI()
	c.swapTotal, c.swapUsed = readSwapInfo()
	c.platform.refresh(c.cpuFreqOn)
	if p := c.platform.data; p.PageTotal != nil && p.PageUsed != nil {
		c.swapTotal, c.swapUsed = *p.PageTotal, *p.PageUsed
	}
	c.swapPct = 0
	if c.swapTotal > 0 {
		c.swapPct = round1(float64(c.swapUsed) * 100.0 / float64(c.swapTotal))
	}
	if vm := readVMStat(); vm.valid {
		if c.prevVM.valid {
			dt := vm.at.Sub(c.prevVM.at).Seconds()
			if dt >= 0.2 {
				if vm.pgmajfault >= c.prevVM.pgmajfault {
					c.pgMajFaultPS = round2(float64(vm.pgmajfault-c.prevVM.pgmajfault) / dt)
				}
				if vm.pswpin >= c.prevVM.pswpin {
					c.swapInPS = round2(float64(vm.pswpin-c.prevVM.pswpin) / dt)
				}
				if vm.pswpout >= c.prevVM.pswpout {
					c.swapOutPS = round2(float64(vm.pswpout-c.prevVM.pswpout) / dt)
				}
			}
		}
		c.prevVM = vm
	}
	ds := readDiskStats(c.rootDev)
	if runtime.GOOS != "linux" {
		ds = c.platform.data.disk
	}
	c.updateDisk(ds)
}

func (c *Collector) updateDisk(ds rawDiskStat) {
	prev := c.prevDisk
	if !ds.valid || !prev.valid || ds.readSec < prev.readSec || ds.writeSec < prev.writeSec || ds.reads < prev.reads || ds.writes < prev.writes || ds.readMS < prev.readMS || ds.writeMS < prev.writeMS || ds.ioTimeMS < prev.ioTimeMS {
		c.diskReady = false
		c.diskReadBps, c.diskWriteBps = 0, 0
		c.diskReadIOPS, c.diskWriteIOPS = 0, 0
		c.diskAwaitMS, c.diskUtilPct = 0, 0
		c.prevDisk = ds
		return
	}
	dt := ds.at.Sub(prev.at).Seconds()
	if dt < 0.2 {
		return
	}
	c.prevDisk = ds
	c.diskReady = true
	reads, writes := ds.reads-prev.reads, ds.writes-prev.writes
	c.diskReadBps = uint64(float64(ds.readSec-prev.readSec) * 512 / dt)
	c.diskWriteBps = uint64(float64(ds.writeSec-prev.writeSec) * 512 / dt)
	c.diskReadIOPS = round1(float64(reads) / dt)
	c.diskWriteIOPS = round1(float64(writes) / dt)
	c.diskAwaitMS = 0
	if ops := reads + writes; ops > 0 {
		c.diskAwaitMS = round2(float64((ds.readMS-prev.readMS)+(ds.writeMS-prev.writeMS)) / float64(ops))
	}
	c.diskUtilPct = round1(min(100, float64(ds.ioTimeMS-prev.ioTimeMS)/(dt*10)))
}

func (c *Collector) populateTickHealthLocked(tk *Tick) {
	tk.PSICPUSome10 = c.psiCPUSome10
	tk.PSIMemSome10 = c.psiMemSome10
	tk.PSIMemFull10 = c.psiMemFull10
	tk.PSIIOSome10 = c.psiIOSome10
	tk.PSIIOFull10 = c.psiIOFull10
	tk.MemSwapPct = c.swapPct
	tk.DiskReadBps = c.diskReadBps
	tk.DiskWriteBps = c.diskWriteBps
	tk.DiskReadIOPS = c.diskReadIOPS
	tk.DiskWriteIOPS = c.diskWriteIOPS
	tk.DiskAwaitMS = c.diskAwaitMS
	tk.DiskUtilPct = c.diskUtilPct
	if !c.lastBench.at.IsZero() {
		tk.CPUSchedP99 = c.lastBench.schedP99Us
		tk.MemLatNS = c.lastBench.memLatNS
		tk.DiskReadLatMS = c.lastBench.diskReadLatMS
		tk.DiskWriteLatMS = c.lastBench.diskWriteMS
		tk.DiskFsyncMS = c.lastBench.diskFsyncMS
	}
}

// CollectTick captures a lightweight 1-second sample using cached slow-changing OS fields
// plus zero-write /proc health signals and carried-forward micro-benchmark latencies.
func (c *Collector) CollectTick() Tick {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	cpuPct, memPct, _, _, rxBps, txBps, _, _ := c.sampleFastLocked(now)
	c.sampleHealthProcLocked()
	var freq float64
	if c.cpuFreqOn {
		freq = round1(c.frequency())
	}
	tk := Tick{
		TS:               now.UTC().Unix(),
		CPUPercent:       cpuPct,
		CPUUserPct:       c.cpuUserPct,
		CPUSysPct:        c.cpuSysPct,
		CPUSoftIRQPct:    c.cpuSoftIRQPct,
		CPUIOWaitPct:     c.cpuIOWaitPct,
		CPUStealPct:      c.cpuStealPct,
		CPUFreqMHz:       freq,
		MemPercent:       memPct,
		DiskPercent:      c.diskPct,
		ProcessCount:     c.procCount,
		NetRxBytesPerSec: rxBps,
		NetTxBytesPerSec: txBps,
	}
	c.populateTickHealthLocked(&tk)
	return tk
}

// LastDiskAwaitMS returns the latest observed block device await latency (ms).
func (c *Collector) LastDiskAwaitMS() float64 {
	c.mu.Lock()
	v := c.diskAwaitMS
	c.mu.Unlock()
	return v
}

// LastTickBreakdown copies the most recent CPU breakdown and health signals onto a Tick constructed from Collect().
func (c *Collector) LastTickBreakdown(tk *Tick) {
	c.mu.Lock()
	tk.CPUUserPct = c.cpuUserPct
	tk.CPUSysPct = c.cpuSysPct
	tk.CPUSoftIRQPct = c.cpuSoftIRQPct
	tk.CPUIOWaitPct = c.cpuIOWaitPct
	tk.CPUStealPct = c.cpuStealPct
	c.populateTickHealthLocked(tk)
	c.mu.Unlock()
}

// CollectTopProcesses samples per-process CPU%, RSS, and IO rates, keeping the Top-K busiest entries.
func (c *Collector) CollectTopProcesses(topK int) ProcSnapshot {
	if topK <= 0 {
		topK = 10
	}
	return c.processSnapshot(min(topK, 50), false)
}

// LiveProcesses respects the WSS frame limit, including JSON escaping.
func (c *Collector) LiveProcesses(command bool) ProcSnapshot {
	return c.processSnapshot(0, command)
}

func (c *Collector) processSnapshot(topK int, command bool) ProcSnapshot {
	c.processMu.Lock()
	defer c.processMu.Unlock()

	now := time.Now()
	cur := readRawProcesses()
	var dt float64
	if !c.prevProcsAt.IsZero() {
		dt = now.Sub(c.prevProcsAt).Seconds()
	}
	ticksPerSec := procCPUTicksPerSec()
	entries := make([]ProcEntry, 0, len(cur))
	nextMap := make(map[int32]rawProcSample, len(cur))
	numCPU := float64(runtime.NumCPU())
	if numCPU < 1 {
		numCPU = 1
	}

	for _, p := range cur {
		nextMap[p.pid] = p
		e := ProcEntry{
			PID:      p.pid,
			PPID:     p.ppid,
			Comm:     p.comm,
			State:    p.state,
			Threads:  p.threads,
			RSSBytes: p.rssBytes,
		}
		if prev, ok := c.prevProcs[p.pid]; ok && dt >= 0.2 {
			if p.cpuTicks >= prev.cpuTicks && ticksPerSec > 0 {
				usedSec := float64(p.cpuTicks-prev.cpuTicks) / ticksPerSec
				e.CPUPercent = round1((usedSec / dt) * 100.0)
				maxPct := numCPU * 100.0
				if e.CPUPercent > maxPct {
					e.CPUPercent = round1(maxPct)
				}
			}
			if p.ioRead >= prev.ioRead {
				e.IOReadBps = uint64(float64(p.ioRead-prev.ioRead) / dt)
			}
			if p.ioWrite >= prev.ioWrite {
				e.IOWriteBps = uint64(float64(p.ioWrite-prev.ioWrite) / dt)
			}
		}
		entries = append(entries, e)
	}
	c.prevProcs = nextMap
	c.prevProcsAt = now

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CPUPercent != entries[j].CPUPercent {
			return entries[i].CPUPercent > entries[j].CPUPercent
		}
		return entries[i].RSSBytes > entries[j].RSSBytes
	})
	total := len(entries)
	if topK > 0 && len(entries) > topK {
		entries = entries[:topK]
	}
	if topK == 0 {
		budget := 480 * 1024
		for i := range entries {
			if command && commandLine != nil {
				entries[i].Cmdline = commandLine(entries[i].PID)
			}
			raw, _ := json.Marshal(entries[i])
			budget -= len(raw) + 1
			if budget < 0 {
				entries = entries[:i]
				break
			}
		}
	}
	return ProcSnapshot{
		TS:    now.UTC().Unix(),
		Total: total, Entries: entries,
	}
}

func (c *Collector) Collect() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	cpuPct, memPct, memTotal, memUsed, rxBps, txBps, rxTotal, txTotal := c.sampleFastLocked(now)

	rss := readSelfRSS()
	if rss == 0 {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		rss = ms.Sys
	}

	uptimeSec := readHostUptimeSec()
	if c.bootTime == "" && uptimeSec > 0 {
		c.bootTime = now.UTC().Add(-time.Duration(uptimeSec) * time.Second).Truncate(time.Second).Format(time.RFC3339)
	}

	if c.ifFamAt.IsZero() || now.Sub(c.ifFamAt) >= ifFamRefreshTTL {
		c.hasV4, c.hasV6 = detectIPFamilies()
		c.ifFamAt = now
	}
	hasV4, hasV6 := c.hasV4, c.hasV6
	var pubV4, pubV6 string
	if c.pubIP != nil {
		pubV4, pubV6 = c.pubIP.Get()
	}
	if pubV4 != "" {
		hasV4 = true
	}
	if pubV6 != "" {
		hasV6 = true
	}
	var freq float64
	if c.cpuFreqOn {
		freq = round1(c.frequency())
	}

	// Refresh PSI, swap, vmstat, and block diskstats (all lightweight /proc reads, zero disk writes).
	c.sampleHealthProcLocked()
	if c.healthProbeSec > 0 && (c.lastBench.at.IsZero() || now.Sub(c.lastBench.at) >= time.Duration(c.healthProbeSec)*time.Second) {
		c.runMicroProbeLocked(now)
	}
	health := c.buildHealthLocked(now)

	return Snapshot{
		CPUCores:         runtime.NumCPU(),
		CPUPercent:       cpuPct,
		CPUFreqMHz:       freq,
		Load1:            round2(readLoad1()),
		MemTotalBytes:    memTotal,
		MemUsedBytes:     memUsed,
		MemPercent:       memPct,
		DiskTotalBytes:   c.diskTotal,
		DiskUsedBytes:    c.diskUsed,
		DiskPercent:      c.diskPct,
		DiskPath:         c.diskPath,
		ProcessCount:     c.procCount,
		HostUptimeSec:    uptimeSec,
		HostBootTime:     c.bootTime,
		OSName:           c.osName,
		NetRxBytesPerSec: rxBps,
		NetTxBytesPerSec: txBps,
		NetRxTotalBytes:  rxTotal,
		NetTxTotalBytes:  txTotal,
		AgentPID:         os.Getpid(),
		AgentRSSBytes:    rss,
		AgentGoroutines:  runtime.NumGoroutine(),
		AgentUptimeSec:   uint64(time.Since(c.startedAt).Seconds()),
		HasIPv4:          hasV4,
		HasIPv6:          hasV6,
		PublicIPv4:       pubV4,
		PublicIPv6:       pubV6,
		CollectedAt:      now.UTC().Format(time.RFC3339),
		Health:           &health,
	}
}

func detectIPFamilies() (hasV4, hasV6 bool) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true, false
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsLinkLocalMulticast() {
			continue
		}
		if ipNet.IP.To4() != nil {
			hasV4 = true
		} else {
			hasV6 = true
		}
	}
	return hasV4, hasV6
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
