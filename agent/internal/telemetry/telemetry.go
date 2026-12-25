package telemetry

import (
	"math"
	"net"
	"os"
	"runtime"
	"sync"
	"time"
)

const (
	diskRefreshTTL  = 30 * time.Second
	procRefreshTTL  = 15 * time.Second
	ifFamRefreshTTL = 60 * time.Second
)

// Tick is a compact 1-second telemetry sample batched in heartbeats for sub-3s resolution at minimal bandwidth.
type Tick struct {
	TS               int64   `json:"ts"`
	CPUPercent       float64 `json:"cpu"`
	MemPercent       float64 `json:"mem"`
	DiskPercent      float64 `json:"disk"`
	ProcessCount     int     `json:"proc,omitempty"`
	NetRxBytesPerSec uint64  `json:"rx"`
	NetTxBytesPerSec uint64  `json:"tx"`
}

// Snapshot matches backend agent.Telemetry.
type Snapshot struct {
	CPUCores         int     `json:"cpu_cores"`
	CPUPercent       float64 `json:"cpu_percent"`
	Load1            float64 `json:"load1,omitempty"`
	MemTotalBytes    uint64  `json:"mem_total_bytes"`
	MemUsedBytes     uint64  `json:"mem_used_bytes"`
	MemPercent       float64 `json:"mem_percent"`
	DiskTotalBytes   uint64  `json:"disk_total_bytes"`
	DiskUsedBytes    uint64  `json:"disk_used_bytes"`
	DiskPercent      float64 `json:"disk_percent"`
	DiskPath         string  `json:"disk_path,omitempty"`
	ProcessCount     int     `json:"process_count"`
	HostUptimeSec    uint64  `json:"host_uptime_sec"`
	HostBootTime     string  `json:"host_boot_time,omitempty"`
	OSName           string  `json:"os_name,omitempty"`
	NetRxBytesPerSec uint64  `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec uint64  `json:"net_tx_bytes_per_sec"`
	NetRxTotalBytes  uint64  `json:"net_rx_total_bytes,omitempty"`
	NetTxTotalBytes  uint64  `json:"net_tx_total_bytes,omitempty"`
	AgentPID         int     `json:"agent_pid,omitempty"`
	AgentRSSBytes    uint64  `json:"agent_rss_bytes,omitempty"`
	AgentGoroutines  int     `json:"agent_goroutines,omitempty"`
	AgentUptimeSec   uint64  `json:"agent_uptime_sec,omitempty"`
	HasIPv4          bool    `json:"has_ipv4,omitempty"`
	HasIPv6          bool    `json:"has_ipv6,omitempty"`
	PublicIPv4       string  `json:"public_ipv4,omitempty"`
	PublicIPv6       string  `json:"public_ipv6,omitempty"`
	CollectedAt      string  `json:"collected_at,omitempty"`
}

type cpuSample struct {
	idle  uint64
	total uint64
	valid bool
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
	prevNet   netSample
	pubIP     *publicIPCache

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
}

func NewCollector() *Collector {
	c := &Collector{
		startedAt: time.Now(),
		pubIP:     newPublicIPCache(),
		osName:    readOSName(),
	}
	if s, ok := readCPUSample(); ok {
		c.prevCPU = s
	}
	if rx, tx, ok := readNetBytes(); ok {
		c.prevNet = netSample{rx: rx, tx: tx, at: time.Now(), valid: true}
	}
	return c
}

func (c *Collector) sampleFastLocked(now time.Time) (cpuPct, memPct float64, memTotal, memUsed, rxBps, txBps, rxTotal, txTotal uint64) {
	if cur, ok := readCPUSample(); ok {
		if c.prevCPU.valid && cur.total > c.prevCPU.total {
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
			}
		}
		c.prevCPU = cur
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

// CollectTick captures a lightweight 1-second sample using cached slow-changing OS fields.
func (c *Collector) CollectTick() Tick {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	cpuPct, memPct, _, _, rxBps, txBps, _, _ := c.sampleFastLocked(now)
	return Tick{
		TS:               now.UTC().Unix(),
		CPUPercent:       cpuPct,
		MemPercent:       memPct,
		DiskPercent:      c.diskPct,
		ProcessCount:     c.procCount,
		NetRxBytesPerSec: rxBps,
		NetTxBytesPerSec: txBps,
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
	bootTime := ""
	if uptimeSec > 0 {
		bootTime = now.UTC().Add(-time.Duration(uptimeSec) * time.Second).Truncate(time.Second).Format(time.RFC3339)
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
	return Snapshot{
		CPUCores:         runtime.NumCPU(),
		CPUPercent:       cpuPct,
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
		HostBootTime:     bootTime,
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
