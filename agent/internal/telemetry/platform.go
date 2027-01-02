package telemetry

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"
)

type platformData struct {
	TCP, Queue, PageTotal, PageUsed *uint64
	Commit, Temp                    *float64
	Pressure                        uint32
	MHz                             float64
	disk                            rawDiskStat
	psi                             bool
}

type platformCache struct {
	data    platformData
	pending chan platformData
	next    time.Time
}

var commandLine func(int32) string
var samplePlatform func(context.Context, bool) platformData

// Called under the collector lock. Never wait for sensors on the heartbeat path.
func (p *platformCache) refresh(freq bool) {
	if samplePlatform == nil {
		return
	}
	if p.pending != nil {
		select {
		case p.data = <-p.pending:
			p.pending = nil
		default:
			return
		}
	}
	if time.Now().Before(p.next) {
		return
	}
	p.next = time.Now().Add(30 * time.Second)
	ch := make(chan platformData, 1)
	p.pending = ch
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ch <- samplePlatform(ctx, freq)
	}()
}

func (c *Collector) frequency() float64 {
	if runtime.GOOS == "darwin" {
		return c.platform.data.MHz
	}
	return readCPUFreqMHz()
}

func (c *Collector) addPlatform(h *HostHealth) {
	p := c.platform.data
	caps := []string{"trace_icmp"}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		caps = append(caps, "trace_udp")
	}
	if runtime.GOOS == "linux" {
		caps = append(caps, "trace_tcp", "steal")
		if c.prevVM.valid {
			caps = append(caps, "vmstat")
		}
		if p.psi {
			caps = append(caps, "psi")
		}
		if c.diskReady {
			caps = append(caps, "disk_latency")
		}
	}
	if c.diskReady {
		caps = append(caps, "disk_io")
	}
	if p.TCP != nil {
		caps = append(caps, "tcp_established")
		h.TCPCount = p.TCP
	}
	if p.Temp != nil && *p.Temp > 0 && *p.Temp < 150 {
		caps = append(caps, "cpu_temp")
		h.Temperature = p.Temp
	}
	if p.Commit != nil {
		caps = append(caps, "commit")
		h.Commit = p.Commit
	}
	if p.Queue != nil {
		caps = append(caps, "processor_queue")
		h.Queue = p.Queue
	}
	if p.Pressure == 1 || p.Pressure == 2 || p.Pressure == 4 {
		caps = append(caps, "memory_pressure")
		h.Pressure = p.Pressure
	}
	if p.PageTotal != nil && p.PageUsed != nil {
		caps = append(caps, "pagefile")
	}
	h.Capabilities = caps
}

// Keep option names only. Positional values may contain credentials or private paths.
func commandSummary(name string, args []string) string {
	var b strings.Builder
	b.WriteString(name)
	for _, a := range args {
		if b.Len() > maxCmdlineBytes {
			break
		}
		flag, _, _ := strings.Cut(a, "=")
		if strings.HasPrefix(flag, "--") && len(flag) <= 40 && strings.Trim(flag, "-abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == "" {
			b.WriteString(" " + flag)
		} else {
			b.WriteString(" …")
		}
	}
	return SanitizeCmdline(b.String())
}

func readable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
