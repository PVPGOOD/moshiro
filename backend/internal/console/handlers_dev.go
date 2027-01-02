package console

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/notify"
	"moshiro/backend/internal/system"
	"moshiro/internal/buildinfo"
	"moshiro/internal/update"
)

func matchAuditCategory(action, category string) bool {
	switch category {
	case "", "all":
		return true
	case "sensitive":
		return action == "sensitive_request_blocked" || action == "login_failed" || action == "register_failed"
	case "members":
		return strings.Contains(action, "member") || strings.Contains(action, "role") || strings.Contains(action, "password") || strings.Contains(action, "profile") || action == "login" || action == "login_failed" || action == "registered" || action == "register_failed"
	case "system":
		return strings.Contains(action, "update") || strings.Contains(action, "agent") || strings.Contains(action, "init") || strings.Contains(action, "notify") || strings.Contains(action, "api_key") || strings.Contains(action, "mcp")
	default:
		return action == category
	}
}

func (c *Console) buildMCPServer() *mcp.Server {
	srv := mcp.NewServer(c.apikeys, func(ctx context.Context, key apikey.Key, tool mcp.Tool, err error) {
		detail := tool.Name
		if err != nil {
			detail += " (error: " + err.Error() + ")"
		}
		_ = c.audit.Record(ctx, nil, auditEvent{
			Action: "mcp_tool_called",
			Actor:  "key:" + key.Name,
			Target: tool.Scope,
			Detail: detail,
		})
	})

	objSchema := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	strArg := func(args map[string]any, k, def string) string {
		if args == nil {
			return def
		}
		if v, ok := args[k].(string); ok && v != "" {
			return v
		}
		return def
	}
	intArg := func(args map[string]any, k string, def int) int {
		if args == nil {
			return def
		}
		if v, ok := args[k].(float64); ok && int(v) > 0 {
			return int(v)
		}
		return def
	}
	boolArg := func(args map[string]any, k string) bool {
		if args == nil {
			return false
		}
		v, _ := args[k].(bool)
		return v
	}
	strSliceArg := func(args map[string]any, k string) ([]string, bool) {
		if args == nil {
			return nil, false
		}
		raw, ok := args[k].([]any)
		if !ok {
			return nil, false
		}
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out, true
	}

	srv.Register(
		// 安全与风险面
		mcp.Tool{
			Name:        "system_status",
			Description: "读取系统健康状态、版本、构建时间与运行环境",
			Scope:       apikey.ScopeOverviewRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				st, err := c.system.Status(ctx)
				if err != nil {
					return nil, err
				}
				return map[string]any{"system": st, "build": buildinfo.Get(), "runtime": system.DetectRuntime()}, nil
			},
		},
		mcp.Tool{
			Name:        "traffic_summary",
			Description: "读取全站流量统计、状态分布、敏感请求计数与异常告警",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{
				"range": map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
				"kind":  map[string]any{"type": "string", "description": "空 / api / page / asset"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"error": "traffic store unavailable"}, nil
				}
				return c.traffic.Summary(ctx, strArg(args, "range", "24h"), strArg(args, "kind", ""))
			},
		},
		mcp.Tool{
			Name:        "traffic_alerts",
			Description: "读取敏感接口高频或连续失败（疑似爆破）告警列表",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{
				"range": map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"alerts": []any{}}, nil
				}
				sum, err := c.traffic.Summary(ctx, strArg(args, "range", "24h"), "")
				if err != nil {
					return nil, err
				}
				return map[string]any{"range": sum.Range, "alerts": sum.Alerts}, nil
			},
		},
		mcp.Tool{
			Name:        "traffic_paths",
			Description: "按请求次数聚合 API / 页面路径排行（含错误率、耗时与敏感标签）",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{
				"range": map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
				"kind":  map[string]any{"type": "string", "description": "空 / api / page / asset"},
				"limit": map[string]any{"type": "number", "description": "返回条数，默认 20"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"items": []any{}}, nil
				}
				return c.traffic.Paths(ctx, strArg(args, "range", "24h"), strArg(args, "kind", "api"), intArg(args, "limit", 20))
			},
		},
		mcp.Tool{
			Name:        "traffic_clients",
			Description: "读取来源 IP（含 CF 国家/地区）与 User-Agent 排行",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{
				"range": map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
				"kind":  map[string]any{"type": "string", "description": "空 / api / page / asset"},
				"limit": map[string]any{"type": "number", "description": "返回条数，默认 20"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"ips": []any{}, "uas": []any{}}, nil
				}
				return c.traffic.Clients(ctx, strArg(args, "range", "24h"), strArg(args, "kind", ""), intArg(args, "limit", 20))
			},
		},
		mcp.Tool{
			Name:        "traffic_logs",
			Description: "按 IP、路径、状态码或敏感标记检索最近请求明细",
			Scope:       apikey.ScopeTrafficRead,
			Group:       "ops",
			GroupLabel:  "安全与风险面",
			InputSchema: objSchema(map[string]any{
				"range":          map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d"},
				"ip":             map[string]any{"type": "string", "description": "来源 IP 筛选"},
				"path":           map[string]any{"type": "string", "description": "路径包含筛选"},
				"status":         map[string]any{"type": "string", "description": "2xx / 3xx / 4xx / 5xx"},
				"sensitive_only": map[string]any{"type": "boolean", "description": "是否仅返回敏感请求"},
				"limit":          map[string]any{"type": "number", "description": "返回条数，默认 50"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.traffic == nil {
					return map[string]any{"items": []any{}}, nil
				}
				return c.traffic.Logs(ctx, c.buildTrafficLogFilter(args))
			},
		},

		// 审计分析
		mcp.Tool{
			Name:        "audit_list",
			Description: "按分类（sensitive / members / system）、IP、操作者、时间与噪音过滤筛选审计记录（突破 50 条分页限制）",
			Scope:       apikey.ScopeAuditRead,
			Group:       "audit",
			GroupLabel:  "审计分析",
			InputSchema: objSchema(map[string]any{
				"category":      map[string]any{"type": "string", "description": "all / sensitive / members / system 或具体 action"},
				"ip":            map[string]any{"type": "string", "description": "来源 IP 过滤"},
				"actor":         map[string]any{"type": "string", "description": "操作者用户名过滤"},
				"since_hours":   map[string]any{"type": "number", "description": "仅返回最近 N 小时内记录"},
				"exclude_noise": map[string]any{"type": "boolean", "description": "可选：是否折叠只读 mcp_tool_called 噪音"},
				"limit":         map[string]any{"type": "number", "description": "返回条数上限，默认 200，最大 1000"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				sinceHours := intArg(args, "since_hours", 0)
				var fromTime time.Time
				if sinceHours > 0 {
					fromTime = time.Now().UTC().Add(-time.Duration(sinceHours) * time.Hour)
				}
				filtered, folded, err := c.queryAuditEvents(ctx, AuditQueryFilter{
					FromTime:     fromTime,
					Category:     strArg(args, "category", "all"),
					IP:           strArg(args, "ip", ""),
					Actor:        strArg(args, "actor", ""),
					ExcludeNoise: boolArg(args, "exclude_noise"),
					Limit:        intArg(args, "limit", 200),
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"count": len(filtered), "folded_noise": folded, "events": filtered}, nil
			},
		},
		mcp.Tool{
			Name:        "audit_summary",
			Description: "汇总审计风险画像（按动作、来源 IP、失败账户聚合计数）",
			Scope:       apikey.ScopeAuditRead,
			Group:       "audit",
			GroupLabel:  "审计分析",
			InputSchema: objSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				page, err := c.audit.List(ctx, 0)
				if err != nil {
					return nil, err
				}
				byAction := make(map[string]int)
				byIP := make(map[string]int)
				failedAccounts := make(map[string]int)
				for _, ev := range page.Events {
					key := ev.ActionLabel
					if key == "" {
						key = ev.Action
					}
					byAction[key]++
					if ev.IP != "" {
						byIP[ev.IP]++
					}
					if (ev.Action == "login_failed" || ev.Action == "register_failed") && ev.Target != "" {
						failedAccounts[ev.Target]++
					}
				}
				top := func(m map[string]int) []map[string]any {
					type kv struct {
						k string
						v int
					}
					var items []kv
					for k, v := range m {
						items = append(items, kv{k, v})
					}
					sort.Slice(items, func(i, j int) bool { return items[i].v > items[j].v })
					out := make([]map[string]any, 0, len(items))
					for _, it := range items {
						out = append(out, map[string]any{"name": it.k, "count": it.v})
						if len(out) >= 10 {
							break
						}
					}
					return out
				}
				return map[string]any{
					"sampled_events":  len(page.Events),
					"by_action":       top(byAction),
					"top_ips":         top(byIP),
					"failed_accounts": top(failedAccounts),
				}, nil
			},
		},

		// 更新与回滚
		mcp.Tool{
			Name:        "update_status",
			Description: "查看当前更新状态（含原生与容器模式）、下载进度、超时兜底时间、回滚备份与 Agent 建议开关",
			Scope:       apikey.ScopeUpdateRead,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				snap := c.updater.Status()
				snap.ChangelogCategories = nil
				snap.ContainerPullPolicyOptions = nil
				return snap, nil
			},
		},
		mcp.Tool{
			Name:        "update_logs",
			Description: "查看最近的更新日志（合并 Backend 与宿主机容器更新日志），支持按级别过滤排查问题",
			Scope:       apikey.ScopeUpdateRead,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{
				"limit": map[string]any{"type": "number", "description": "返回最近日志行数，默认 200，最大 1000"},
				"level": map[string]any{"type": "string", "description": "可选：INFO / WARN / ERROR 级别过滤"},
			}),
			Call: func(_ context.Context, _ apikey.Key, args map[string]any) (any, error) {
				res := c.updater.Logs(intArg(args, "limit", 200))
				level := strings.ToUpper(strings.TrimSpace(strArg(args, "level", "")))
				if level != "" {
					tag := "[" + level + "]"
					filtered := make([]string, 0, len(res.Lines))
					for _, ln := range res.Lines {
						if strings.Contains(ln, tag) {
							filtered = append(filtered, ln)
						}
					}
					res.Lines = filtered
				}
				return res, nil
			},
		},
		mcp.Tool{
			Name:        "update_check",
			Description: "检查 GitHub Releases 最新版本与更新说明",
			Scope:       apikey.ScopeUpdateRead,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				snap, err := c.updater.Check(ctx)
				if err != nil {
					return nil, err
				}
				if !snap.AgentsPaused && snap.TargetVersion != "" && snap.UpdateScope != update.ScopeWeb && c.agentHub != nil {
					_, _ = c.agentHub.TriggerUpdateAll(ctx, false, snap.TargetVersion)
				}
				return snap, nil
			},
		},
		mcp.Tool{
			Name:        "update_download",
			Description: "在后台开始下载并校验目标版本发行包（仅原生运行模式或纯前端热更新；完整容器镜像升级请跳过此步，直接调用 update_apply）",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.updater.StartDownload()
			},
		},
		mcp.Tool{
			Name:        "update_apply",
			Description: "立即触发版本更新（原生模式安装并重启；容器模式立即写入触发器由宿主机拉取镜像并重启）",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.updater.StartApply()
			},
		},
		mcp.Tool{
			Name:        "update_cancel",
			Description: "取消正在进行的下载或已触发的容器更新（清理触发文件、通知宿主机中止并解除卡住状态）",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.updater.Cancel()
			},
		},
		mcp.Tool{
			Name:        "update_rollback",
			Description: "回滚到上一版本（原生模式恢复二进制与数据库快照；容器模式触发宿主机恢复上一版本镜像）",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.updater.Rollback()
			},
		},
		mcp.Tool{
			Name:        "update_agents_pause",
			Description: "暂停或恢复向在线 Agent 推送更新建议",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{
				"paused": map[string]any{"type": "boolean", "description": "true 暂停，false 恢复"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				snap := c.updater.SetAgentsPaused(boolArg(args, "paused"))
				if c.agentHub != nil {
					c.agentHub.BroadcastConfig(ctx)
				}
				return snap, nil
			},
		},
		mcp.Tool{
			Name:        "update_container_policy",
			Description: "配置更新加速镜像（GitHub 镜像 gh.qwq.lu 与容器镜像 docker.qwq.lu）及容器拉取策略（auto / mirror / direct）",
			Scope:       apikey.ScopeUpdateWrite,
			Group:       "update",
			GroupLabel:  "更新与回滚",
			InputSchema: objSchema(map[string]any{
				"policy":              map[string]any{"type": "string", "description": "auto / mirror / direct"},
				"mirror":              map[string]any{"type": "string", "description": "可选，容器加速镜像域名，默认 docker.qwq.lu"},
				"agent_github_mirror": map[string]any{"type": "string", "description": "Agent 默认 GitHub 镜像，off 直连"},
				"github_mirror":       map[string]any{"type": "string", "description": "可选，GitHub 更新镜像前缀，默认 https://gh.qwq.lu/，填 off 关闭"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				previous := c.updater.AgentGitHubMirror()
				snap, err := c.updater.SetContainerPolicy(strArg(args, "policy", "auto"), strArg(args, "mirror", ""), strArg(args, "github_mirror", ""), strArg(args, "agent_github_mirror", ""))
				if err == nil && previous != snap.AgentGithubMirror {
					c.agentHub.BroadcastConfig(ctx)
				}
				return snap, err
			},
		},

		// 通知联动
		mcp.Tool{
			Name:        "notify_status",
			Description: "查看 Webhook 通知启用状态、订阅事件与防刷合并队列（不含明文密钥）",
			Scope:       apikey.ScopeNotifyRead,
			Group:       "notify",
			GroupLabel:  "通知联动",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.notify.View(), nil
			},
		},
		mcp.Tool{
			Name:        "notify_update",
			Description: "更新 Webhook 通知配置（启用状态、渠道、地址、密钥或订阅事件，未传字段保持不变）",
			Scope:       apikey.ScopeNotifyWrite,
			Group:       "notify",
			GroupLabel:  "通知联动",
			InputSchema: objSchema(map[string]any{
				"enabled":      map[string]any{"type": "boolean", "description": "是否启用通知"},
				"provider":     map[string]any{"type": "string", "description": "generic / shirobot"},
				"url":          map[string]any{"type": "string", "description": "Webhook URL"},
				"secret":       map[string]any{"type": "string", "description": "可选：更新签名密钥或访问令牌"},
				"clear_secret": map[string]any{"type": "boolean", "description": "是否清空已保存密钥"},
				"events":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "订阅事件 code 列表"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				cur := c.notify.Get()
				input := notify.UpdateInput{
					Enabled:  cur.Enabled,
					Provider: cur.Provider,
					URL:      cur.URL,
					Events:   cur.Events,
				}
				if v, ok := args["enabled"].(bool); ok {
					input.Enabled = v
				}
				if v, ok := args["provider"].(string); ok && strings.TrimSpace(v) != "" {
					input.Provider = strings.TrimSpace(v)
				}
				if v, ok := args["url"].(string); ok {
					input.URL = strings.TrimSpace(v)
				}
				if v, ok := args["secret"].(string); ok && strings.TrimSpace(v) != "" {
					s := strings.TrimSpace(v)
					input.Secret = &s
				}
				if v, ok := args["clear_secret"].(bool); ok {
					input.ClearSecret = v
				}
				if rawEvents, ok := args["events"].([]any); ok {
					evList := make([]string, 0, len(rawEvents))
					for _, item := range rawEvents {
						if code, ok := item.(string); ok {
							evList = append(evList, code)
						}
					}
					input.Events = evList
				}
				return c.applyNotifyUpdate(ctx, "key:"+key.Name, input, input.Provider, "mcp")
			},
		},
		mcp.Tool{
			Name:        "notify_subscriptions",
			Description: "仅更新通知订阅事件列表，保持现有渠道地址与密钥不变",
			Scope:       apikey.ScopeNotifyWrite,
			Group:       "notify",
			GroupLabel:  "通知联动",
			InputSchema: objSchema(map[string]any{
				"events": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "订阅事件 code 列表"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				cur := c.notify.Get()
				rawEvents, ok := args["events"].([]any)
				if !ok {
					return nil, errors.New("events array is required")
				}
				evList := make([]string, 0, len(rawEvents))
				for _, item := range rawEvents {
					if code, ok := item.(string); ok {
						evList = append(evList, code)
					}
				}
				return c.applyNotifyUpdate(ctx, "key:"+key.Name, notify.UpdateInput{
					Enabled:  cur.Enabled,
					Provider: cur.Provider,
					URL:      cur.URL,
					Events:   evList,
				}, "subscriptions", strconv.Itoa(len(evList))+" events")
			},
		},
		mcp.Tool{
			Name:        "notify_test",
			Description: "向当前配置的 Webhook 渠道发送测试通知",
			Scope:       apikey.ScopeNotifyWrite,
			Group:       "notify",
			GroupLabel:  "通知联动",
			InputSchema: objSchema(map[string]any{}),
			Call: func(ctx context.Context, key apikey.Key, _ map[string]any) (any, error) {
				status, err := c.notify.SendTest(ctx, "key:"+key.Name)
				if err != nil {
					return map[string]any{"ok": false, "status": status, "message": err.Error()}, nil
				}
				return map[string]any{"ok": true, "status": status, "message": "测试通知已发送"}, nil
			},
		},
		mcp.Tool{
			Name:        "notify_clear_pending",
			Description: "清空防刷合并与 5 分钟累计队列",
			Scope:       apikey.ScopeNotifyWrite,
			Group:       "notify",
			GroupLabel:  "通知联动",
			InputSchema: objSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.notify.ClearPending(), nil
			},
		},

		// 节点与测量
		mcp.Tool{
			Name:        "agents_overview",
			Description: "获取管理端节点运行概览（公网 IPv4/IPv6、当前运行 Tag、在线/工作态、QUIC 就绪与 24h 探测摘要、配置同步版本状态）",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name": map[string]any{"type": "string", "description": "可选：按节点名称子串过滤"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				latestTag := buildinfo.Get().Version
				if c.updater != nil {
					if st := c.updater.Status(); st.TargetVersion != "" {
						latestTag = st.TargetVersion
					}
				}
				ov, err := c.agents.GetAdminOverview(ctx, latestTag)
				if err != nil {
					return nil, err
				}
				if filter := strings.ToLower(strings.TrimSpace(strArg(args, "name", ""))); filter != "" {
					matched := ov.Nodes[:0]
					for _, n := range ov.Nodes {
						if strings.Contains(strings.ToLower(n.Name), filter) {
							matched = append(matched, n)
						}
					}
					ov.Nodes = matched
				}
				return ov, nil
			},
		},
		mcp.Tool{
			Name:        "agents_list",
			Description: "列出 Agent 节点状态摘要（默认精简字段，传 full=true 或 include_ticks=true 返回完整配置与遥测明细）",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name":          map[string]any{"type": "string", "description": "可选：按节点名称子串过滤"},
				"full":          map[string]any{"type": "boolean", "description": "可选：是否返回完整节点对象（默认 false 返回精简摘要）"},
				"include_ticks": map[string]any{"type": "boolean", "description": "可选：是否包含 recent_ticks 明细（默认 false）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				view, err := c.agents.ListNodes(ctx)
				if err != nil {
					return nil, err
				}
				filter := strings.ToLower(strings.TrimSpace(strArg(args, "name", "")))
				includeTicks := boolArg(args, "include_ticks")
				full := boolArg(args, "full") || includeTicks
				if !full {
					type compactAgent struct {
						ID              int64  `json:"id"`
						Name            string `json:"name"`
						Region          string `json:"region,omitempty"`
						State           string `json:"state"`
						StateLabel      string `json:"state_label,omitempty"`
						WorkState       string `json:"work_state,omitempty"`
						Version         string `json:"version,omitempty"`
						PublicIPv4      string `json:"public_ipv4,omitempty"`
						PublicIPv6      string `json:"public_ipv6,omitempty"`
						ProbeHost       string `json:"probe_host,omitempty"`
						ProbePort       int    `json:"probe_port,omitempty"`
						QUICReady       bool   `json:"quic_ready"`
						Paused          bool   `json:"paused,omitempty"`
						Disabled        bool   `json:"disabled,omitempty"`
						LastHeartbeatAt string `json:"last_heartbeat_at,omitempty"`
						ConfigSyncState string `json:"config_sync_state,omitempty"`
					}
					items := make([]compactAgent, 0, len(view.Items))
					for _, n := range view.Items {
						if filter != "" && !strings.Contains(strings.ToLower(n.Name), filter) {
							continue
						}
						items = append(items, compactAgent{
							ID:              n.ID,
							Name:            n.Name,
							Region:          n.Region,
							State:           n.State,
							StateLabel:      n.StateLabel,
							WorkState:       n.WorkState,
							Version:         n.Version,
							PublicIPv4:      n.PublicIPv4,
							PublicIPv6:      n.PublicIPv6,
							ProbeHost:       n.ProbeHost,
							ProbePort:       n.ProbePort,
							QUICReady:       n.QUICReady,
							Paused:          n.Paused,
							Disabled:        n.Disabled,
							LastHeartbeatAt: n.LastHeartbeatAt,
							ConfigSyncState: n.ConfigSyncState,
						})
					}
					return items, nil
				}
				items := make([]agent.Node, 0, len(view.Items))
				for _, n := range view.Items {
					if filter != "" && !strings.Contains(strings.ToLower(n.Name), filter) {
						continue
					}
					if !includeTicks && n.Telemetry != nil {
						copied := *n.Telemetry
						copied.RecentTicks = nil
						n.Telemetry = &copied
					}
					items = append(items, n)
				}
				return items, nil
			},
		},
		mcp.Tool{
			Name:        "agents_create",
			Description: "预登记新节点并返回 15 分钟一次性安装指令（sh / PowerShell）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name":             map[string]any{"type": "string", "description": "节点名称"},
				"region":           map[string]any{"type": "string", "description": "区域标签"},
				"probe_host":       map[string]any{"type": "string", "description": "探测地址"},
				"probe_port":       map[string]any{"type": "number", "description": "探测端口，默认 19400"},
				"heartbeat_sec":    map[string]any{"type": "number", "description": "心跳间隔秒"},
				"max_bandwidth_mb": map[string]any{"type": "number", "description": "带宽上限 MB/s"},
				"max_concurrency":  map[string]any{"type": "number", "description": "并发上限"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				created, err := c.agents.CreateNode(ctx, c.originFromContext(ctx), agent.CreateNodeInput{
					Name:           strArg(args, "name", ""),
					Region:         strArg(args, "region", ""),
					ProbeHost:      strArg(args, "probe_host", ""),
					ProbePort:      intArg(args, "probe_port", 19400),
					HeartbeatSec:   intArg(args, "heartbeat_sec", 15),
					MaxBandwidthMB: intArg(args, "max_bandwidth_mb", 100),
					MaxConcurrency: intArg(args, "max_concurrency", 2),
				})
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_created", Actor: "key:" + key.Name, Target: created.Node.Name, Detail: created.Node.Region})
				return created, nil
			},
		},
		mcp.Tool{
			Name:        "agents_update",
			Description: "更新节点配置（探测地址/端口、带宽/并发、暂停或禁用，并即时同步 WSS）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":                        map[string]any{"type": "number", "description": "节点 ID"},
				"name":                      map[string]any{"type": "string", "description": "可选：节点名称"},
				"region":                    map[string]any{"type": "string", "description": "区域标签"},
				"probe_host":                map[string]any{"type": "string", "description": "默认探测地址"},
				"probe_host_v4":             map[string]any{"type": "string", "description": "可选：IPv4 探测地址"},
				"probe_host_v6":             map[string]any{"type": "string", "description": "可选：IPv6 探测地址"},
				"probe_port":                map[string]any{"type": "number", "description": "探测端口"},
				"protocols":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：节点启用的探测协议列表（tcp / tls / quic）"},
				"heartbeat_sec":             map[string]any{"type": "number", "description": "心跳间隔秒"},
				"max_bandwidth_mb":          map[string]any{"type": "number", "description": "带宽上限 MB/s"},
				"max_concurrency":           map[string]any{"type": "number", "description": "并发上限"},
				"auto_update":               map[string]any{"type": "boolean", "description": "是否开启静默自动更新"},
				"update_check_interval_min": map[string]any{"type": "number", "description": "更新检查周期（分钟，15-10080）"},
				"update_channel":            map[string]any{"type": "string", "description": "更新通道：stable / pinned"},
				"update_pinned_version":     map[string]any{"type": "string", "description": "锁定版本号（如 v0.6.1）"},
				"github_mirror":             map[string]any{"type": "string", "description": "节点 GitHub 镜像，空值跟随默认，off 直连"},
				"update_download_base":      map[string]any{"type": "string", "description": "可选：自定义更新 API 地址"},
				"paused":                    map[string]any{"type": "boolean", "description": "是否暂停采样"},
				"disabled":                  map[string]any{"type": "boolean", "description": "是否禁用节点"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid node id is required")
				}
				var in agent.UpdateNodeInput
				if v, ok := args["name"].(string); ok {
					in.Name = &v
				}
				if v, ok := args["region"].(string); ok {
					in.Region = &v
				}
				if v, ok := args["probe_host"].(string); ok {
					in.ProbeHost = &v
				}
				if v, ok := args["probe_host_v4"].(string); ok {
					in.ProbeHostV4 = &v
				}
				if v, ok := args["probe_host_v6"].(string); ok {
					in.ProbeHostV6 = &v
				}
				if v, ok := args["probe_port"].(float64); ok {
					p := int(v)
					in.ProbePort = &p
				}
				if protos, ok := strSliceArg(args, "protocols"); ok && len(protos) > 0 {
					in.Protocols = protos
				}
				if v, ok := args["heartbeat_sec"].(float64); ok {
					p := int(v)
					in.HeartbeatSec = &p
				}
				if v, ok := args["max_bandwidth_mb"].(float64); ok {
					p := int(v)
					in.MaxBandwidthMB = &p
				}
				if v, ok := args["max_concurrency"].(float64); ok {
					p := int(v)
					in.MaxConcurrency = &p
				}
				if v, ok := args["auto_update"].(bool); ok {
					in.AutoUpdate = &v
				}
				if v, ok := args["update_check_interval_min"].(float64); ok {
					p := int(v)
					in.UpdateCheckIntervalMin = &p
				}
				if v, ok := args["update_channel"].(string); ok {
					in.UpdateChannel = &v
				}
				if v, ok := args["update_pinned_version"].(string); ok {
					in.UpdatePinnedVersion = &v
				}
				if v, ok := args["github_mirror"].(string); ok {
					in.GitHubMirror = &v
				}
				if v, ok := args["update_download_base"].(string); ok {
					in.UpdateDownloadBase = &v
				}
				if v, ok := args["paused"].(bool); ok {
					in.Paused = &v
				}
				if v, ok := args["disabled"].(bool); ok {
					in.Disabled = &v
				}
				updated, err := c.agents.UpdateNodeAndSync(ctx, id, in, c.agentHub)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_updated", Actor: "key:" + key.Name, Target: updated.Name, Detail: updated.StateLabel})
				return updated, nil
			},
		},
		mcp.Tool{
			Name:        "agents_rotate_token",
			Description: "为节点重新签发一次性安装认领令牌并返回一键指令",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "节点 ID"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid node id is required")
				}
				created, err := c.agents.RotateToken(ctx, c.originFromContext(ctx), id)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_token_rotated", Actor: "key:" + key.Name, Target: created.Node.Name})
				return created, nil
			},
		},
		mcp.Tool{
			Name:        "agents_uninstall",
			Description: "安全卸载节点（进入卸载中状态、立即吊销凭据并下发远程自清理指令；离线或超时 2 分钟后自动清除节点记录，防止僵尸重连）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "节点 ID"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid node id is required")
				}
				node, dispatched, err := c.agentHub.TriggerUninstall(ctx, id)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_uninstall_requested", Actor: "key:" + key.Name, Target: node.Name})
				return map[string]any{"status": "uninstalling", "dispatched": dispatched, "id": id, "name": node.Name, "deadline_at": node.InstallDeadlineAt}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_delete",
			Description: "断开并删除指定 Agent 节点",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "节点 ID"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid node id is required")
				}
				node, err := c.agents.GetNode(ctx, id)
				if err != nil {
					return nil, err
				}
				if c.agentHub != nil {
					c.agentHub.Disconnect(id)
				}
				if err := c.agents.DeleteNode(ctx, id); err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_deleted", Actor: "key:" + key.Name, Target: node.Name})
				return map[string]any{"deleted": true, "id": id, "name": node.Name}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_tasks_list",
			Description: "列出节点互测任务（支持按任务 ID 或关联节点 ID/名称筛选，返回每个任务的协议列表、IP 族、小包/大包周期与状态）",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":        map[string]any{"type": "number", "description": "可选：按任务 ID 精准筛选"},
				"node_id":   map[string]any{"type": "number", "description": "可选：按源或目标节点 ID 筛选关联任务"},
				"node_name": map[string]any{"type": "string", "description": "可选：按源或目标节点名称子串筛选关联任务"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				view, err := c.agents.ListTasks(ctx)
				if err != nil {
					return nil, err
				}
				taskID := int64(intArg(args, "id", 0))
				nodeID := int64(intArg(args, "node_id", 0))
				nodeFilter := strings.ToLower(strings.TrimSpace(strArg(args, "node_name", "")))
				if taskID <= 0 && nodeID <= 0 && nodeFilter == "" {
					return view.Items, nil
				}
				filtered := make([]agent.Task, 0, len(view.Items))
				for _, t := range view.Items {
					if taskID > 0 && t.ID != taskID {
						continue
					}
					if nodeID > 0 && t.SourceAgentID != nodeID && t.TargetAgentID != nodeID {
						continue
					}
					if nodeFilter != "" &&
						!strings.Contains(strings.ToLower(t.SourceAgentName), nodeFilter) &&
						!strings.Contains(strings.ToLower(t.TargetAgentName), nodeFilter) {
						continue
					}
					filtered = append(filtered, t)
				}
				return filtered, nil
			},
		},
		mcp.Tool{
			Name:        "agents_task_create",
			Description: "创建节点之间的 TCP / TLS / QUIC 互测任务（支持任意协议组合或协议数组、IP 族、单/双向及小包/大包参数，并即时同步至两端节点）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name":                map[string]any{"type": "string", "description": "任务名称"},
				"source_agent_id":     map[string]any{"type": "number", "description": "源节点 ID"},
				"target_agent_id":     map[string]any{"type": "number", "description": "目标节点 ID"},
				"protocol":            map[string]any{"type": "string", "description": "tcp / tls / quic / tcp_quic / tcp_tls / tls_quic / all"},
				"protocols":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：直接指定启用协议数组，如 [\"tcp\",\"tls\"]（优先于 protocol）"},
				"tcp_enabled":         map[string]any{"type": "boolean", "description": "可选：是否启用 TCP 协议探测"},
				"tls_enabled":         map[string]any{"type": "boolean", "description": "可选：是否启用 TLS 协议探测"},
				"quic_enabled":        map[string]any{"type": "boolean", "description": "可选：是否启用 QUIC 协议探测"},
				"ip_family":           map[string]any{"type": "string", "description": "auto / ipv4 / ipv6 / dual"},
				"bidirectional":       map[string]any{"type": "boolean", "description": "是否双向测量"},
				"light_enabled":       map[string]any{"type": "boolean", "description": "可选：是否启用高频小包"},
				"light_interval_sec":  map[string]any{"type": "number", "description": "可选：小包发包间隔秒（1-60）"},
				"light_payload_bytes": map[string]any{"type": "number", "description": "可选：小包载荷字节数（32-1200）"},
				"bulk_enabled":        map[string]any{"type": "boolean", "description": "可选：是否启用周期大包"},
				"interval_sec":        map[string]any{"type": "number", "description": "大包周期秒，0 为手动"},
				"duration_sec":        map[string]any{"type": "number", "description": "单次大包时长秒"},
				"max_bytes_mb":        map[string]any{"type": "number", "description": "大包流量上限 MB"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				protos, hasProtos := strSliceArg(args, "protocols")
				defaultProto := agent.ProtocolAll
				if hasProtos {
					defaultProto = ""
				}
				in := agent.CreateTaskInput{
					Name:              strArg(args, "name", ""),
					SourceAgentID:     int64(intArg(args, "source_agent_id", 0)),
					TargetAgentID:     int64(intArg(args, "target_agent_id", 0)),
					Protocol:          strArg(args, "protocol", defaultProto),
					IPFamily:          strArg(args, "ip_family", agent.IPFamilyAuto),
					Bidirectional:     boolArg(args, "bidirectional"),
					LightIntervalSec:  intArg(args, "light_interval_sec", 0),
					LightPayloadBytes: intArg(args, "light_payload_bytes", 0),
					IntervalSec:       intArg(args, "interval_sec", 300),
					DurationSec:       intArg(args, "duration_sec", 10),
					MaxBytesMB:        intArg(args, "max_bytes_mb", 64),
				}
				if hasProtos {
					in.Protocols = protos
				}
				if v, ok := args["tcp_enabled"].(bool); ok {
					in.TCPEnabled = &v
				}
				if v, ok := args["tls_enabled"].(bool); ok {
					in.TLSEnabled = &v
				}
				if v, ok := args["quic_enabled"].(bool); ok {
					in.QUICEnabled = &v
				}
				if v, ok := args["light_enabled"].(bool); ok {
					in.LightEnabled = &v
				}
				if v, ok := args["bulk_enabled"].(bool); ok {
					in.BulkEnabled = &v
				}
				task, err := c.agents.CreateTask(ctx, in)
				if err != nil {
					return nil, err
				}
				if c.agentHub != nil {
					c.agentHub.SyncNodes(ctx, task.SourceAgentID, task.TargetAgentID)
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_task_created", Actor: "key:" + key.Name, Target: task.SourceAgentName + " -> " + task.TargetAgentName, Detail: task.Protocol})
				return task, nil
			},
		},
		mcp.Tool{
			Name:        "agents_task_update",
			Description: "更新单个节点互测任务配置：支持单独开关指定协议探测（tcp_enabled / tls_enabled / quic_enabled 或 enable_protocols / disable_protocols / protocols / protocol）、以及修改名称、IP 族、单/双向、小包/大包参数与启停，并即时下发至两端节点",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":                  map[string]any{"type": "number", "description": "任务 ID（必填）"},
				"name":                map[string]any{"type": "string", "description": "可选：任务名称"},
				"protocol":            map[string]any{"type": "string", "description": "可选：直接设置协议组合（tcp / tls / quic / tcp_quic / tcp_tls / tls_quic / all）"},
				"protocols":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：直接设置启用的协议列表，例如 [\"tcp\",\"tls\"]"},
				"tcp_enabled":         map[string]any{"type": "boolean", "description": "可选：单独开启或关闭该任务的 TCP 协议探测（不影响其他已启用协议）"},
				"tls_enabled":         map[string]any{"type": "boolean", "description": "可选：单独开启或关闭该任务的 TLS 协议探测（不影响其他已启用协议）"},
				"quic_enabled":        map[string]any{"type": "boolean", "description": "可选：单独开启或关闭该任务的 QUIC 协议探测（不影响其他已启用协议）"},
				"enable_protocols":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：增量开启指定协议，例如 [\"quic\"]"},
				"disable_protocols":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：增量关闭指定协议，例如 [\"tcp\",\"quic\"]"},
				"ip_family":           map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6 / dual"},
				"bidirectional":       map[string]any{"type": "boolean", "description": "可选：是否双向测量"},
				"light_enabled":       map[string]any{"type": "boolean", "description": "可选：是否启用高频小包"},
				"light_interval_sec":  map[string]any{"type": "number", "description": "可选：小包发包间隔秒（1-60）"},
				"light_payload_bytes": map[string]any{"type": "number", "description": "可选：小包载荷字节数（32-1200）"},
				"bulk_enabled":        map[string]any{"type": "boolean", "description": "可选：是否启用周期大包"},
				"interval_sec":        map[string]any{"type": "number", "description": "可选：大包周期秒，0 为手动"},
				"duration_sec":        map[string]any{"type": "number", "description": "可选：单次大包时长秒"},
				"max_bytes_mb":        map[string]any{"type": "number", "description": "可选：大包流量上限 MB"},
				"enabled":             map[string]any{"type": "boolean", "description": "可选：true 启用任务，false 暂停任务"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid task id is required")
				}
				var in agent.UpdateTaskInput
				if v, ok := args["name"].(string); ok {
					in.Name = &v
				}
				if v, ok := args["protocol"].(string); ok {
					in.Protocol = &v
				}
				if protos, ok := strSliceArg(args, "protocols"); ok {
					in.Protocols = protos
				}
				if enProtos, ok := strSliceArg(args, "enable_protocols"); ok {
					in.EnableProtocols = enProtos
				}
				if disProtos, ok := strSliceArg(args, "disable_protocols"); ok {
					in.DisableProtocols = disProtos
				}
				if v, ok := args["tcp_enabled"].(bool); ok {
					in.TCPEnabled = &v
				}
				if v, ok := args["tls_enabled"].(bool); ok {
					in.TLSEnabled = &v
				}
				if v, ok := args["quic_enabled"].(bool); ok {
					in.QUICEnabled = &v
				}
				if v, ok := args["ip_family"].(string); ok {
					in.IPFamily = &v
				}
				if v, ok := args["bidirectional"].(bool); ok {
					in.Bidirectional = &v
				}
				if v, ok := args["light_enabled"].(bool); ok {
					in.LightEnabled = &v
				}
				if v, ok := args["light_interval_sec"].(float64); ok {
					n := int(v)
					in.LightIntervalSec = &n
				}
				if v, ok := args["light_payload_bytes"].(float64); ok {
					n := int(v)
					in.LightPayloadBytes = &n
				}
				if v, ok := args["bulk_enabled"].(bool); ok {
					in.BulkEnabled = &v
				}
				if v, ok := args["interval_sec"].(float64); ok {
					n := int(v)
					in.IntervalSec = &n
				}
				if v, ok := args["duration_sec"].(float64); ok {
					n := int(v)
					in.DurationSec = &n
				}
				if v, ok := args["max_bytes_mb"].(float64); ok {
					n := int(v)
					in.MaxBytesMB = &n
				}
				if v, ok := args["enabled"].(bool); ok {
					in.Enabled = &v
				}
				task, err := c.agents.UpdateTask(ctx, id, in)
				if err != nil {
					if errors.Is(err, agent.ErrBadInput) {
						return nil, errors.New("invalid task parameters: ensure name is valid and at least one valid protocol (tcp/tls/quic) remains enabled; use enabled=false to pause the task")
					}
					return nil, err
				}
				if c.agentHub != nil {
					c.agentHub.SyncNodes(ctx, task.SourceAgentID, task.TargetAgentID)
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_task_updated", Actor: "key:" + key.Name, Target: task.Name, Detail: task.Protocol + " / " + task.StatusLabel})
				return task, nil
			},
		},
		mcp.Tool{
			Name:        "agents_task_delete",
			Description: "删除指定的节点互测任务并即时同步两端节点",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "任务 ID"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid task id is required")
				}
				task, err := c.agents.GetTask(ctx, id)
				if err != nil {
					return nil, err
				}
				if err := c.agents.DeleteTask(ctx, id); err != nil {
					return nil, err
				}
				if c.agentHub != nil {
					c.agentHub.SyncNodes(ctx, task.SourceAgentID, task.TargetAgentID)
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_task_deleted", Actor: "key:" + key.Name, Target: task.Name})
				return map[string]any{"deleted": true, "id": id, "name": task.Name}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_task_run_now",
			Description: "立即触发一次节点互测任务（经 WSS 调度双向 H1/H2/H3 探测）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "任务 ID"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid task id is required")
				}
				res, err := c.agentHub.RunTask(ctx, id)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_task_run", Actor: "key:" + key.Name, Target: strconv.FormatInt(id, 10), Detail: strings.Join(res.Protocols, ",")})
				return res, nil
			},
		},
		mcp.Tool{
			Name:        "agents_trigger_update",
			Description: "向在线节点下发手动检查与更新指令（由 Agent 自行检测并下载更新）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":             map[string]any{"type": "number", "description": "节点 ID"},
				"force":          map[string]any{"type": "boolean", "description": "是否强制重新安装同版本"},
				"target_version": map[string]any{"type": "string", "description": "可选：指定目标版本标签"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid node id is required")
				}
				node, err := c.agents.GetNode(ctx, id)
				if err != nil {
					return nil, err
				}
				if err := c.agentHub.TriggerUpdate(ctx, id, boolArg(args, "force"), strArg(args, "target_version", "")); err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_update_triggered", Actor: "key:" + key.Name, Target: node.Name})
				return map[string]any{"status": "dispatched", "node_id": id, "name": node.Name}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_task_toggle",
			Description: "启用或暂停指定节点互测任务",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":      map[string]any{"type": "number", "description": "任务 ID"},
				"enabled": map[string]any{"type": "boolean", "description": "true 启用，false 暂停"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid task id is required")
				}
				enabled := boolArg(args, "enabled")
				task, err := c.agents.UpdateTask(ctx, id, agent.UpdateTaskInput{Enabled: &enabled})
				if err != nil {
					return nil, err
				}
				if c.agentHub != nil {
					c.agentHub.SyncNodes(ctx, task.SourceAgentID, task.TargetAgentID)
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_task_updated", Actor: "key:" + key.Name, Target: task.Name, Detail: task.StatusLabel})
				return task, nil
			},
		},
		mcp.Tool{
			Name:        "agents_results_list",
			Description: "查询节点互测原始探测记录（支持按任务 ID、attempt_id、协议、方向与时间筛选，默认精简 JSONL）",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"task_id":         map[string]any{"type": "number", "description": "可选：按任务 ID 筛选"},
				"attempt_id":      map[string]any{"type": "string", "description": "可选：按单次执行 attempt_id 精准筛选"},
				"protocol":        map[string]any{"type": "string", "description": "可选：tcp / tls / quic / all"},
				"direction":       map[string]any{"type": "string", "description": "可选：a_to_b / b_to_a"},
				"since_hours":     map[string]any{"type": "number", "description": "可选：仅看最近 N 小时"},
				"include_samples": map[string]any{"type": "boolean", "description": "是否附带原始 rtt_samples_ms 样本数组"},
				"limit":           map[string]any{"type": "number", "description": "返回条数，默认 50，最大 500"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				return c.agents.ListProbeResults(ctx, agent.ProbeQuery{
					TaskID:         int64(intArg(args, "task_id", 0)),
					AttemptID:      strArg(args, "attempt_id", ""),
					Protocol:       strArg(args, "protocol", ""),
					Direction:      strArg(args, "direction", ""),
					SinceHours:     intArg(args, "since_hours", 0),
					IncludeSamples: boolArg(args, "include_samples"),
					Limit:          intArg(args, "limit", 50),
				})
			},
		},
		mcp.Tool{
			Name:        "agents_probe_compare",
			Description: "对比分析 H1 / H2 / H3 / Raw TCP / Raw QUIC 与双向链路的成功率、握手、TTFB、RTT P50/P95/P99 长尾比、抖动、吞吐与重传丢包",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"task_id":     map[string]any{"type": "number", "description": "可选：按任务 ID 筛选"},
				"since_hours": map[string]any{"type": "number", "description": "统计窗口小时数，默认 24"},
				"direction":   map[string]any{"type": "string", "description": "可选：a_to_b / b_to_a"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				return c.agents.CompareProbeResults(ctx, int64(intArg(args, "task_id", 0)), intArg(args, "since_hours", 24), strArg(args, "direction", ""))
			},
		},
		mcp.Tool{
			Name:        "agents_diag_run",
			Description: "在指定在线节点上即时执行单节点或对端诊断（http / dns / dot / doh / pmtu / ping / trace），实时返回完整指标与报文摘要",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"agent_id":        map[string]any{"type": "number", "description": "执行节点 ID"},
				"kind":            map[string]any{"type": "string", "description": "http / dns / dot / doh / pmtu / ping / trace"},
				"target":          map[string]any{"type": "string", "description": "目标 URL / 域名 / IP（若指定 target_agent_id 可留空）"},
				"target_agent_id": map[string]any{"type": "number", "description": "可选：对端节点 ID（用于节点间互 trace / ping / pmtu）"},
				"ip_family":       map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6"},
				"protocol":        map[string]any{"type": "string", "description": "可选：h1 / h2 / h3 / udp / tcp / icmp"},
				"port":            map[string]any{"type": "number", "description": "可选：覆盖目标端口"},
				"record_type":     map[string]any{"type": "string", "description": "可选：DNS 记录类型 A/AAAA/CNAME/MX/TXT/NS/HTTPS"},
				"server":          map[string]any{"type": "string", "description": "可选：DNS/DoT/DoH 解析服务器地址"},
				"count":           map[string]any{"type": "number", "description": "可选：Ping 次数（默认 8）"},
				"max_hops":        map[string]any{"type": "number", "description": "可选：Trace 最大跳数（默认 24）"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				agentID := int64(intArg(args, "agent_id", 0))
				req := agent.DiagRunRequest{
					AgentID:       agentID,
					TargetAgentID: int64(intArg(args, "target_agent_id", 0)),
					Kind:          strArg(args, "kind", ""),
					Target:        strArg(args, "target", ""),
					IPFamily:      strArg(args, "ip_family", ""),
					Protocol:      strArg(args, "protocol", ""),
					Port:          intArg(args, "port", 0),
					RecordType:    strArg(args, "record_type", ""),
					Server:        strArg(args, "server", ""),
					Count:         intArg(args, "count", 0),
					MaxHops:       intArg(args, "max_hops", 0),
				}
				res, err := c.agentHub.RunDiag(ctx, agentID, req)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_run", Actor: "mcp:" + k.Name, Target: res.Kind + ":" + res.Target, Detail: res.AgentName})
				return res, nil
			},
		},
		mcp.Tool{
			Name:        "dns_lookup",
			Description: "并发轻量 DNS 解析工具：支持单个或批量域名/IP（IP 自动查 PTR/rDNS），记录类型支持 ALL（A/AAAA/CNAME）、A、AAAA、CNAME、TXT、MX、NS、PTR",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name":        map[string]any{"type": "string", "description": "单个域名或 IP（IP 自动查 PTR）"},
				"names":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "批量域名或 IP（最多 30 个）"},
				"record_type": map[string]any{"type": "string", "description": "可选：ALL / A / AAAA / CNAME / TXT / MX / NS / PTR，默认 ALL"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				var targets []string
				if single := strArg(args, "name", ""); single != "" {
					targets = append(targets, single)
				}
				if raw, ok := args["names"].([]any); ok {
					for _, item := range raw {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							targets = append(targets, strings.TrimSpace(s))
						}
					}
				}
				if len(targets) == 0 {
					return nil, errors.New("name or names is required")
				}
				return runDNSLookup(ctx, targets, strArg(args, "record_type", "ALL")), nil
			},
		},
		mcp.Tool{
			Name:        "ip_lookup",
			Description: "并发批量查询 IP 或域名的 ASN、运营商、netname、org 与归属地区（域名会自动先做 DNS 解析）；基于 iptoasn、GeoLite2、Merged-IP、RIPEstat IRR/WHOIS、RIPE IPmap 与 DB-IP City Lite",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"ip":  map[string]any{"type": "string", "description": "单个 IP 或域名"},
				"ips": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "批量 IP 或域名（最多 50 个）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				var targets []string
				if single := strArg(args, "ip", ""); single != "" {
					targets = append(targets, single)
				}
				if raw, ok := args["ips"].([]any); ok {
					for _, item := range raw {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							targets = append(targets, strings.TrimSpace(s))
						}
					}
				}
				if len(targets) == 0 {
					return nil, errors.New("ip or ips is required")
				}
				db := c.agentHub.ASNDB()
				if db == nil {
					return nil, errors.New("ip lookup database is not initialized")
				}
				return db.LookupTargets(ctx, targets), nil
			},
		},
		mcp.Tool{
			Name:        "agents_trace",
			Description: "结构化逐跳路由追踪：由指定节点向外部 IP/域名或另一节点发起追踪，支持 ICMP/UDP/TCP 与双节点去程/回程双向对比，返回每跳 IP、rDNS、ASN、运营商、netname、地区（region_label/country/region_source）、ECMP 分支与 RTT；需单独并发查多个 IP/域名时可搭配 ip_lookup",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"agent_id":        map[string]any{"type": "number", "description": "源节点 ID"},
				"target":          map[string]any{"type": "string", "description": "目标 IP 或域名（与 target_agent_id 二选一）"},
				"target_agent_id": map[string]any{"type": "number", "description": "可选：目标节点 ID"},
				"bidirectional":   map[string]any{"type": "boolean", "description": "可选：指定 target_agent_id 时是否并发执行去程(A->B)+回程(B->A)双向追踪"},
				"protocol":        map[string]any{"type": "string", "description": "可选：auto / icmp / udp / tcp"},
				"port":            map[string]any{"type": "number", "description": "可选：TCP 追踪目标端口（默认 443）"},
				"ip_family":       map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6"},
				"max_hops":        map[string]any{"type": "number", "description": "可选：最大跳数，默认 24"},
				"queries":         map[string]any{"type": "number", "description": "可选：每跳探测次数，默认 3"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				agentID := int64(intArg(args, "agent_id", 0))
				targetAgentID := int64(intArg(args, "target_agent_id", 0))
				req := agent.DiagRunRequest{
					AgentID:       agentID,
					TargetAgentID: targetAgentID,
					Kind:          agent.DiagTrace,
					Target:        strArg(args, "target", ""),
					Protocol:      strArg(args, "protocol", "auto"),
					Port:          intArg(args, "port", 0),
					IPFamily:      strArg(args, "ip_family", ""),
					MaxHops:       intArg(args, "max_hops", 24),
					Queries:       intArg(args, "queries", 3),
				}
				if boolArg(args, "bidirectional") && targetAgentID > 0 {
					bi, err := c.agentHub.RunBidirectionalDiag(ctx, req)
					if err != nil {
						return nil, err
					}
					stripTraceSummary(bi.Forward)
					stripTraceSummary(bi.Reverse)
					if db := c.agentHub.ASNDB(); db != nil {
						for _, tr := range []*agent.DiagResult{bi.Forward, bi.Reverse} {
							if tr != nil && tr.Trace != nil && tr.TargetIP != "" {
								if infos := db.LookupTargets(ctx, []string{tr.TargetIP}); len(infos) > 0 {
									tr.Trace["target_info"] = infos[0]
								}
							}
						}
					}
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_run", Actor: "mcp:" + k.Name, Target: "trace:bidirectional", Detail: strconv.FormatInt(agentID, 10) + "<->" + strconv.FormatInt(targetAgentID, 10)})
					return bi, nil
				}
				res, err := c.agentHub.RunDiag(ctx, agentID, req)
				if err != nil {
					return nil, err
				}
				stripTraceSummary(&res)
				if res.Trace != nil && res.TargetIP != "" {
					if db := c.agentHub.ASNDB(); db != nil {
						if infos := db.LookupTargets(ctx, []string{res.TargetIP}); len(infos) > 0 {
							res.Trace["target_info"] = infos[0]
						}
					}
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_run", Actor: "mcp:" + k.Name, Target: "trace:" + res.Target, Detail: res.AgentName})
				return res, nil
			},
		},
		mcp.Tool{
			Name:        "agents_ping",
			Description: "由指定节点向外部目标或对端节点执行多包 Ping（支持 ICMP/TCP 与双节点双向对比），返回丢包率、Min/Avg/P50/P95/P99/Max/Jitter 与 TTL",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"agent_id":        map[string]any{"type": "number", "description": "源节点 ID"},
				"target":          map[string]any{"type": "string", "description": "目标 IP/域名（与 target_agent_id 二选一）"},
				"target_agent_id": map[string]any{"type": "number", "description": "可选：目标节点 ID"},
				"bidirectional":   map[string]any{"type": "boolean", "description": "可选：指定 target_agent_id 时是否执行双向互 Ping"},
				"protocol":        map[string]any{"type": "string", "description": "可选：auto / icmp / tcp"},
				"port":            map[string]any{"type": "number", "description": "可选：TCP Ping 目标端口"},
				"ip_family":       map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6"},
				"count":           map[string]any{"type": "number", "description": "可选：发包数，默认 8"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				agentID := int64(intArg(args, "agent_id", 0))
				targetAgentID := int64(intArg(args, "target_agent_id", 0))
				req := agent.DiagRunRequest{
					AgentID:       agentID,
					TargetAgentID: targetAgentID,
					Kind:          agent.DiagPing,
					Target:        strArg(args, "target", ""),
					Protocol:      strArg(args, "protocol", "auto"),
					Port:          intArg(args, "port", 0),
					IPFamily:      strArg(args, "ip_family", ""),
					Count:         intArg(args, "count", 8),
				}
				if boolArg(args, "bidirectional") && targetAgentID > 0 {
					bi, err := c.agentHub.RunBidirectionalDiag(ctx, req)
					if err != nil {
						return nil, err
					}
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_run", Actor: "mcp:" + k.Name, Target: "ping:bidirectional", Detail: strconv.FormatInt(agentID, 10) + "<->" + strconv.FormatInt(targetAgentID, 10)})
					return bi, nil
				}
				res, err := c.agentHub.RunDiag(ctx, agentID, req)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_run", Actor: "mcp:" + k.Name, Target: "ping:" + res.Target, Detail: res.AgentName})
				return res, nil
			},
		},
		mcp.Tool{
			Name:        "agents_diag_tasks_list",
			Description: "列出全部定时单节点/对端诊断监控任务（HTTP / DNS / DoT / DoH / PMTU / Ping / Trace）及其最新结果",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.agents.ListDiagTasks(ctx)
			},
		},
		mcp.Tool{
			Name:        "agents_diag_task_create",
			Description: "创建定时单节点或对端诊断任务（HTTP / DNS / DoT / DoH / PMTU / Ping / Trace）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"name":            map[string]any{"type": "string", "description": "任务名称"},
				"agent_id":        map[string]any{"type": "number", "description": "执行节点 ID"},
				"target_agent_id": map[string]any{"type": "number", "description": "可选：目标节点 ID（用于互 trace / ping / pmtu）"},
				"kind":            map[string]any{"type": "string", "description": "http / dns / dot / doh / pmtu / ping / trace"},
				"target":          map[string]any{"type": "string", "description": "目标 URL / 域名 / IP"},
				"interval_sec":    map[string]any{"type": "number", "description": "周期秒数，默认 300"},
				"ip_family":       map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6"},
				"protocol":        map[string]any{"type": "string", "description": "可选：h1 / h2 / h3 / udp / tcp / icmp"},
				"server":          map[string]any{"type": "string", "description": "可选：DNS / DoT / DoH 解析器地址"},
				"record_type":     map[string]any{"type": "string", "description": "可选：DNS 记录类型"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				created, err := c.agents.CreateDiagTask(ctx, agent.CreateDiagTaskInput{
					Name:          strArg(args, "name", ""),
					AgentID:       int64(intArg(args, "agent_id", 0)),
					TargetAgentID: int64(intArg(args, "target_agent_id", 0)),
					Kind:          strArg(args, "kind", ""),
					Target:        strArg(args, "target", ""),
					IntervalSec:   intArg(args, "interval_sec", 300),
					Params: agent.DiagParams{
						IPFamily:   strArg(args, "ip_family", ""),
						Protocol:   strArg(args, "protocol", ""),
						Server:     strArg(args, "server", ""),
						RecordType: strArg(args, "record_type", ""),
					},
				})
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_task_created", Actor: "mcp:" + k.Name, Target: created.Name, Detail: created.Kind})
				return created, nil
			},
		},
		mcp.Tool{
			Name:        "agents_diag_task_toggle",
			Description: "启停指定的定时诊断任务",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":      map[string]any{"type": "number", "description": "诊断任务 ID"},
				"enabled": map[string]any{"type": "boolean", "description": "true 启用 / false 暂停"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				en := boolArg(args, "enabled")
				updated, err := c.agents.UpdateDiagTask(ctx, id, agent.UpdateDiagTaskInput{Enabled: &en})
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_task_updated", Actor: "mcp:" + k.Name, Target: updated.Name, Detail: updated.Status})
				return updated, nil
			},
		},
		mcp.Tool{
			Name:        "agents_diag_task_update",
			Description: "更新单个定时诊断任务配置（名称、目标、周期、协议、IP 族、端口、DNS 参数与启停，未传字段保持不变）",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id":           map[string]any{"type": "number", "description": "诊断任务 ID（必填）"},
				"name":         map[string]any{"type": "string", "description": "可选：任务名称"},
				"target":       map[string]any{"type": "string", "description": "可选：目标 URL / 域名 / IP"},
				"interval_sec": map[string]any{"type": "number", "description": "可选：周期秒数（30-86400）"},
				"ip_family":    map[string]any{"type": "string", "description": "可选：auto / ipv4 / ipv6"},
				"protocol":     map[string]any{"type": "string", "description": "可选：h1 / h2 / h3 / udp / tcp / icmp"},
				"port":         map[string]any{"type": "number", "description": "可选：覆盖目标端口"},
				"server":       map[string]any{"type": "string", "description": "可选：DNS / DoT / DoH 解析器地址"},
				"record_type":  map[string]any{"type": "string", "description": "可选：DNS 记录类型"},
				"count":        map[string]any{"type": "number", "description": "可选：Ping 次数"},
				"max_hops":     map[string]any{"type": "number", "description": "可选：Trace 最大跳数"},
				"enabled":      map[string]any{"type": "boolean", "description": "可选：true 启用 / false 暂停"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid diag task id is required")
				}
				cur, err := c.agents.GetDiagTask(ctx, id)
				if err != nil {
					return nil, err
				}
				var in agent.UpdateDiagTaskInput
				if v, ok := args["name"].(string); ok {
					in.Name = &v
				}
				if v, ok := args["target"].(string); ok {
					in.Target = &v
				}
				if v, ok := args["interval_sec"].(float64); ok {
					n := int(v)
					in.IntervalSec = &n
				}
				if v, ok := args["enabled"].(bool); ok {
					in.Enabled = &v
				}
				params := cur.Params
				paramsChanged := false
				if v, ok := args["ip_family"].(string); ok {
					params.IPFamily = strings.TrimSpace(v)
					paramsChanged = true
				}
				if v, ok := args["protocol"].(string); ok {
					params.Protocol = strings.TrimSpace(v)
					paramsChanged = true
				}
				if v, ok := args["port"].(float64); ok {
					params.Port = int(v)
					paramsChanged = true
				}
				if v, ok := args["server"].(string); ok {
					params.Server = strings.TrimSpace(v)
					paramsChanged = true
				}
				if v, ok := args["record_type"].(string); ok {
					params.RecordType = strings.TrimSpace(v)
					paramsChanged = true
				}
				if v, ok := args["count"].(float64); ok {
					params.Count = int(v)
					paramsChanged = true
				}
				if v, ok := args["max_hops"].(float64); ok {
					params.MaxHops = int(v)
					paramsChanged = true
				}
				if paramsChanged {
					in.Params = &params
				}
				updated, err := c.agents.UpdateDiagTask(ctx, id, in)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_task_updated", Actor: "mcp:" + k.Name, Target: updated.Name, Detail: updated.Status})
				return updated, nil
			},
		},
		mcp.Tool{
			Name:        "agents_diag_task_delete",
			Description: "删除指定的定时诊断任务",
			Scope:       apikey.ScopeAgentsWrite,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "number", "description": "诊断任务 ID"},
			}),
			Call: func(ctx context.Context, k apikey.Key, args map[string]any) (any, error) {
				id := int64(intArg(args, "id", 0))
				if id <= 0 {
					return nil, errors.New("valid diag task id is required")
				}
				dt, err := c.agents.GetDiagTask(ctx, id)
				if err != nil {
					return nil, err
				}
				if err := c.agents.DeleteDiagTask(ctx, id); err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "agent_diag_task_deleted", Actor: "mcp:" + k.Name, Target: dt.Name})
				return map[string]any{"deleted": true, "id": id, "name": dt.Name}, nil
			},
		},
		mcp.Tool{
			Name:        "agents_diag_results_list",
			Description: "查询最近单节点与即时诊断历史记录（含 Trace 跳点、PMTU 1200B 检测、DoT/DoH 解析与 Ping 统计）",
			Scope:       apikey.ScopeAgentsRead,
			Group:       "agents",
			GroupLabel:  "节点与测量",
			InputSchema: objSchema(map[string]any{
				"task_id":  map[string]any{"type": "number", "description": "可选：按诊断任务 ID 筛选"},
				"agent_id": map[string]any{"type": "number", "description": "可选：按节点 ID 筛选"},
				"kind":     map[string]any{"type": "string", "description": "可选：http / dns / dot / doh / pmtu / ping / trace"},
				"limit":    map[string]any{"type": "number", "description": "返回条数，默认 20"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				items, err := c.agents.ListDiagResults(ctx, int64(intArg(args, "task_id", 0)), int64(intArg(args, "agent_id", 0)), strArg(args, "kind", ""), intArg(args, "limit", 20))
				if err != nil {
					return nil, err
				}
				return map[string]any{"count": len(items), "items": items}, nil
			},
		},
	)
	c.registerMCPOpsTools(srv)
	return srv
}

