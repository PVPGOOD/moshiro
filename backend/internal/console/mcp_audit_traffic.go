package console

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/traffic"
)

func (c *Console) registerMCPAuditTrafficTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "security_investigate",
			Description: "实时与历史关联排查工具：按时间窗、粒度（step_sec）、IP、操作者、路径或 request_id 联合检索压缩流量桶 + 降噪审计事件 + 错误/敏感明细",
			Scope:       apikey.ScopeAuditRead,
			Group:       "audit",
			GroupLabel:  "审计分析",
			InputSchema: mcpObjSchema(map[string]any{
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 7d / 30d"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"step_sec":      map[string]any{"type": "number", "description": "聚合粒度秒（60/300/900/3600/86400）"},
				"ip":            map[string]any{"type": "string", "description": "可选：按来源 IP 关联过滤"},
				"actor":         map[string]any{"type": "string", "description": "可选：按操作者过滤"},
				"path":          map[string]any{"type": "string", "description": "可选：按路径包含过滤"},
				"request_id":    map[string]any{"type": "string", "description": "可选：按 request_id 精准追踪单次请求与审计"},
				"include_noise": map[string]any{"type": "boolean", "description": "默认 false（自动折叠健康检查/静态资源/只读 MCP 轮询噪音）"},
				"limit":         map[string]any{"type": "number", "description": "返回审计条数上限，默认 100"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				step := mcpInt64Arg(args, "step_sec", 300)
				if step < 60 {
					step = 60
				}
				ipFilter := strings.TrimSpace(mcpStrArg(args, "ip", ""))
				actorFilter := strings.TrimSpace(mcpStrArg(args, "actor", ""))
				pathFilter := strings.TrimSpace(mcpStrArg(args, "path", ""))
				reqID := strings.TrimSpace(mcpStrArg(args, "request_id", ""))
				includeNoise := mcpBoolArg(args, "include_noise", false)
				limit := int(mcpInt64Arg(args, "limit", 100))

				events, foldedNoise, err := c.queryAuditEvents(ctx, AuditQueryFilter{
					FromTime:     time.Unix(fromTS, 0).UTC(),
					ToTime:       time.Unix(toTS, 0).UTC(),
					IP:           ipFilter,
					Actor:        actorFilter,
					RequestID:    reqID,
					ExcludeNoise: !includeNoise,
					Limit:        limit,
				})
				if err != nil {
					return nil, err
				}

				var series []traffic.RollupPoint
				var trafficErrs []traffic.EventLog
				if c.traffic != nil {
					series, _ = c.traffic.QueryRollupSeries(ctx, traffic.RollupFilter{
						FromTS:       fromTS,
						ToTS:         toTS,
						StepSec:      step,
						IP:           ipFilter,
						PathContains: pathFilter,
						IncludeNoise: includeNoise,
					})
					if logsRes, lerr := c.traffic.Logs(ctx, traffic.LogFilter{
						Range:   "30d",
						IP:      ipFilter,
						Path:    pathFilter,
						Limit:   40,
						Page:    1,
						PerPage: 40,
					}); lerr == nil {
						for _, lg := range logsRes.Items {
							if reqID != "" && lg.RequestID != reqID {
								continue
							}
							if !includeNoise && lg.Status < 400 && !lg.Sensitive {
								continue
							}
							trafficErrs = append(trafficErrs, lg)
						}
					}
				}

				auditByBucket := make(map[int64]int)
				for _, ev := range events {
					if t, perr := time.Parse(time.RFC3339Nano, ev.CreatedAt); perr == nil {
						bk := t.Unix() - (t.Unix() % step)
						auditByBucket[bk]++
					}
				}
				type timelineItem struct {
					TS            int64 `json:"ts"`
					Requests      int64 `json:"requests"`
					Errors        int64 `json:"errors"`
					SensitiveHits int64 `json:"sensitive_hits"`
					AuditEvents   int   `json:"audit_events"`
					BytesOut      int64 `json:"bytes_out"`
					BytesIn       int64 `json:"bytes_in"`
				}
				tlMap := make(map[int64]*timelineItem)
				for _, pt := range series {
					tlMap[pt.TS] = &timelineItem{
						TS:            pt.TS,
						Requests:      pt.Requests,
						Errors:        pt.Errors,
						SensitiveHits: pt.SensitiveHits,
						AuditEvents:   auditByBucket[pt.TS],
						BytesOut:      pt.BytesOut,
						BytesIn:       pt.BytesIn,
					}
				}
				for bk, cnt := range auditByBucket {
					if _, exists := tlMap[bk]; !exists {
						tlMap[bk] = &timelineItem{TS: bk, AuditEvents: cnt}
					}
				}
				tlKeys := make([]int64, 0, len(tlMap))
				for k := range tlMap {
					tlKeys = append(tlKeys, k)
				}
				sort.Slice(tlKeys, func(i, j int) bool { return tlKeys[i] < tlKeys[j] })
				timeline := make([]timelineItem, 0, len(tlKeys))
				for _, k := range tlKeys {
					timeline = append(timeline, *tlMap[k])
				}

				return map[string]any{
					"from":                fromTS,
					"to":                  toTS,
					"step_sec":            step,
					"folded_audit_noise":  foldedNoise,
					"audit_count":         len(events),
					"timeline":            timeline,
					"audit_events":        events,
					"recent_error_traces": trafficErrs,
				}, nil
			},
		},
		mcp.Tool{
			Name:        "security_suspicious_history",
			Description: "结合压缩流量分钟桶（traffic_rollup_minutely）与历史安全审计（失败登录/敏感拦截），定位跨天历史疑似爆破、扫描与异常 IP",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "audit",
			GroupLabel:  "审计分析",
			InputSchema: mcpObjSchema(map[string]any{
				"range":      map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
				"from":       map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":         map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"min_hits":   map[string]any{"type": "number", "description": "高频阈值基准，默认 10"},
				"min_errors": map[string]any{"type": "number", "description": "错误次数阈值，默认 3"},
				"limit":      map[string]any{"type": "number", "description": "最多返回 IP 数，默认 30"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "7d"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 7*86400)
				minHits := mcpInt64Arg(args, "min_hits", 10)
				minErrs := mcpInt64Arg(args, "min_errors", 3)
				limit := int(mcpInt64Arg(args, "limit", 30))

				var trafficSus []traffic.SuspiciousIP
				if c.traffic != nil {
					trafficSus, _ = c.traffic.QuerySuspiciousHistory(ctx, fromTS, toTS, minHits, minErrs, limit)
				}
				secEvents, _, _ := c.queryAuditEvents(ctx, AuditQueryFilter{
					FromTime: time.Unix(fromTS, 0).UTC(),
					ToTime:   time.Unix(toTS, 0).UTC(),
					Category: "sensitive",
					Limit:    500,
				})
				failedByIP := make(map[string]int)
				for _, ev := range secEvents {
					if ev.IP != "" {
						failedByIP[ev.IP]++
					}
				}
				return map[string]any{
					"from":                  fromTS,
					"to":                    toTS,
					"suspicious_ips":        trafficSus,
					"audit_failed_by_ip":    failedByIP,
					"audit_sensitive_count": len(secEvents),
				}, nil
			},
		},
		mcp.Tool{
			Name:        "traffic_rollup_series",
			Description: "多粒度查询压缩流量分钟桶（traffic_rollup_minutely），支持 1m/5m/15m/1h/1d 聚合、按类型/IP/路径筛选及噪音折叠",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: mcpObjSchema(map[string]any{
				"range":         map[string]any{"type": "string", "description": "15m / 1h / 6h / 24h / 7d / 30d"},
				"from":          map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":            map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"step_sec":      map[string]any{"type": "number", "description": "60 / 300 / 900 / 3600 / 86400"},
				"kind":          map[string]any{"type": "string", "description": "api / page / asset"},
				"ip":            map[string]any{"type": "string", "description": "可选：来源 IP"},
				"path":          map[string]any{"type": "string", "description": "可选：路径包含"},
				"include_noise": map[string]any{"type": "boolean", "description": "默认 false"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"points": []any{}}, nil
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				step := mcpInt64Arg(args, "step_sec", 300)
				pts, err := c.traffic.QueryRollupSeries(ctx, traffic.RollupFilter{
					FromTS:       fromTS,
					ToTS:         toTS,
					StepSec:      step,
					Kind:         mcpStrArg(args, "kind", ""),
					IP:           mcpStrArg(args, "ip", ""),
					PathContains: mcpStrArg(args, "path", ""),
					IncludeNoise: mcpBoolArg(args, "include_noise", false),
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "step_sec": step, "count": len(pts), "points": pts}, nil
			},
		},
		mcp.Tool{
			Name:        "audit_prune",
			Description: "分级清理审计噪音：快速清理超期只读 mcp_tool_called 噪音，同时更久保留登录失败、角色变更与安全拦截等核心事件（支持 dry_run）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "audit",
			GroupLabel:  "审计分析",
			InputSchema: mcpObjSchema(map[string]any{
				"noise_days":    map[string]any{"type": "number", "description": "只读 MCP 噪音保留天数，默认 7"},
				"security_days": map[string]any{"type": "number", "description": "全部审计保留天数，默认 90"},
				"dry_run":       map[string]any{"type": "boolean", "description": "true 仅统计"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				noiseDays := int(mcpInt64Arg(args, "noise_days", 7))
				secDays := int(mcpInt64Arg(args, "security_days", 90))
				dryRun := mcpBoolArg(args, "dry_run", false)
				nRows, sRows, err := c.pruneAuditEvents(ctx, noiseDays, secDays, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{
						Action: "mcp_audit_pruned",
						Actor:  "key:" + key.Name,
						Target: "audit_events",
						Detail: "noise=" + strconv.FormatInt(nRows, 10) + " sec=" + strconv.FormatInt(sRows, 10),
					})
				}
				return map[string]any{
					"dry_run":       dryRun,
					"noise_rows":    nRows,
					"security_rows": sRows,
					"noise_days":    noiseDays,
					"security_days": secDays,
				}, nil
			},
		},
	)
}
