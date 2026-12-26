package console

import (
	"context"
	"errors"
	"strings"
	"time"

	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
)

func mcpObjSchema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props}
}

func mcpStrArg(args map[string]any, k, def string) string {
	if args == nil {
		return def
	}
	if v, ok := args[k].(string); ok && v != "" {
		return v
	}
	return def
}

func mcpInt64Arg(args map[string]any, k string, def int64) int64 {
	if args == nil {
		return def
	}
	if v, ok := args[k].(float64); ok {
		return int64(v)
	}
	return def
}

func mcpBoolArg(args map[string]any, k string, def bool) bool {
	if args == nil {
		return def
	}
	if v, ok := args[k].(bool); ok {
		return v
	}
	return def
}

func parseRangeWindow(rangeStr string, fromArg, toArg int64, defaultSec int64) (int64, int64) {
	now := time.Now().UTC().Unix()
	if fromArg > 0 || toArg > 0 {
		return metrics.ClampExactRange(fromArg, toArg, defaultSec)
	}
	var sec int64
	switch strings.ToLower(strings.TrimSpace(rangeStr)) {
	case "15m":
		sec = 15 * 60
	case "1h":
		sec = 3600
	case "6h":
		sec = 6 * 3600
	case "12h":
		sec = 12 * 3600
	case "24h", "1d":
		sec = 86400
	case "3d":
		sec = 3 * 86400
	case "7d":
		sec = 7 * 86400
	case "30d":
		sec = 30 * 86400
	case "90d":
		sec = 90 * 86400
	default:
		sec = defaultSec
	}
	if sec <= 0 {
		sec = 86400
	}
	return metrics.ClampExactRange(now-sec, now, sec)
}

func parseFieldSet(args map[string]any) (cpu, freq, mem, disk, netF, proc bool) {
	raw, ok := args["fields"].([]any)
	if !ok || len(raw) == 0 {
		return true, true, true, true, true, true
	}
	for _, it := range raw {
		s, ok := it.(string)
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "cpu":
			cpu = true
		case "freq", "cpu_freq", "cpu_freq_mhz":
			freq = true
		case "mem", "memory":
			mem = true
		case "disk":
			disk = true
		case "net", "network", "bandwidth":
			netF = true
		case "proc", "process":
			proc = true
		}
	}
	if !cpu && !freq && !mem && !disk && !netF && !proc {
		return true, true, true, true, true, true
	}
	return
}

func (c *Console) resolveNodeID(ctx context.Context, args map[string]any) (int64, string, error) {
	if v, ok := args["node_id"].(float64); ok && int64(v) > 0 {
		n, err := c.agents.GetNode(ctx, int64(v))
		if err != nil {
			return 0, "", err
		}
		return n.ID, n.Name, nil
	}
	if name, ok := args["name"].(string); ok && strings.TrimSpace(name) != "" {
		n, err := c.agents.GetNodeByName(ctx, strings.TrimSpace(name))
		if err != nil {
			return 0, "", err
		}
		return n.ID, n.Name, nil
	}
	return 0, "", errors.New("node_id or name is required")
}

func compactTelemetryResponse(pts []metrics.TelemetryPoint, cpu, freq, mem, disk, netF, proc bool) map[string]any {
	cols := []string{"ts"}
	if cpu {
		cols = append(cols, "cpu_avg", "cpu_min", "cpu_max")
	}
	if freq {
		cols = append(cols, "cpu_freq_avg_mhz", "cpu_freq_min_mhz", "cpu_freq_max_mhz")
	}
	if mem {
		cols = append(cols, "mem_avg")
	}
	if disk {
		cols = append(cols, "disk_avg")
	}
	if netF {
		cols = append(cols, "net_rx_avg_bps", "net_tx_avg_bps")
	}
	if proc {
		cols = append(cols, "proc_avg", "proc_max")
	}
	val := func(p *float64) any {
		if p == nil {
			return nil
		}
		return *p
	}
	ival := func(p *int) any {
		if p == nil {
			return nil
		}
		return *p
	}
	rows := make([][]any, 0, len(pts))
	for _, pt := range pts {
		r := make([]any, 0, len(cols))
		r = append(r, pt.TS)
		if cpu {
			r = append(r, val(pt.CPUAvg), val(pt.CPUMin), val(pt.CPUMax))
		}
		if freq {
			r = append(r, val(pt.CPUFreqAvgMHz), val(pt.CPUFreqMinMHz), val(pt.CPUFreqMaxMHz))
		}
		if mem {
			r = append(r, val(pt.MemAvg))
		}
		if disk {
			r = append(r, val(pt.DiskAvg))
		}
		if netF {
			r = append(r, val(pt.NetRxAvgBps), val(pt.NetTxAvgBps))
		}
		if proc {
			r = append(r, val(pt.ProcessAvg), ival(pt.ProcessMax))
		}
		rows = append(rows, r)
	}
	return map[string]any{"cols": cols, "rows": rows}
}

func (c *Console) registerMCPOpsTools(srv *mcp.Server) {
	c.registerMCPTelemetryTools(srv)
	c.registerMCPAccountingTools(srv)
	c.registerMCPStorageTools(srv)
	c.registerMCPAuditTrafficTools(srv)
}