func (c *Console) listAPIKeys(r *http.Request) (httpx.Result, error) {
	view, err := c.apikeys.List(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) createAPIKey(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input apikey.CreateInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	created, err := c.apikeys.Create(r.Context(), actor.Username, input)
	if err != nil {
		if errors.Is(err, apikey.ErrBadInput) {
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "api_key_created",
		Actor:  actor.Username,
		Target: created.Key.Name,
		Detail: created.Key.Prefix,
	})
	return httpx.Created(created), nil
}

func (c *Console) updateAPIKey(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	var input apikey.UpdateInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	updated, err := c.apikeys.Update(r.Context(), id, input)
	if err != nil {
		switch {
		case errors.Is(err, apikey.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, apikey.ErrNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		default:
			return httpx.Result{}, err
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "api_key_updated",
		Actor:  actor.Username,
		Target: updated.Name,
		Detail: strconv.Itoa(len(updated.Scopes)) + " scopes",
	})
	return httpx.OK(updated), nil
}

func (c *Console) revokeAPIKey(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	revoked, err := c.apikeys.Revoke(r.Context(), id)
	if err != nil {
		if errors.Is(err, apikey.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "api_key_revoked",
		Actor:  actor.Username,
		Target: revoked.Name,
		Detail: revoked.Prefix,
	})
	return httpx.OK(revoked), nil
}

func stripTraceSummary(res *agent.DiagResult) {
	if res == nil || res.Trace == nil {
		return
	}
	delete(res.Trace, "summary")
	delete(res.Trace, "as_path")
}

func (c *Console) mcpInfo(_ *http.Request) (httpx.Result, error) {
	return httpx.OK(map[string]any{
		"enabled":  c.mcpEnabled.Load(),
		"endpoint": "/api/v1/mcp",
		"protocol": "2025-03-26",
		"format":   "jsonl",
		"formats":  []string{"jsonl", "json"},
		"tools":    c.mcp.ToolDescriptors(),
	}), nil
}

func (c *Console) setMCPConfig(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.DecodeJSON(r, &body, 256); err != nil {
		return httpx.Result{}, err
	}
	val := "0"
	detail := "disabled"
	if body.Enabled {
		val = "1"
		detail = "enabled"
	}
	if _, err := c.db.ExecContext(r.Context(), `
		INSERT INTO feature_flags (key, value) VALUES ('mcp_enabled', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, val); err != nil {
		return httpx.Result{}, err
	}
	c.mcpEnabled.Store(body.Enabled)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "mcp_config_updated",
		Actor:  actor.Username,
		Target: "mcp",
		Detail: detail,
	})
	return c.mcpInfo(r)
}
