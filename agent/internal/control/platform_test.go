package control

import (
	"moshiro-agent/internal/telemetry"
	"testing"
)

func TestCapabilitiesCompact(t *testing.T) {
	prev := telemetry.Snapshot{Health: &telemetry.HostHealth{Capabilities: []string{"trace_icmp"}}}
	p := HeartbeatPayload{Telemetry: &prev}
	p.compact(prev)
	if !p.SameHost || p.Telemetry.Health.Capabilities != nil || len(prev.Health.Capabilities) != 1 {
		t.Fatal("unchanged capabilities not compacted")
	}
	cur := telemetry.Snapshot{Health: &telemetry.HostHealth{Capabilities: []string{"trace_icmp", "disk_io"}}}
	p = HeartbeatPayload{Telemetry: &cur}
	p.compact(prev)
	if p.SameHost || len(p.Telemetry.Health.Capabilities) != 2 {
		t.Fatal("missing capability change")
	}
}
