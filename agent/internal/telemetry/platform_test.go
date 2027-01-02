package telemetry

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiskCounterReset(t *testing.T) {
	var c Collector
	d := rawDiskStat{at: time.Now(), valid: true, reads: 2}
	c.updateDisk(d)
	if c.diskReady {
		t.Fatal("no baseline")
	}
	d.at = d.at.Add(time.Second)
	d.reads++
	d.readSec = 2
	c.updateDisk(d)
	c.updateDisk(d)
	if !c.diskReady || c.diskReadBps != 1024 || c.diskReadIOPS != 1 {
		t.Fatal("invalid rate")
	}
	d.reads = 0
	c.updateDisk(d)
	if c.diskReady || c.diskReadBps != 0 {
		t.Fatal("stale rate")
	}
}

func TestOptionalCounters(t *testing.T) {
	var c Collector
	var zero uint64
	c.platform.data = platformData{Queue: &zero, TCP: &zero, Pressure: 99}
	var h HostHealth
	c.addPlatform(&h)
	if h.Queue == nil || h.TCPCount == nil || h.Pressure != 0 || slices.Contains(h.Capabilities, "disk_io") {
		t.Fatal(h)
	}
}

func TestCommandSummary(t *testing.T) {
	got := commandSummary("app", []string{"--config=private", "--file", "private"})
	if strings.Contains(got, "private") || !strings.Contains(got, "--file") {
		t.Fatal(got)
	}
}
