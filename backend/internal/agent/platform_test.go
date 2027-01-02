package agent

import "testing"

func TestPlatformHeartbeat(t *testing.T) {
	prev := Telemetry{Health: &HostHealth{Capabilities: []string{"trace_icmp", "memory_pressure"}}}
	var n uint64
	p := HeartbeatPayload{SameHost: true, Telemetry: &Telemetry{Health: &HostHealth{VirtType: "vm", Pressure: 2, TCPCount: &n}}}
	if !p.expand(&prev) {
		t.Fatal("missing baseline")
	}
	v := FilterPublicTelemetry(p.Telemetry, DisplayTelemetryFields{Health: true, Memory: true})
	if v.Health.OversellSupported || v.Health.PressureLabel != "警告" || v.Health.TCPCount != nil || p.Telemetry.Health.TCPCount == nil {
		t.Fatal(v.Health)
	}
}
