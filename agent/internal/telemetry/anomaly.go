package telemetry

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

const (
	anomalyCooldown        = 15 * time.Second
	sustainedCooldown      = 120 * time.Second
	oscillationCooldown    = 60 * time.Second
	cpuSpikeThreshold      = 85.0
	cpuSustainedThreshold  = 80.0
	cpuSustainedConsecTick = 30
	oscWindowTicks         = 30
	oscMinSamples          = 6
	oscMinRangePct         = 50.0
	oscMinSwingPct         = 35.0
	oscMinSwings           = 4
	stealSpikeThresh       = 15.0
	ioWaitSpikeThresh      = 30.0
	memSpikeThreshold      = 90.0
	diskAwaitSpikeMS       = 25.0
	spikeConsecTicks       = 2
	maxRingTicks           = 120
	maxCmdlineBytes        = 200
)

var (
	reSecretFlag = regexp.MustCompile(`(?i)(--?(?:password|passwd|pwd|token|secret|api[-_]?key|auth|bearer)[=\s]+)([^\s"']+|"[^"]*"|'[^']*')`)
	reURLCreds   = regexp.MustCompile(`(://[^/\s:@]+:)([^/\s@]+)(@)`)
	reAuthHeader = regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)([^\s"']+)`)
)

// SanitizeCmdline redacts common credential patterns and caps length for safe persistence.
func SanitizeCmdline(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = reURLCreds.ReplaceAllString(s, `${1}***${3}`)
	s = reAuthHeader.ReplaceAllString(s, `${1}***`)
	s = reSecretFlag.ReplaceAllString(s, `${1}***`)
	if len(s) > maxCmdlineBytes {
		s = s[:maxCmdlineBytes] + "..."
	}
	return s
}

// AnomalyEvent captures a transient spike, sustained high load, or sawtooth oscillation
// along with exact CPU breakdown, immediate Top-K processes, and the recent 1s tick slice.
type AnomalyEvent struct {
	TS            int64       `json:"ts"`
	Kind          string      `json:"kind"` // cpu_high | cpu_sustained_high | cpu_oscillation | steal_high | iowait_high | mem_high | disk_slow
	Severity      string      `json:"severity"`
	Reason        string      `json:"reason"`
	PeakValue     float64     `json:"peak_value"`
	CPUPct        float64     `json:"cpu_pct"`
	CPUUserPct    float64     `json:"cpu_user_pct,omitempty"`
	CPUSysPct     float64     `json:"cpu_sys_pct,omitempty"`
	CPUSoftIRQPct float64     `json:"cpu_softirq_pct,omitempty"`
	CPUIOWaitPct  float64     `json:"cpu_iowait_pct,omitempty"`
	CPUStealPct   float64     `json:"cpu_steal_pct,omitempty"`
	MemPct        float64     `json:"mem_pct"`
	DiskPct       float64     `json:"disk_pct"`
	Load1         float64     `json:"load1,omitempty"`
	PSICPUSome10  float64     `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10  float64     `json:"psi_mem_some10,omitempty"`
	PSIIOSome10   float64     `json:"psi_io_some10,omitempty"`
	DiskAwaitMS   float64     `json:"disk_await_ms,omitempty"`
	DiskFsyncMS   float64     `json:"disk_fsync_ms,omitempty"`
	MemLatNS      float64     `json:"mem_lat_ns,omitempty"`
	Processes     []ProcEntry `json:"processes,omitempty"`
	RawTicks      []Tick      `json:"raw_ticks,omitempty"`
}

// AnomalyDetector inspects 1-second ticks with a fixed ring buffer and fires rate-limited
// triggers for spikes, sustained high CPU (>=80% for 30s), and sawtooth oscillation (0->80->0->80).
type AnomalyDetector struct {
	consec    map[string]int
	lastSent  map[string]time.Time
	ring      []Tick
	sustained int
}

func NewAnomalyDetector() *AnomalyDetector {
	return &AnomalyDetector{
		consec:   make(map[string]int),
		lastSent: make(map[string]time.Time),
		ring:     make([]Tick, 0, maxRingTicks),
	}
}

// RecentTicks returns a copy of up to the last limit 1-second ticks from the detector ring buffer.
func (d *AnomalyDetector) RecentTicks(limit int) []Tick {
	if limit <= 0 || limit > len(d.ring) {
		limit = len(d.ring)
	}
	if limit == 0 {
		return nil
	}
	out := make([]Tick, limit)
	copy(out, d.ring[len(d.ring)-limit:])
	return out
}

// Evaluate checks one Tick and returns the highest-priority triggered anomaly kind, reason, severity, and peak value.
func (d *AnomalyDetector) Evaluate(now time.Time, tk Tick, diskAwaitMS float64) (kind, severity, reason string, peak float64, triggered bool) {
	if len(d.ring) >= maxRingTicks {
		copy(d.ring, d.ring[1:])
		d.ring[len(d.ring)-1] = tk
	} else {
		d.ring = append(d.ring, tk)
	}

	if tk.CPUPercent >= cpuSustainedThreshold {
		d.sustained++
	} else {
		d.sustained = 0
	}

	tryFire := func(k, sev, msg string, val float64, cd time.Duration) {
		if last, ok := d.lastSent[k]; ok && now.Sub(last) < cd {
			return
		}
		if !triggered {
			triggered = true
			kind, severity, reason, peak = k, sev, msg, val
			d.lastSent[k] = now
		}
	}

	check := func(k string, hit bool, val float64, sev, msg string, minConsec int, cd time.Duration) {
		if !hit {
			d.consec[k] = 0
			return
		}
		d.consec[k]++
		if d.consec[k] < minConsec {
			return
		}
		tryFire(k, sev, msg, val, cd)
	}

	cpuSev := "warning"
	if tk.CPUPercent >= 95 {
		cpuSev = "critical"
	}
	check("steal_high", tk.CPUStealPct >= stealSpikeThresh, tk.CPUStealPct, "critical", "CPU Steal 飙升，疑似母鸡超售抢占", spikeConsecTicks, anomalyCooldown)
	check("iowait_high", tk.CPUIOWaitPct >= ioWaitSpikeThresh, tk.CPUIOWaitPct, "warning", "CPU IOWait 飙升，存在磁盘阻塞", spikeConsecTicks, anomalyCooldown)

	// Sustained high CPU (>= 80% for 30+ consecutive seconds).
	if d.sustained >= cpuSustainedConsecTick {
		msg := fmt.Sprintf("CPU 连续 %ds 维持在 %.0f%% 以上", d.sustained, cpuSustainedThreshold)
		tryFire("cpu_sustained_high", "critical", msg, tk.CPUPercent, sustainedCooldown)
	}

	// Sawtooth / oscillating CPU spikes (e.g. 0 -> 80 -> 0 -> 80 -> 0 within 30s).
	if len(d.ring) >= oscMinSamples {
		start := len(d.ring) - oscWindowTicks
		if start < 0 {
			start = 0
		}
		win := d.ring[start:]
		minCPU, maxCPU := win[0].CPUPercent, win[0].CPUPercent
		swings := 0
		for i := 1; i < len(win); i++ {
			c := win[i].CPUPercent
			if c < minCPU {
				minCPU = c
			}
			if c > maxCPU {
				maxCPU = c
			}
			if math.Abs(c-win[i-1].CPUPercent) >= oscMinSwingPct {
				swings++
			}
		}
		if (maxCPU-minCPU) >= oscMinRangePct && swings >= oscMinSwings {
			msg := fmt.Sprintf("CPU %ds 内剧烈起伏 %d 次 (%.0f%%–%.0f%%)，疑似周期性毛刺或抢占", len(win), swings, minCPU, maxCPU)
			tryFire("cpu_oscillation", "warning", msg, maxCPU, oscillationCooldown)
		}
	}

	check("cpu_high", tk.CPUPercent >= cpuSpikeThreshold, tk.CPUPercent, cpuSev, "CPU 使用率触发高负载尖峰", spikeConsecTicks, anomalyCooldown)
	check("mem_high", tk.MemPercent >= memSpikeThreshold, tk.MemPercent, "warning", "内存占用超过告警阈值", spikeConsecTicks, anomalyCooldown)
	check("disk_slow", diskAwaitMS >= diskAwaitSpikeMS, diskAwaitMS, "warning", "磁盘队列延迟偏高", 1, anomalyCooldown)
	return
}

// BuildAnomalyEvent snapshots current host signals + Top-K processes (without command lines)
// right at the moment a spike, sustained load, or oscillation fires.
func (c *Collector) BuildAnomalyEvent(tk Tick, kind, severity, reason string, peak float64, topK int, rawTicks []Tick) AnomalyEvent {
	var procs ProcSnapshot
	if topK > 0 {
		procs = c.CollectTopProcesses(topK)
	}
	c.mu.Lock()
	h := c.buildHealthLocked(time.Now())
	c.mu.Unlock()
	ts := tk.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return AnomalyEvent{
		TS:            ts,
		Kind:          kind,
		Severity:      severity,
		Reason:        reason,
		PeakValue:     round2(peak),
		CPUPct:        tk.CPUPercent,
		CPUUserPct:    tk.CPUUserPct,
		CPUSysPct:     tk.CPUSysPct,
		CPUSoftIRQPct: tk.CPUSoftIRQPct,
		CPUIOWaitPct:  tk.CPUIOWaitPct,
		CPUStealPct:   tk.CPUStealPct,
		MemPct:        tk.MemPercent,
		DiskPct:       tk.DiskPercent,
		Load1:         round2(readLoad1()),
		PSICPUSome10:  h.PSICPUSome10,
		PSIMemSome10:  h.PSIMemSome10,
		PSIIOSome10:   h.PSIIOSome10,
		DiskAwaitMS:   h.DiskAwaitMS,
		DiskFsyncMS:   h.DiskFsyncMS,
		MemLatNS:      h.MemLatNS,
		Processes:     procs.Entries,
		RawTicks:      rawTicks,
	}
}
