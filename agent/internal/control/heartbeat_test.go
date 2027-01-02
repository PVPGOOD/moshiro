package control

import (
	"encoding/json"
	"testing"

	"moshiro-agent/internal/telemetry"
)

func TestHeartbeatCompact(t *testing.T) {
	s := telemetry.Snapshot{CPUCores: 8, MemTotalBytes: 16384, DiskTotalBytes: 123456, OSName: "macOS", Health: &telemetry.HostHealth{VirtType: "baremetal", CPUModel: "Example", BenchAt: "2027-01-01T00:00:00Z", MemLatNS: 17, CPUSchedP99: 14, DiskReadLatMS: 1, DiskWriteLatMS: 2, DiskFsyncMS: 3}}
	p := HeartbeatPayload{Telemetry: &s}
	for i := range 10 {
		p.TelemetryBatch = append(p.TelemetryBatch, telemetry.Tick{TS: int64(i + 1), CPUPercent: float64(i), MemLatNS: 17, CPUSchedP99: 14, DiskReadLatMS: 1, DiskWriteLatMS: 2, DiskFsyncMS: 3})
	}
	before, _ := json.Marshal(p)
	p.compact(s)
	after, _ := json.Marshal(p)
	if !p.SameHost || !p.SharedBench || len(after) >= len(before) || p.Telemetry.Health.CPUModel != "" || p.TelemetryBatch[9].MemLatNS != 0 || p.TelemetryBatch[9].CPUPercent != 9 || s.Health.CPUModel == "" {
		t.Fatal("invalid compact heartbeat")
	}
	t.Logf("JSON bytes %d -> %d", len(before), len(after))
	next := s
	next.MemTotalBytes *= 2
	p = HeartbeatPayload{Telemetry: &next, TelemetryBatch: []telemetry.Tick{{MemLatNS: 1}}}
	p.compact(s)
	if p.SameHost || p.SharedBench || p.Telemetry.MemTotalBytes != 32768 || p.TelemetryBatch[0].MemLatNS != 1 {
		t.Fatal("lost changed capacity or mixed benchmark")
	}
}
