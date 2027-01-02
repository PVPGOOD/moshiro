package agent

// expand restores only explicitly shared fields from this connection.
// A missing baseline requires a fresh connection and hello.
func (p *HeartbeatPayload) expand(prev *Telemetry) bool {
	t := p.Telemetry
	if p.SameHost {
		if t == nil || t.Health == nil || prev == nil || prev.Health == nil {
			return false
		}
		t.CPUCores = prev.CPUCores
		t.MemTotalBytes = prev.MemTotalBytes
		t.DiskTotalBytes = prev.DiskTotalBytes
		t.DiskPath = prev.DiskPath
		t.HostBootTime = prev.HostBootTime
		t.OSName = prev.OSName
		t.AgentPID = prev.AgentPID
		t.HasIPv4 = prev.HasIPv4
		t.HasIPv6 = prev.HasIPv6
		t.PublicIPv4 = prev.PublicIPv4
		t.PublicIPv6 = prev.PublicIPv6
		t.Health.VirtType = prev.Health.VirtType
		t.Health.Capabilities = prev.Health.Capabilities
		t.Health.CPUModel = prev.Health.CPUModel
		t.Health.CPUBaseMHz = prev.Health.CPUBaseMHz
	}
	if p.SharedBench {
		if t == nil || t.Health == nil || t.Health.BenchAt == "" {
			return false
		}
		for i := range p.TelemetryBatch {
			v := &p.TelemetryBatch[i]
			v.CPUSchedP99 = t.Health.CPUSchedP99
			v.MemLatNS = t.Health.MemLatNS
			v.DiskReadLatMS = t.Health.DiskReadLatMS
			v.DiskWriteLatMS = t.Health.DiskWriteLatMS
			v.DiskFsyncMS = t.Health.DiskFsyncMS
		}
	}
	return true
}
