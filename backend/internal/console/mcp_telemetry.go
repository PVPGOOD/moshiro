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
				"node_id":       map[string]any{"type": "number", "description": "节点 ID"},
				"name":          map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 3d / 7d / 30d / 90d"},
				"day":           map[string]any{"type": "string", "description": "可选：按自然日查询 YYYY-MM-DD（优先于 range）"},
				"tz_offset_min": map[string]any{"type": "number", "description": "可选：自然日时区偏移分钟，如 UTC+8 传 480"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"step_sec":      map[string]any{"type": "number", "description": "聚合步长秒（支持秒级 1/5/10/30 或分钟级 60/300/3600；<60 读取原始秒级表并在超出保留期时自动降级到分钟级）"},
				"fields":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "字段筛选：cpu / freq / mem / disk / net / proc"},
				"max_points":    map[string]any{"type": "number", "description": "最大返回点数，默认 1440，上限 4320"},
				"format":        map[string]any{"type": "string", "description": "compact / jsonl / json"},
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
				if day := mcpStrArg(args, "day", ""); day != "" {
					if dFrom, dTo, ok := metrics.ParseDayWindow(day, int(mcpInt64Arg(args, "tz_offset_min", 0))); ok {
						fromTS, toTS = dFrom, dTo
					} else {
						return nil, errors.New("invalid day format, expected YYYY-MM-DD")
					}
				}
				step := mcpInt64Arg(args, "step_sec", 60)
				if step < 1 {
					step = 1
				}
				maxPts := int(mcpInt64Arg(args, "max_points", 1440))
				if maxPts <= 0 || maxPts > 4320 {
					maxPts = 1440
				}
				cpu, freq, mem, disk, netF, proc := parseFieldSet(args)
				pts, actualStep, err := ms.QueryTelemetryResolution(ctx, nodeID, fromTS, toTS, step, cpu, freq, mem, disk, netF, proc)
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
					out["step_sec"] = actualStep
					return out, nil
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "from": fromTS, "to": toTS, "step_sec": actualStep, "requested_step_sec": step, "count": len(pts), "points": pts}, nil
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
				"node_id":       map[string]any{"type": "number", "description": "节点 ID"},
				"name":          map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 7d / 30d / 90d"},
				"day":           map[string]any{"type": "string", "description": "可选：按自然日查询 YYYY-MM-DD（优先于 range）"},
				"tz_offset_min": map[string]any{"type": "number", "description": "可选：自然日时区偏移分钟，如 UTC+8 传 480"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"pid":           map[string]any{"type": "number", "description": "可选：按 PID 过滤"},
				"proc_name":     map[string]any{"type": "string", "description": "可选：按进程名子串过滤"},
				"sort_by":       map[string]any{"type": "string", "description": "cpu / mem / io / net"},
				"limit":         map[string]any{"type": "number", "description": "每快照返回进程数，默认 15"},
				"max_snaps":     map[string]any{"type": "number", "description": "最多返回快照数，默认 60"},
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
				if day := mcpStrArg(args, "day", ""); day != "" {
					if dFrom, dTo, ok := metrics.ParseDayWindow(day, int(mcpInt64Arg(args, "tz_offset_min", 0))); ok {
						fromTS, toTS = dFrom, dTo
					} else {
						return nil, errors.New("invalid day format, expected YYYY-MM-DD")
					}
				}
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
			Description: "通过 WSS 实时触发指定在线 Agent 抓取一次 Top-K 进程快照，仅在节点允许实时查看时可用，不写入历史",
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
				snap, err := c.agentHub.RequestProcSnapshot(ctx, nodeID, min(50, max(1, int(mcpInt64Arg(args, "top_k", 20)))))
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "snapshot": snap}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_host_snapshot",
			Description: "通过 WSS 实时抓取指定在线节点此刻的完整排查现场：CPU/频率/Steal/Load、内存与访问延迟/Swap、磁盘读写吞吐/IOPS/await/fsync、PSI 压力、宿主机超售评估及授权的实时进程快照",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":   map[string]any{"type": "number", "description": "节点 ID"},
				"name":      map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"top_k":     map[string]any{"type": "number", "description": "返回进程数，默认 20，最大 50"},
				"run_bench": map[string]any{"type": "boolean", "description": "是否现场重测一次 CPU 调度抖动、内存延迟与磁盘 4KB 读写/fsync 微基准"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				snap, err := c.agentHub.RequestHostSnapshot(ctx, nodeID, int(mcpInt64Arg(args, "top_k", 20)), mcpBoolArg(args, "run_bench", false))
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "snapshot": snap}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_health_history",
			Description: "查询节点历史母鸡资源分配与超售评估、CPU Steal/调度 P99 抖动、PSI 压力、内存访问延迟、磁盘读写速率/IOPS/await/fsync 延迟趋势",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":       map[string]any{"type": "number", "description": "节点 ID"},
				"name":          map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 3d / 7d / 30d / 90d"},
				"day":           map[string]any{"type": "string", "description": "可选：按自然日查询 YYYY-MM-DD（优先于 range）"},
				"tz_offset_min": map[string]any{"type": "number", "description": "可选：自然日时区偏移分钟，如 UTC+8 传 480"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"step_sec":      map[string]any{"type": "number", "description": "聚合步长秒（最小 60）"},
				"format":        map[string]any{"type": "string", "description": "compact / jsonl / json"},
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
				if day := mcpStrArg(args, "day", ""); day != "" {
					if dFrom, dTo, ok := metrics.ParseDayWindow(day, int(mcpInt64Arg(args, "tz_offset_min", 0))); ok {
						fromTS, toTS = dFrom, dTo
					} else {
						return nil, errors.New("invalid day format, expected YYYY-MM-DD")
					}
				}
				step := mcpInt64Arg(args, "step_sec", 60)
				if step < 60 {
					step = 60
				}
				pts, err := ms.QueryHealthHistory(ctx, nodeID, fromTS, toTS, step)
				if err != nil {
					return nil, err
				}
				if pts == nil {
					pts = []metrics.HealthPoint{}
				}
				if strings.EqualFold(mcpStrArg(args, "format", ""), "compact") {
					out := compactHealthResponse(pts)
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
			Name:        "agents_health_probe",
			Description: "立即触发指定在线 Agent 执行一次轻量超售与延迟微基准探测（CPU 调度抖动、8MB 随机内存延迟、64KB 4KB 读写/fsync 延迟），返回最新超售评分与依据并落库",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				nodeID, nodeName, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				health, err := c.agentHub.RequestHealthProbe(ctx, nodeID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "health": health}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_days_list",
			Description: "列出已保留指标数据的 UTC 日期列表（含遥测、超售健康、进程快照、互测与诊断记录数）",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				days, err := ms.ListDays(ctx)
				if err != nil {
					return nil, err
				}
				return map[string]any{"count": len(days), "days": days}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_day_report",
			Description: "按自然日（YYYY-MM-DD）查询某节点当天完整诊断报告：CPU/频率/内存/磁盘/带宽汇总、母鸡超售评分与等级分布、Steal/调度抖动/PSI/内存延迟/磁盘读写与 fsync 汇总、当天最卡顿 Top-10 分钟、当天最活跃进程 Top-15 与 24 小时逐小时明细",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":           map[string]any{"type": "number", "description": "节点 ID"},
				"name":              map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"day":               map[string]any{"type": "string", "description": "目标日期 YYYY-MM-DD（默认今天 UTC）"},
				"tz_offset_min":     map[string]any{"type": "number", "description": "时区偏移分钟（默认 0=UTC；UTC+8 传 480）"},
				"include_hourly":    map[string]any{"type": "boolean", "description": "是否包含 00-23 逐小时聚合，默认 true"},
				"include_top_procs": map[string]any{"type": "boolean", "description": "是否聚合当天 Top-15 活跃进程，默认 true"},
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
				day := mcpStrArg(args, "day", time.Now().UTC().Format("2006-01-02"))
				rep, err := ms.SummarizeNodeDay(
					ctx,
					nodeID,
					day,
					int(mcpInt64Arg(args, "tz_offset_min", 0)),
					mcpBoolArg(args, "include_hourly", true),
					mcpBoolArg(args, "include_top_procs", true),
				)
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "report": rep}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_anomalies_list",
			Description: "查询 Agent 异常事件（cpu_high 尖峰 / cpu_sustained_high 持续>=80% / cpu_oscillation 剧烈起伏震荡 / steal_high / iowait_high / mem_high / disk_slow），含 CPU 构成、PSI、Top-K 进程（需开启历史采集）及随事件 zlib 压缩保留 90 天的 1s 回放切片 raw_ticks",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":       map[string]any{"type": "number", "description": "可选：节点 ID"},
				"name":          map[string]any{"type": "string", "description": "可选：节点名称"},
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 7d / 30d / 90d"},
				"day":           map[string]any{"type": "string", "description": "可选：按自然日查询 YYYY-MM-DD（优先于 range）"},
				"tz_offset_min": map[string]any{"type": "number", "description": "可选：时区偏移分钟，如 UTC+8 传 480"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
				"kind":          map[string]any{"type": "string", "description": "可选：cpu_high / cpu_sustained_high / cpu_oscillation / steal_high / iowait_high / mem_high / disk_slow"},
				"limit":         map[string]any{"type": "number", "description": "最大返回条数，默认 20，上限 200"},
				"include_ticks": map[string]any{"type": "boolean", "description": "是否返回 1s 回放切片 raw_ticks（默认 false 节省 token；排查某条详情可传 true 或直接调 agents_root_cause）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				var nodeID int64
				var nodeName string
				if mcpInt64Arg(args, "node_id", 0) > 0 || mcpStrArg(args, "name", "") != "" {
					var err error
					nodeID, nodeName, err = c.resolveNodeID(ctx, args)
					if err != nil {
						return nil, err
					}
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				if day := mcpStrArg(args, "day", ""); day != "" {
					if dFrom, dTo, ok := metrics.ParseDayWindow(day, int(mcpInt64Arg(args, "tz_offset_min", 0))); ok {
						fromTS, toTS = dFrom, dTo
					} else {
						return nil, errors.New("invalid day format, expected YYYY-MM-DD")
					}
				}
				events, err := ms.QueryAnomalyEvents(ctx, nodeID, fromTS, toTS, mcpStrArg(args, "kind", ""), int(mcpInt64Arg(args, "limit", 20)))
				if err != nil {
					return nil, err
				}
				if events == nil {
					events = []metrics.AnomalyEvent{}
				}
				if !mcpBoolArg(args, "include_ticks", false) {
					for i := range events {
						events[i].RawTicks = nil
					}
				}
				return map[string]any{"node_id": nodeID, "name": nodeName, "from": fromTS, "to": toTS, "count": len(events), "events": events}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_root_cause",
			Description: "一键根因排查：回答“为什么刚刚 CPU 飙到 100% / 突然卡顿”。自动对齐秒级 CPU 构成（user/sys/softirq/iowait/steal）、尖峰抓拍进程（需开启历史采集）、窗口内进程快照、Moshiro 自身探测/诊断任务重合与母鸡超售评估",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":    map[string]any{"type": "number", "description": "节点 ID"},
				"name":       map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"at":         map[string]any{"type": "number", "description": "可选：目标 Unix 秒时间戳（省略则自动定位最近一次异常尖峰，无异常时取最近 window_sec）"},
				"window_sec": map[string]any{"type": "number", "description": "分析窗口秒数，默认 120（范围 30-1800）"},
				"step_sec":   map[string]any{"type": "number", "description": "时序颗粒度秒，默认 1（范围 1-60）"},
				"format":     map[string]any{"type": "string", "description": "series 返回格式：默认 compact（列式数组省 token），传 json 返回完整对象数组"},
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
				winSec := mcpInt64Arg(args, "window_sec", 120)
				if winSec < 30 {
					winSec = 30
				} else if winSec > 1800 {
					winSec = 1800
				}
				stepSec := mcpInt64Arg(args, "step_sec", 1)
				if stepSec < 1 {
					stepSec = 1
				} else if stepSec > 60 {
					stepSec = 60
				}
				atTS := mcpInt64Arg(args, "at", 0)
				if atTS <= 0 {
					recent, _ := ms.QueryAnomalyEvents(ctx, nodeID, time.Now().UTC().Add(-2*time.Hour).Unix(), time.Now().UTC().Unix(), "", 1)
					if len(recent) > 0 {
						atTS = recent[0].TS
					} else {
						atTS = time.Now().UTC().Unix()
					}
				}
				fromTS := atTS - winSec/2
				toTS := atTS + winSec/2
				now := time.Now().UTC().Unix()
				if toTS > now {
					toTS = now
				}

				series, actualStep, _ := ms.QueryTelemetryResolution(ctx, nodeID, fromTS, toTS, stepSec, true, true, true, true, true, true)
				anomalies, _ := ms.QueryAnomalyEvents(ctx, nodeID, fromTS, toTS, "", 10)
				// If raw telemetry already expired (> raw_retention_min), replay the 1s slice embedded in the anomaly event!
				replaySource := "telemetry_raw"
				if actualStep >= 60 {
					for _, ev := range anomalies {
						if len(ev.RawTicks) > 0 {
							replayed := make([]metrics.TelemetryPoint, 0, len(ev.RawTicks))
							for _, tk := range ev.RawTicks {
								cpu, u, sy, si, io, st := tk.CPUPercent, tk.CPUUserPct, tk.CPUSysPct, tk.CPUSoftIRQPct, tk.CPUIOWaitPct, tk.CPUStealPct
								mem, dsk := tk.MemPercent, tk.DiskPercent
								rx, tx := float64(tk.NetRxBytesPerSec), float64(tk.NetTxBytesPerSec)
								replayed = append(replayed, metrics.TelemetryPoint{
									TS:            tk.TS,
									Samples:       1,
									CPUAvg:        &cpu,
									CPUMin:        &cpu,
									CPUMax:        &cpu,
									CPUUserAvg:    &u,
									CPUSysAvg:     &sy,
									CPUSoftIRQAvg: &si,
									CPUIOWaitAvg:  &io,
									CPUStealAvg:   &st,
									MemAvg:        &mem,
									DiskAvg:       &dsk,
									NetRxAvgBps:   &rx,
									NetTxAvgBps:   &tx,
								})
							}
							series = replayed
							actualStep = 1
							replaySource = "anomaly_raw_ticks"
							break
						}
					}
				}
				procs, _ := ms.QueryProcHistory(ctx, metrics.ProcQueryOptions{
					NodeID:   nodeID,
					FromTS:   fromTS,
					ToTS:     toTS,
					SortBy:   "cpu",
					Limit:    15,
					MaxSnaps: 20,
				})
				selfAct, _ := ms.QueryWindowActivity(ctx, fromTS, toTS, 20)
				healthPts, _ := ms.QueryHealthHistory(ctx, nodeID, fromTS-60, toTS+60, 60)

				// Summarize primary root-cause signals cleanly.
				var hints []string
				var peakCPU, peakUser, peakSys, peakSoftIRQ, peakIOWait, peakSteal float64
				for _, p := range series {
					if p.CPUMax != nil && *p.CPUMax > peakCPU {
						peakCPU = *p.CPUMax
					}
					if p.CPUUserAvg != nil && *p.CPUUserAvg > peakUser {
						peakUser = *p.CPUUserAvg
					}
					if p.CPUSysAvg != nil && *p.CPUSysAvg > peakSys {
						peakSys = *p.CPUSysAvg
					}
					if p.CPUSoftIRQAvg != nil && *p.CPUSoftIRQAvg > peakSoftIRQ {
						peakSoftIRQ = *p.CPUSoftIRQAvg
					}
					if p.CPUIOWaitAvg != nil && *p.CPUIOWaitAvg > peakIOWait {
						peakIOWait = *p.CPUIOWaitAvg
					}
					if p.CPUStealAvg != nil && *p.CPUStealAvg > peakSteal {
						peakSteal = *p.CPUStealAvg
					}
				}
				if len(anomalies) > 0 {
					ev := anomalies[0]
					if ev.CPUStealPct > peakSteal {
						peakSteal = ev.CPUStealPct
					}
					if ev.CPUIOWaitPct > peakIOWait {
						peakIOWait = ev.CPUIOWaitPct
					}
					if ev.CPUUserPct > peakUser {
						peakUser = ev.CPUUserPct
					}
					if ev.CPUSysPct > peakSys {
						peakSys = ev.CPUSysPct
					}
					if ev.CPUSoftIRQPct > peakSoftIRQ {
						peakSoftIRQ = ev.CPUSoftIRQPct
					}
					if ev.Kind == "cpu_oscillation" || ev.Kind == "cpu_sustained_high" {
						hints = append(hints, ev.Reason)
					}
					if len(ev.Processes) > 0 {
						top := ev.Processes[0]
						detail := top.Comm
						if top.Cmdline != "" {
							detail = top.Cmdline
						}
						hints = append(hints, "异常瞬间占用最高进程: "+detail+" ("+strconv.FormatFloat(top.CPUPercent, 'f', 1, 64)+"%)")
					}
				}
				if peakSteal >= 10 {
					hints = append(hints, "CPU Steal 峰值 "+strconv.FormatFloat(peakSteal, 'f', 1, 64)+"%，疑似母鸡超售抢占")
				}
				if peakIOWait >= 20 {
					hints = append(hints, "IOWait 峰值 "+strconv.FormatFloat(peakIOWait, 'f', 1, 64)+"%，存在磁盘 IO 阻塞")
				}
				if peakSoftIRQ >= 15 {
					hints = append(hints, "SoftIRQ 峰值 "+strconv.FormatFloat(peakSoftIRQ, 'f', 1, 64)+"%，疑似高并发网络包处理")
				}
				if peakSys >= 25 {
					hints = append(hints, "内核态 sys 峰值 "+strconv.FormatFloat(peakSys, 'f', 1, 64)+"%，关注系统调用或上下文切换")
				}
				if peakUser >= 60 {
					hints = append(hints, "用户态 user 峰值 "+strconv.FormatFloat(peakUser, 'f', 1, 64)+"%，主要由业务进程计算消耗")
				}
				if len(selfAct) > 0 {
					hints = append(hints, "窗口内存在 "+strconv.Itoa(len(selfAct))+" 次 Moshiro 探测/诊断活动，需排查是否为自测负载")
				}
				if len(hints) == 0 {
					hints = append(hints, "窗口内未命中明显单一瓶颈信号，可结合秒级曲线与进程列表人工比对")
				}

				if anomalies == nil {
					anomalies = []metrics.AnomalyEvent{}
				}
				if procs == nil {
					procs = []metrics.ProcSnapshot{}
				}
				if selfAct == nil {
					selfAct = []metrics.WindowActivity{}
				}
				if healthPts == nil {
					healthPts = []metrics.HealthPoint{}
				}
				var seriesOut any = series
				if !strings.EqualFold(mcpStrArg(args, "format", "compact"), "json") {
					seriesOut = compactTelemetryResponse(series, true, true, true, true, true, true)
				}
				return map[string]any{
					"node_id":            nodeID,
					"name":               nodeName,
					"at":                 atTS,
					"from":               fromTS,
					"to":                 toTS,
					"step_sec":           actualStep,
					"requested_step_sec": stepSec,
					"series_source":      replaySource,
					"peak_cpu_breakdown": map[string]float64{
						"cpu_pct":     peakCPU,
						"user_pct":    peakUser,
						"sys_pct":     peakSys,
						"softirq_pct": peakSoftIRQ,
						"iowait_pct":  peakIOWait,
						"steal_pct":   peakSteal,
					},
					"diagnosis":         hints,
					"anomaly_events":    anomalies,
					"self_activity":     selfAct,
					"process_snapshots": procs,
					"health_samples":    healthPts,
					"series":            seriesOut,
				}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_compare_health",
			Description: "横向对比所有节点的母鸡超售评分与核心延迟（CPU Steal、调度 P99、内存访问延迟、磁盘 await/util/fsync），按超售风险从高到低排序，快速判断哪台 VPS 超售最严重",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"online_only": map[string]any{"type": "boolean", "description": "是否仅返回在线节点，默认 false"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				view, err := c.agents.ListNodes(ctx)
				if err != nil {
					return nil, err
				}
				onlineOnly := mcpBoolArg(args, "online_only", false)
				type item struct {
					NodeID          int64    `json:"node_id"`
					Name            string   `json:"name"`
					Region          string   `json:"region,omitempty"`
					State           string   `json:"state"`
					StateLabel      string   `json:"state_label"`
					VirtType        string   `json:"virt_type,omitempty"`
					CPUModel        string   `json:"cpu_model,omitempty"`
					CPUPercent      float64  `json:"cpu_percent"`
					MemPercent      float64  `json:"mem_percent"`
					OversellScore   int      `json:"oversell_score"`
					OversellLevel   string   `json:"oversell_level,omitempty"`
					OversellLabel   string   `json:"oversell_label,omitempty"`
					OversellReasons []string `json:"oversell_reasons,omitempty"`
					CPUStealPct     float64  `json:"cpu_steal_pct"`
					CPUSchedP99MS   float64  `json:"cpu_sched_p99_ms"`
					MemLatNS        float64  `json:"mem_lat_ns"`
					DiskAwaitMS     float64  `json:"disk_await_ms"`
					DiskUtilPct     float64  `json:"disk_util_pct"`
					DiskFsyncMS     float64  `json:"disk_fsync_ms"`
				}
				items := make([]item, 0, len(view.Items))
				for _, n := range view.Items {
					if onlineOnly && n.State != agent.StateOnline {
						continue
					}
					it := item{
						NodeID:     n.ID,
						Name:       n.Name,
						Region:     n.Region,
						State:      n.State,
						StateLabel: n.StateLabel,
					}
					if n.Telemetry != nil {
						it.CPUPercent = n.Telemetry.CPUPercent
						it.MemPercent = n.Telemetry.MemPercent
						if h := n.Telemetry.Health; h != nil {
							it.VirtType = h.VirtType
							it.CPUModel = h.CPUModel
							it.OversellScore = h.OversellScore
							it.OversellLevel = h.OversellLevel
							it.OversellLabel = h.OversellLabel
							it.OversellReasons = h.OversellReasons
							it.CPUStealPct = h.CPUStealPct
							it.CPUSchedP99MS = float64(int(h.CPUSchedP99/10)) / 100.0
							it.MemLatNS = h.MemLatNS
							it.DiskAwaitMS = h.DiskAwaitMS
							it.DiskUtilPct = h.DiskUtilPct
							it.DiskFsyncMS = h.DiskFsyncMS
						}
					}
					items = append(items, it)
				}
				for i := 0; i < len(items); i++ {
					for j := i + 1; j < len(items); j++ {
						if items[j].OversellScore > items[i].OversellScore ||
							(items[j].OversellScore == items[i].OversellScore && items[j].CPUStealPct > items[i].CPUStealPct) {
							items[i], items[j] = items[j], items[i]
						}
					}
				}
				return map[string]any{"count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_node_baseline",
			Description: "基线漂移对比：对比指定节点近期窗口（默认 1h）与历史基线窗口（默认 7d）的 Steal、调度 P99、内存延迟、磁盘 await/fsync 与超售评分，判断是长期性能差还是近期突然劣化",
			Scope:       apikey.ScopeTelemetryRead,
			Group:       "telemetry",
			GroupLabel:  "遥测与进程",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":        map[string]any{"type": "number", "description": "节点 ID"},
				"name":           map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
				"recent_range":   map[string]any{"type": "string", "description": "近期窗口，默认 1h"},
				"baseline_range": map[string]any{"type": "string", "description": "基线窗口，默认 7d"},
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
				now := time.Now().UTC().Unix()
				recFrom, recTo := parseRangeWindow(mcpStrArg(args, "recent_range", "1h"), 0, 0, 3600)
				baseFrom, _ := parseRangeWindow(mcpStrArg(args, "baseline_range", "7d"), 0, 0, 7*86400)
				baseTo := recFrom - 1
				if baseTo <= baseFrom {
					baseTo = now
				}
				recPts, err := ms.QueryHealthHistory(ctx, nodeID, recFrom, recTo, 60)
				if err != nil {
					return nil, err
				}
				basePts, err := ms.QueryHealthHistory(ctx, nodeID, baseFrom, baseTo, 300)
				if err != nil {
					return nil, err
				}
				type summary struct {
					Buckets     int     `json:"buckets"`
					ScoreAvg    float64 `json:"oversell_score_avg"`
					StealAvg    float64 `json:"cpu_steal_avg"`
					SchedP99MS  float64 `json:"cpu_sched_p99_ms_avg"`
					MemLatNSAvg float64 `json:"mem_lat_ns_avg"`
					DiskAwaitMS float64 `json:"disk_await_ms_avg"`
					DiskFsyncMS float64 `json:"disk_fsync_ms_avg"`
				}
				agg := func(pts []metrics.HealthPoint) summary {
					var s summary
					if len(pts) == 0 {
						return s
					}
					s.Buckets = len(pts)
					var sc, st, p99, ml, aw, fs float64
					var mlN, p99N, fsN int
					for _, p := range pts {
						sc += p.OversellScoreAvg
						st += p.CPUStealAvg
						if p.CPUSchedP99Avg > 0 {
							p99 += p.CPUSchedP99Avg / 1000.0
							p99N++
						}
						if p.MemLatNSAvg > 0 {
							ml += p.MemLatNSAvg
							mlN++
						}
						aw += p.DiskAwaitMSAvg
						if p.DiskFsyncMSAvg > 0 {
							fs += p.DiskFsyncMSAvg
							fsN++
						}
					}
					n := float64(len(pts))
					round2 := func(v float64) float64 { return float64(int(v*100+0.5)) / 100 }
					s.ScoreAvg = round2(sc / n)
					s.StealAvg = round2(st / n)
					s.DiskAwaitMS = round2(aw / n)
					if p99N > 0 {
						s.SchedP99MS = round2(p99 / float64(p99N))
					}
					if mlN > 0 {
						s.MemLatNSAvg = round2(ml / float64(mlN))
					}
					if fsN > 0 {
						s.DiskFsyncMS = round2(fs / float64(fsN))
					}
					return s
				}
				rec := agg(recPts)
				base := agg(basePts)
				scoreDelta := rec.ScoreAvg - base.ScoreAvg
				verdict := "稳定"
				switch {
				case base.Buckets == 0:
					verdict = "基线样本不足"
				case scoreDelta >= 15 || (rec.StealAvg-base.StealAvg) >= 5 || (rec.DiskFsyncMS-base.DiskFsyncMS) >= 10:
					verdict = "明显劣化"
				case scoreDelta >= 6 || (rec.StealAvg-base.StealAvg) >= 2 || (rec.DiskFsyncMS-base.DiskFsyncMS) >= 4:
					verdict = "轻微劣化"
				case scoreDelta <= -6:
					verdict = "有所改善"
				}
				return map[string]any{
					"node_id":  nodeID,
					"name":     nodeName,
					"verdict":  verdict,
					"recent":   rec,
					"baseline": base,
					"delta": map[string]float64{
						"oversell_score":   float64(int((rec.ScoreAvg-base.ScoreAvg)*100)) / 100,
						"cpu_steal_pct":    float64(int((rec.StealAvg-base.StealAvg)*100)) / 100,
						"cpu_sched_p99_ms": float64(int((rec.SchedP99MS-base.SchedP99MS)*100)) / 100,
						"mem_lat_ns":       float64(int((rec.MemLatNSAvg-base.MemLatNSAvg)*100)) / 100,
						"disk_await_ms":    float64(int((rec.DiskAwaitMS-base.DiskAwaitMS)*100)) / 100,
						"disk_fsync_ms":    float64(int((rec.DiskFsyncMS-base.DiskFsyncMS)*100)) / 100,
					},
				}, nil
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
					ProcLive           bool   `json:"proc_live"`
					ProcCmd            bool   `json:"proc_cmd"`
					ProcHistory        bool   `json:"proc_history"`
					ProcSampleSec      int    `json:"proc_sample_sec"`
					ProcTopK           int    `json:"proc_top_k"`
					HealthProbeSec     int    `json:"health_probe_sec"`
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
						ProcLive:           n.ProcLive, ProcCmd: n.ProcCmd, ProcHistory: n.ProcHistory, ProcSampleSec: n.ProcSampleSec,
						ProcTopK:        n.ProcTopK,
						HealthProbeSec:  n.HealthProbeSec,
						ConfigVersion:   n.ConfigVersion,
						ConfigSyncState: n.ConfigSyncState,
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
				"health_probe_sec":     map[string]any{"type": "number", "description": "超售与读写/内存延迟微基准周期秒（0 禁用，30-3600，建议 300）"},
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
				if v, ok := args["health_probe_sec"].(float64); ok {
					n := int(v)
					in.HealthProbeSec = &n
				}
				updated, err := c.agents.UpdateNodeAndSync(ctx, nodeID, in, c.agentHub)
				if err != nil {
					return nil, err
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
					"health_probe_sec":     updated.HealthProbeSec,
				}, nil
			},
		},
	)
}
