package console

import (
	"context"
	"errors"
	"strconv"
	"time"

	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
)

func (c *Console) registerMCPAccountingTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "traffic_footprint_summary",
			Description: "查询 Moshiro 自身在 Backend（node_id=0）及单台/多台 Agent 上的出入口流量（按控制面 WSS、探测数据面、HTTP 与占宿主机总流量比例拆解）",
			Scope:       apikey.ScopeAccountingRead,
			Group:       "accounting",
			GroupLabel:  "流量核算",
			InputSchema: mcpObjSchema(map[string]any{
				"node_ids": map[string]any{"type": "array", "items": map[string]any{"type": "number"}, "description": "可选：节点 ID 列表（0 表示 Backend）；留空统计全部"},
				"range":    map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d"},
				"from":     map[string]any{"type": "number", "description": "起始 Unix 秒时间戳"},
				"to":       map[string]any{"type": "number", "description": "结束 Unix 秒时间戳"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				var ids []int64
				if raw, ok := args["node_ids"].([]any); ok {
					for _, it := range raw {
						if v, ok := it.(float64); ok {
							ids = append(ids, int64(v))
						}
					}
				}
				return ms.QueryTrafficFootprintSummary(ctx, ids, fromTS, toTS)
			},
		},
		mcp.Tool{
			Name:        "traffic_footprint_series",
			Description: "查询 Moshiro 自身出入口流量分钟/小时/天级时间序列",
			Scope:       apikey.ScopeAccountingRead,
			Group:       "accounting",
			GroupLabel:  "流量核算",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":  map[string]any{"type": "number", "description": "可选：节点 ID（0=Backend）；不传汇总全部"},
				"range":    map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d"},
				"from":     map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":       map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"step_sec": map[string]any{"type": "number", "description": "聚合步长秒（默认 60）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				_, hasNode := args["node_id"]
				nodeID := mcpInt64Arg(args, "node_id", 0)
				pts, err := ms.QueryTrafficFootprintSeries(ctx, nodeID, hasNode, fromTS, toTS, mcpInt64Arg(args, "step_sec", 60))
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "count": len(pts), "points": pts}, nil
			},
		},
		mcp.Tool{
			Name:        "traffic_quota_get",
			Description: "读取 Backend 与各节点的 Moshiro 自身流量配额配置",
			Scope:       apikey.ScopeAccountingRead,
			Group:       "accounting",
			GroupLabel:  "流量核算",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				return ms.ListTrafficQuotas(ctx)
			},
		},
		mcp.Tool{
			Name:        "traffic_quota_set",
			Description: "设置 Backend（node_id=0）或指定节点的日/月流量配额与告警动作",
			Scope:       apikey.ScopeAccountingWrite,
			Group:       "accounting",
			GroupLabel:  "流量核算",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":        map[string]any{"type": "number", "description": "节点 ID（0=Backend）"},
				"max_daily_mb":   map[string]any{"type": "number", "description": "日流量上限 MB（0 不限）"},
				"max_monthly_mb": map[string]any{"type": "number", "description": "月流量上限 MB（0 不限）"},
				"warn_percent":   map[string]any{"type": "number", "description": "告警阈值百分比（1-100，默认 80）"},
				"action":         map[string]any{"type": "string", "description": "alert / pause_bulk / throttle_light"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				q, err := ms.SetTrafficQuota(ctx, metrics.TrafficQuota{
					NodeID:       mcpInt64Arg(args, "node_id", 0),
					MaxDailyMB:   mcpInt64Arg(args, "max_daily_mb", 0),
					MaxMonthlyMB: mcpInt64Arg(args, "max_monthly_mb", 0),
					WarnPercent:  int(mcpInt64Arg(args, "warn_percent", 80)),
					Action:       mcpStrArg(args, "action", "alert"),
				})
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_traffic_quota_set", Actor: "key:" + key.Name, Target: strconv.FormatInt(q.NodeID, 10), Detail: q.Action})
				return q, nil
			},
		},
		mcp.Tool{
			Name:        "traffic_footprint_reset",
			Description: "按节点和时间范围重置自身流量核算记录（支持 dry_run）",
			Scope:       apikey.ScopeAccountingWrite,
			Group:       "accounting",
			GroupLabel:  "流量核算",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：节点 ID（0=Backend）"},
				"from":    map[string]any{"type": "number", "description": "可选：起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "可选：结束 Unix 秒"},
				"dry_run": map[string]any{"type": "boolean", "description": "true 仅统计"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				now := time.Now().UTC().Unix()
				fromTS := mcpInt64Arg(args, "from", 0)
				toTS := mcpInt64Arg(args, "to", now)
				_, hasNode := args["node_id"]
				nodeID := mcpInt64Arg(args, "node_id", 0)
				dryRun := mcpBoolArg(args, "dry_run", false)
				n, err := ms.ResetTrafficFootprint(ctx, nodeID, hasNode, fromTS, toTS, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_traffic_footprint_reset", Actor: "key:" + key.Name, Target: strconv.FormatInt(nodeID, 10), Detail: strconv.FormatInt(n, 10) + " rows"})
				}
				return map[string]any{"dry_run": dryRun, "affected": n}, nil
			},
		},
	)
}
