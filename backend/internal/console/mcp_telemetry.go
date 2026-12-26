package console

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
)

func (c *Console) registerMCPTelemetryTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "agents_telemetry_history",
			Description: "查询节点历史 CPU 使用率、CPU 频率（MHz）、内存、磁盘、带宽与进程数（90 天内支持分钟级压缩块透明查询；format=compact 返回列式数组以节省 token）",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":    map[string]any{"type": "number", "description": "节点 ID"},
				"name":       map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"range":      map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 3d / 7d / 30d / 90d"},
				"from":       map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":         map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"step_sec":   map[string]any{"type": "number", "description": "聚合步长秒（60=分钟级，300/600/3600 等）"},
				"fields":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "字段筛选：cpu / freq / mem / disk / net / proc"},
				"max_points": map[string]any{"type": "number", "description": "最大返回点数，默认 1440，上限 4320"},
				"format":     map[string]any{"type": "string", "description": "compact / jsonl / json"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				step := mcpInt64Arg(args, "step_sec", 60)
				if step < 60 {
					step = 60
				}
				maxPts := int(mcpInt64Arg(args, "max_points", 1440))
				if maxPts <= 0 || maxPts > 4320 {
					maxPts = 1440
				}
				cpu, freq, mem, disk, netF, proc := parseFieldSet(args)
				pts, err := ms.QueryTelemetryMinutely(ctx, nodeID, fromTS, toTS, step, cpu, freq, mem, disk, netF, proc)
				if err != nil {
					return nil, err
				}
				if len(pts) > maxPts {
					stride := float64(len(pts)-1) / float64(maxPts-1)
					sampled := make([]metrics.TelemetryPoint, 0, maxPts)
					for i := 0; i < maxPts; i++ {
						idx := int(float64(i)*stride + 0.5)
						if idx >= len(pts) {
							idx = len(pts) - 1
						}
						sampled = append(sampled, pts[idx])
					}
					pts = sampled
				}
				if strings.EqualFold(mcpStrArg(args, "format", ""), "compact") {
					out := compactTelemetryResponse(pts, cpu, freq, mem, disk, netF, proc)
					out["node_id"] = nodeID
					out["name"] = nodeName
					out["from"] = fromTS
					out["to"] = toTS
					out["step_sec"] = step
					return out, nil
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "from": fromTS, "to": toTS, "step_sec": step, "count": len(pts), "points": pts}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_telemetry_write",
			Description: "向指定节点写入或补录遥测采样点（CPU、频率 MHz、内存、磁盘、带宽与进程数）",
			Scope:       apikey.ScopeTelemetryWrite,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"samples": map[string]any{"type": "array", "description": "采样点数组：[{ts, cpu, cpu_freq_mhz, mem, disk, proc, rx_bps, tx_bps}]"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				rawList, ok := args["samples"].([]any)
				if !ok || len(rawList) == 0 {
					return nil, errors.New("samples array is required")
				}
				if len(rawList) > 1440 {
					rawList = rawList[:1440]
				}
				samples := make([]metrics.TelemetrySample, 0, len(rawList))
				for _, item := range rawList {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					sm := metrics.TelemetrySample{NodeID: nodeID, TS: mcpInt64Arg(m, "ts", time.Now().UTC().Unix())}
					if v, ok := m["cpu"].(float64); ok {
						sm.CPUPercent = v
					}
					if v, ok := m["cpu_freq_mhz"].(float64); ok {
						sm.CPUFreqMHz = v
					}
					if v, ok := m["mem"].(float64); ok {
						sm.MemPercent = v
					}
					if v, ok := m["disk"].(float64); ok {
						sm.DiskPercent = v
					}
					if v, ok := m["proc"].(float64); ok {
						sm.ProcessCount = int(v)
					}
					if v, ok := m["rx_bps"].(float64); ok && v > 0 {
						sm.NetRxBytesPerSec = uint64(v)
					}
					if v, ok := m["tx_bps"].(float64); ok && v > 0 {
						sm.NetTxBytesPerSec = uint64(v)
					}
					samples = append(samples, sm)
				}
				if err := ms.RecordTelemetryBatch(ctx, samples); err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_telemetry_write", Actor: "key:" + key.Name, Target: nodeName, Detail: strconv.Itoa(len(samples)) + " samples"})
				return map[string]any{"written": len(samples), "node_id": nodeID, "name": nodeName}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_telemetry_delete",
			Description: "按节点与时间窗删除遥测数据（含压缩块重写，支持 dry_run 预览）",
			Scope:       apikey.ScopeTelemetryWrite,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"dry_run": map[string]any{"type": "boolean", "description": "默认 false；true 仅统计影响行数"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				fromTS, toTS := mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0)
				if fromTS <= 0 || toTS < fromTS {
					return nil, errors.New("valid from and to timestamps are required")
				}
				dryRun := mcpBoolArg(args, "dry_run", false)
				n, err := ms.DeleteTelemetryRange(ctx, nodeID, fromTS, toTS, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_telemetry_deleted", Actor: "key:" + key.Name, Target: nodeName, Detail: strconv.FormatInt(n, 10) + " rows"})
				}
				return map[string]any{"dry_run": dryRun, "affected": n, "node_id": nodeID, "name": nodeName}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_process_history",
			Description: "查询节点历史分钟级 Top-K 进程快照（支持按时间窗、PID、进程名与排序维度 cpu/mem/io/net 筛选）",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":   map[string]any{"type": "number", "description": "节点 ID"},
				"name":      map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"range":     map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 7d / 30d / 90d"},
				"from":      map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":        map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"pid":       map[string]any{"type": "number", "description": "可选：按 PID 过滤"},
				"proc_name": map[string]any{"type": "string", "description": "可选：按进程名子串过滤"},
				"sort_by":   map[string]any{"type": "string", "description": "cpu / mem / io / net"},
				"limit":     map[string]any{"type": "number", "description": "每快照返回进程数，默认 15"},
				"max_snaps": map[string]any{"type": "number", "description": "最多返回快照数，默认 60"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "1h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 3600)
				snaps, err := ms.QueryProcHistory(ctx, metrics.ProcQueryOptions{
					NodeID:   nodeID,
					FromTS:   fromTS,
					ToTS:     toTS,
					PID:      int32(mcpInt64Arg(args, "pid", 0)),
					Name:     mcpStrArg(args, "proc_name", ""),
					SortBy:   mcpStrArg(args, "sort_by", "cpu"),
					Limit:    int(mcpInt64Arg(args, "limit", 15)),
					MaxSnaps: int(mcpInt64Arg(args, "max_snaps", 60)),
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "from": fromTS, "to": toTS, "count": len(snaps), "snapshots": snaps}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_process_snapshot",
			Description: "通过 WSS 实时触发指定在线 Agent 抓取一次 Top-K 进程快照并落库",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"top_k":   map[string]any{"type": "number", "description": "返回进程数，默认 20，最大 50"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				snap, err := c.agentHub.RequestProcSnapshot(ctx, nodeID, int(mcpInt64Arg(args, "top_k", 20)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "snapshot": snap}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_process_prune",
			Description: "清理指定天数前的历史进程快照与压缩块（支持 dry_run）",
			Scope:       apikey.ScopeTelemetryWrite,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":         map[string]any{"type": "number", "description": "可选：仅清理指定节点"},
				"older_than_days": map[string]any{"type": "number", "description": "清理多少天前的数据，默认 30"},
				"dry_run":         map[string]any{"type": "boolean", "description": "true 仅统计"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				days := int(mcpInt64Arg(args, "older_than_days", 30))
				if days < 1 {
					days = 1
				}
				cutoff := time.Now().UTC().AddDate(0, 0, -days).Unix()
				nodeID := mcpInt64Arg(args, "node_id", 0)
				dryRun := mcpBoolArg(args, "dry_run", false)
				hotN, chunkN, err := ms.PruneProcHistory(ctx, nodeID, cutoff, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_proc_pruned", Actor: "key:" + key.Name, Target: strconv.FormatInt(nodeID, 10), Detail: strconv.Itoa(days) + "d"})
				}
				return map[string]any{"dry_run": dryRun, "hot_rows": hotN, "chunk_rows": chunkN, "older_than_days": days}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_collect_policy_get",
			Description: "读取单台或全部 Agent 节点的采集策略（采样周期、上报周期、CPU 频率开关、Top-K 进程采样频率与数量）",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：仅查看指定节点"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				targetID := mcpInt64Arg(args, "node_id", 0)
				view, err := c.agents.ListNodes(ctx)
				if err != nil {
					return nil, err
				}
				type policyView struct {
					NodeID             int64  `json:"node_id"`
					Name               string `json:"name"`
					TelemetrySampleSec int    `json:"telemetry_sample_sec"`
					TelemetryReportSec int    `json:"telemetry_report_sec"`
					LightReportSec     int    `json:"light_report_sec"`
					CPUFreqEnabled     bool   `json:"cpu_freq_enabled"`
					ProcSampleSec      int    `json:"proc_sample_sec"`
					ProcTopK           int    `json:"proc_top_k"`
					ConfigVersion      int    `json:"config_version"`
					ConfigSyncState    string `json:"config_sync_state"`
				}
				out := make([]policyView, 0, len(view.Items))
				for _, n := range view.Items {
					if targetID > 0 && n.ID != targetID {
						continue
					}
					out = append(out, policyView{
						NodeID:             n.ID,
						Name:               n.Name,
						TelemetrySampleSec: n.TelemetrySampleSec,
						TelemetryReportSec: n.TelemetryReportSec,
						LightReportSec:     n.LightReportSec,
						CPUFreqEnabled:     n.CPUFreqEnabled,
						ProcSampleSec:      n.ProcSampleSec,
						ProcTopK:           n.ProcTopK,
						ConfigVersion:      n.ConfigVersion,
						ConfigSyncState:    n.ConfigSyncState,
					})
				}
				return out, nil
			},
		},
		mcp.Tool{
			Name:        "agents_collect_policy_set",
			Description: "修改节点采集策略并即时下发 WSS config.sync（CPU 频率采集开关、进程 Top-K 个数与周期、遥测上报周期）",
			Scope:       apikey.ScopeTelemetryWrite,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":              map[string]any{"type": "number", "description": "节点 ID"},
				"name":                 map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"telemetry_sample_sec": map[string]any{"type": "number", "description": "遥测采样周期秒（1-30）"},
				"telemetry_report_sec": map[string]any{"type": "number", "description": "遥测上报周期秒（1-60）"},
				"light_report_sec":     map[string]any{"type": "number", "description": "小包上报周期秒（1-30）"},
				"cpu_freq_enabled":     map[string]any{"type": "boolean", "description": "是否采集 CPU 频率 MHz"},
				"proc_sample_sec":      map[string]any{"type": "number", "description": "进程快照周期秒（0 禁用，建议 60）"},
				"proc_top_k":           map[string]any{"type": "number", "description": "每快照保留 Top-K 进程数（1-50）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				var in agent.UpdateNodeInput
				if v, ok := args["telemetry_sample_sec"].(float64); ok {
					n := int(v)
					in.TelemetrySampleSec = &n
				}
				if v, ok := args["telemetry_report_sec"].(float64); ok {
					n := int(v)
					in.TelemetryReportSec = &n
				}
				if v, ok := args["light_report_sec"].(float64); ok {
					n := int(v)
					in.LightReportSec = &n
				}
				if v, ok := args["cpu_freq_enabled"].(bool); ok {
					in.CPUFreqEnabled = &v
				}
				if v, ok := args["proc_sample_sec"].(float64); ok {
					n := int(v)
					in.ProcSampleSec = &n
				}
				if v, ok := args["proc_top_k"].(float64); ok {
					n := int(v)
					in.ProcTopK = &n
				}
				updated, err := c.agents.UpdateNode(ctx, nodeID, in)
				if err != nil {
					return nil, err
				}
				if c.agentHub != nil && !updated.Disabled {
					c.agentHub.PushConfig(ctx, updated)
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_collect_policy_updated", Actor: "key:" + key.Name, Target: nodeName})
				return map[string]any{
					"node_id":              updated.ID,
					"name":                 updated.Name,
					"config_version":       updated.ConfigVersion,
					"telemetry_sample_sec": updated.TelemetrySampleSec,
					"telemetry_report_sec": updated.TelemetryReportSec,
					"light_report_sec":     updated.LightReportSec,
					"cpu_freq_enabled":     updated.CPUFreqEnabled,
					"proc_sample_sec":      updated.ProcSampleSec,
					"proc_top_k":           updated.ProcTopK,
				}, nil
			},
		},
	)
}
