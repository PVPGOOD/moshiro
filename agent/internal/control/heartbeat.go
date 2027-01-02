package control

import (
	"slices"

	"moshiro-agent/internal/telemetry"
)

// compact only touches the outgoing snapshot and the drained tick buffer.
// Each WSS session starts with a full hello. A capacity or address change resets the baseline.
func (p *HeartbeatPayload) compact(prev telemetry.Snapshot) {
	t := *p.Telemetry
	if t.Health == nil {
		return
	}
	h := *t.Health
	t.Health = &h
	if prev.Health != nil && t.CPUCores == prev.CPUCores &&
		t.MemTotalBytes == prev.MemTotalBytes &&
		t.DiskTotalBytes == prev.DiskTotalBytes &&
		t.DiskPath == prev.DiskPath &&
		t.HostBootTime == prev.HostBootTime &&
		t.OSName == prev.OSName &&
		t.AgentPID == prev.AgentPID &&
		t.HasIPv4 == prev.HasIPv4 &&
		t.HasIPv6 == prev.HasIPv6 &&
		t.PublicIPv4 == prev.PublicIPv4 &&
		t.PublicIPv6 == prev.PublicIPv6 &&
		t.Health.VirtType == prev.Health.VirtType &&
		slices.Equal(t.Health.Capabilities, prev.Health.Capabilities) &&
		t.Health.CPUModel == prev.Health.CPUModel &&
		t.Health.CPUBaseMHz == prev.Health.CPUBaseMHz {
		p.SameHost = true
		t.CPUCores = 0
		t.MemTotalBytes = 0
		t.DiskTotalBytes = 0
		t.DiskPath = ""
		t.HostBootTime = ""
		t.OSName = ""
		t.AgentPID = 0
		t.HasIPv4 = false
		t.HasIPv6 = false
		t.PublicIPv4 = ""
		t.PublicIPv6 = ""
		t.Health.VirtType = ""
		t.Health.Capabilities = nil
		t.Health.CPUModel = ""
		t.Health.CPUBaseMHz = 0
	}
	p.Telemetry = &t
	if h.BenchAt == "" || len(p.TelemetryBatch) == 0 {
		return
	}
	for _, v := range p.TelemetryBatch {
		if v.CPUSchedP99 != h.CPUSchedP99 || v.MemLatNS != h.MemLatNS || v.DiskReadLatMS != h.DiskReadLatMS || v.DiskWriteLatMS != h.DiskWriteLatMS || v.DiskFsyncMS != h.DiskFsyncMS {
			return
		}
	}
	p.SharedBench = true
	for i := range p.TelemetryBatch {
		v := &p.TelemetryBatch[i]
		v.CPUSchedP99 = 0
		v.MemLatNS = 0
		v.DiskReadLatMS = 0
		v.DiskWriteLatMS = 0
		v.DiskFsyncMS = 0
	}
}
