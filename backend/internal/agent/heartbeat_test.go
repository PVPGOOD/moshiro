package agent

import "testing"

func TestHeartbeatExpand(t *testing.T) {
	prev := &Telemetry{CPUCores: 4, MemTotalBytes: 100, CPUPercent: 82, Health: &HostHealth{VirtType: "baremetal", CPUModel: "Example"}}
	p := HeartbeatPayload{SameHost: true, SharedBench: true, Telemetry: &Telemetry{Health: &HostHealth{BenchAt: "now", MemLatNS: 99}}, TelemetryBatch: []TelemetryTick{{TS: 1}}}
	if p.expand(nil) {
		t.Fatal("accepted missing baseline")
	}
	if !p.expand(prev) || p.Telemetry.CPUPercent != 0 || p.Telemetry.MemTotalBytes != 100 || p.Telemetry.Health.CPUModel != "Example" || p.TelemetryBatch[0].MemLatNS != 99 {
		t.Fatal("incorrect telemetry reconstruction")
	}
}
func TestOversellOnlyForVirtualMachines(t *testing.T) {
	for _, kind := range []string{"baremetal", "", "container", "kvm"} {
		h := HostHealth{VirtType: kind, OversellLabel: "stale", OversellScore: 88}
		h.describeHost()
		if h.OversellSupported != (kind == "kvm") || h.VirtLabel == "" || (!h.OversellSupported && (h.OversellLabel != "" || h.OversellScore != 0)) {
			t.Fatalf("bad host label for %q", kind)
		}
	}
}
