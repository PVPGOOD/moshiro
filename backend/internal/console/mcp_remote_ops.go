package console

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
)

func parseStrSliceArg(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, it := range raw {
		if s, ok := it.(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func (c *Console) registerMCPRemoteOpsTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "ops_capabilities",
			Description: "探测节点 OS、发行版、包管理器（apt/apk/dnf/yum/zypper/pacman/opkg）、运行权限模式（direct/sudo_helper/socket_helper/unprivileged）、本地开关、关键包版本及重启状态",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称（与 node_id 二选一）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				caps, err := c.agentHub.RequestOpsCapabilities(ctx, nid)
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nid, "node_name": nname, "capabilities": caps}, nil
			},
		},
		mcp.Tool{
			Name:        "ops_pkg_check",
			Description: "通过节点对应包管理器（apt/apk/dnf/yum/zypper/pacman/opkg）只读检查可升级软件包与安全补丁，支持逻辑别名如 openssh",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":       map[string]any{"type": "number", "description": "节点 ID"},
				"name":          map[string]any{"type": "string", "description": "节点名称"},
				"security_only": map[string]any{"type": "boolean", "description": "仅列出安全更新"},
				"packages":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选：限定检查的包名或别名（如 openssh）"},
				"refresh":       map[string]any{"type": "boolean", "description": "是否先刷新索引（默认 true）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				refresh := mcpBoolArg(args, "refresh", true)
				res, err := c.agentHub.RequestOpsPkgCheck(ctx, nid, agent.OpsPkgCheckRequest{
					SecurityOnly: mcpBoolArg(args, "security_only", false),
					Packages:     parseStrSliceArg(args, "packages"),
					Refresh:      &refresh,
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nid, "node_name": nname, "result": res}, nil
			},
		},
		mcp.Tool{
			Name:        "ops_pkg_upgrade",
			Description: "对节点执行结构化软件包安全更新（默认 dry_run=true 预览；涉及 openssh 时重启前自动执行 sshd -t 校验）；全程写入 ops_history 以便后续按分钟审计",
			Scope:       apikey.ScopeOpsPatch,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":       map[string]any{"type": "number", "description": "节点 ID"},
				"name":          map[string]any{"type": "string", "description": "节点名称"},
				"security_only": map[string]any{"type": "boolean", "description": "仅应用安全更新（未传 packages 时生效）"},
				"packages":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "包名或逻辑别名列表（如 openssh、openssl）"},
				"dry_run":       map[string]any{"type": "boolean", "description": "是否仅预览不实际修改（默认 true）"},
				"restart_sshd":  map[string]any{"type": "boolean", "description": "更新 openssh 后是否经 sshd -t 校验并重载（默认 true）"},
				"timeout_sec":   map[string]any{"type": "number", "description": "超时秒数（默认 180，上限 600）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				dryRun := mcpBoolArg(args, "dry_run", true)
				restartSSHD := mcpBoolArg(args, "restart_sshd", true)
				pkgs := parseStrSliceArg(args, "packages")
				req := agent.OpsPkgUpgradeRequest{
					SecurityOnly: mcpBoolArg(args, "security_only", false),
					Packages:     pkgs,
					DryRun:       &dryRun,
					RestartSSHD:  &restartSSHD,
					TimeoutSec:   int(mcpInt64Arg(args, "timeout_sec", 180)),
				}
				res, err := c.agentHub.RequestOpsPkgUpgrade(ctx, nid, req)
				if err != nil {
					return nil, err
				}
				target := strings.Join(pkgs, ",")
				if target == "" {
					if req.SecurityOnly {
						target = "security-updates"
					} else {
						target = "all-updates"
					}
				}
				summary := fmt.Sprintf("pkg_upgrade(%s) dry_run=%v ok=%v", res.PkgManager, res.DryRun, res.OK)
				if len(res.Upgraded) > 0 {
					summary += fmt.Sprintf(" upgraded=%d", len(res.Upgraded))
				}
				if ms := c.agents.Metrics(); ms != nil {
					_, _ = ms.RecordOpsEvent(ctx, metrics.OpsEvent{
						NodeID:     nid,
						TS:         time.Now().UTC().Unix(),
						ActorKey:   key.Name,
						Action:     "pkg_upgrade",
						Target:     target,
						DryRun:     res.DryRun,
						OK:         res.OK,
						ExitCode:   res.ExitCode,
						DurationMS: res.DurationMS,
						Summary:    summary,
						Detail: map[string]any{
							"pkg_manager":     res.PkgManager,
							"execution_mode":  res.ExecutionMode,
							"upgraded":        res.Upgraded,
							"reboot_required": res.RebootRequired,
							"sshd_checked":    res.SSHDChecked,
							"sshd_restarted":  res.SSHDRestarted,
							"error":           res.Error,
						},
					})
				}
				_ = c.audit.Record(ctx, nil, auditEvent{
					Action: "mcp_ops_pkg_upgrade",
					Actor:  "key:" + key.Name,
					Target: nname,
					Detail: summary + " target=" + target,
				})
				return map[string]any{"node_id": nid, "node_name": nname, "result": res}, nil
			},
		},
		mcp.Tool{
			Name:        "ops_reboot_status",
			Description: "检查节点是否需要重启（/var/run/reboot-required 或 needs-restarting -r）及关联软件包",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				caps, err := c.agentHub.RequestOpsCapabilities(ctx, nid)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"node_id":         nid,
					"node_name":       nname,
					"reboot_required": caps.RebootRequired,
					"reboot_packages": caps.RebootPackages,
					"execution_mode":  caps.ExecutionMode,
					"allow_reboot":    caps.AllowShellReboot,
				}, nil
			},
		},
		mcp.Tool{
			Name:        "shell_reboot",
			Description: "延迟重启指定节点（必须 confirm=true 且节点本地启用 allow_shell_reboot），全程写入 ops_history 与审计日志",
			Scope:       apikey.ScopeShellReboot,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":   map[string]any{"type": "number", "description": "节点 ID"},
				"name":      map[string]any{"type": "string", "description": "节点名称"},
				"confirm":   map[string]any{"type": "boolean", "description": "必须为 true 才会执行重启"},
				"delay_sec": map[string]any{"type": "number", "description": "延迟秒数（默认 5，范围 1-600）"},
				"reason":    map[string]any{"type": "string", "description": "重启原因（写入审计）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				confirm := mcpBoolArg(args, "confirm", false)
				delay := int(mcpInt64Arg(args, "delay_sec", 5))
				reason := mcpStrArg(args, "reason", "")
				res, err := c.agentHub.RequestShellReboot(ctx, nid, agent.ShellRebootRequest{
					Confirm:  confirm,
					DelaySec: delay,
					Reason:   reason,
				})
				if err != nil {
					return nil, err
				}
				summary := fmt.Sprintf("shell_reboot scheduled=%v delay=%ds", res.Scheduled, res.DelaySec)
				if reason != "" {
					summary += " reason=" + reason
				}
				if ms := c.agents.Metrics(); ms != nil {
					_, _ = ms.RecordOpsEvent(ctx, metrics.OpsEvent{
						NodeID:          nid,
						TS:              time.Now().UTC().Unix(),
						ActorKey:        key.Name,
						Action:          "shell_reboot",
						Target:          nname,
						OK:              res.OK,
						RebootTriggered: res.Scheduled,
						Summary:         summary,
						Detail:          map[string]any{"execution_mode": res.ExecutionMode, "error": res.Error, "reason": reason},
					})
				}
				_ = c.audit.Record(ctx, nil, auditEvent{
					Action: "mcp_shell_reboot",
					Actor:  "key:" + key.Name,
					Target: nname,
					Detail: summary,
				})
				return map[string]any{"node_id": nid, "node_name": nname, "result": res}, nil
			},
		},
		mcp.Tool{
			Name:        "shell_exec",
			Description: "高危：在节点本地显式启用 allow_shell_exec=true 时执行 Shell 命令（超时与输出截断保护），全程落盘脱敏审计至 ops_history",
			Scope:       apikey.ScopeShellExec,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":          map[string]any{"type": "number", "description": "节点 ID"},
				"name":             map[string]any{"type": "string", "description": "节点名称"},
				"cmd":              map[string]any{"type": "string", "description": "待执行的 Shell 命令"},
				"cwd":              map[string]any{"type": "string", "description": "可选：绝对路径工作目录"},
				"timeout_sec":      map[string]any{"type": "number", "description": "超时秒数（默认 30，上限 300）"},
				"max_output_bytes": map[string]any{"type": "number", "description": "输出截断字节上限（默认 65536）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				if c.agentHub == nil {
					return nil, errors.New("agent hub unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				cmdStr := mcpStrArg(args, "cmd", "")
				if strings.TrimSpace(cmdStr) == "" {
					return nil, errors.New("cmd is required")
				}
				res, err := c.agentHub.RequestShellExec(ctx, nid, agent.ShellExecRequest{
					Cmd:            cmdStr,
					Cwd:            mcpStrArg(args, "cwd", ""),
					TimeoutSec:     int(mcpInt64Arg(args, "timeout_sec", 30)),
					MaxOutputBytes: int(mcpInt64Arg(args, "max_output_bytes", 65536)),
				})
				if err != nil {
					return nil, err
				}
				cmdPreview := cmdStr
				if len(cmdPreview) > 160 {
					cmdPreview = cmdPreview[:160] + "..."
				}
				summary := fmt.Sprintf("shell_exec exit=%d dur=%dms cmd=%s", res.ExitCode, res.DurationMS, cmdPreview)
				if ms := c.agents.Metrics(); ms != nil {
					_, _ = ms.RecordOpsEvent(ctx, metrics.OpsEvent{
						NodeID:     nid,
						TS:         time.Now().UTC().Unix(),
						ActorKey:   key.Name,
						Action:     "shell_exec",
						Target:     cmdPreview,
						OK:         res.OK,
						ExitCode:   res.ExitCode,
						DurationMS: res.DurationMS,
						Summary:    summary,
						Detail: map[string]any{
							"execution_mode": res.ExecutionMode,
							"truncated":      res.Truncated,
							"error":          res.Error,
						},
					})
				}
				_ = c.audit.Record(ctx, nil, auditEvent{
					Action: "mcp_shell_exec",
					Actor:  "key:" + key.Name,
					Target: nname,
					Detail: summary,
				})
				return map[string]any{"node_id": nid, "node_name": nname, "result": res}, nil
			},
		},
		mcp.Tool{
			Name:        "ops_history",
			Description: "按节点和时间窗口查询 90 天内所有 pkg_upgrade / shell_exec / shell_reboot 变更执行记录（支持按 action 过滤）",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：节点 ID"},
				"name":    map[string]any{"type": "string", "description": "可选：节点名称"},
				"action":  map[string]any{"type": "string", "description": "可选：pkg_upgrade / shell_exec / shell_reboot"},
				"range":   map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d（默认 7d）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"limit":   map[string]any{"type": "number", "description": "返回条数上限（默认 100）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				var nid int64
				if _, hasID := args["node_id"]; hasID || mcpStrArg(args, "name", "") != "" {
					id, _, err := c.resolveNodeID(ctx, args)
					if err != nil {
						return nil, err
					}
					nid = id
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "7d"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 7*86400)
				items, err := ms.QueryOpsEvents(ctx, nid, fromTS, toTS, mcpStrArg(args, "action", ""), int(mcpInt64Arg(args, "limit", 100)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "auth_audit_series",
			Description: "查询节点 90 天内 SSH 失败/成功与 sudo 提权的分钟级聚合统计序列（含 Top 来源 IP 与脱敏用户名）",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id":  map[string]any{"type": "number", "description": "节点 ID"},
				"name":     map[string]any{"type": "string", "description": "节点名称"},
				"range":    map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d（默认 24h）"},
				"from":     map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":       map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"step_sec": map[string]any{"type": "number", "description": "聚合步长秒（最低 60）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				items, err := ms.QueryAuthMinutely(ctx, nid, fromTS, toTS, mcpInt64Arg(args, "step_sec", 60))
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nid, "node_name": nname, "from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "drift_history",
			Description: "查询节点 90 天内监听端口（port）、关键服务状态（service）与敏感配置文件 SHA-256 哈希（file_hash）变更记录（仅记录 diff）",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：节点 ID"},
				"name":    map[string]any{"type": "string", "description": "可选：节点名称"},
				"kind":    map[string]any{"type": "string", "description": "可选：port / service / file_hash"},
				"range":   map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d（默认 7d）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"limit":   map[string]any{"type": "number", "description": "返回上限（默认 200）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				var nid int64
				if _, hasID := args["node_id"]; hasID || mcpStrArg(args, "name", "") != "" {
					id, _, err := c.resolveNodeID(ctx, args)
					if err != nil {
						return nil, err
					}
					nid = id
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "7d"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 7*86400)
				items, err := ms.QueryDriftEvents(ctx, nid, fromTS, toTS, mcpStrArg(args, "kind", ""), int(mcpInt64Arg(args, "limit", 200)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "kernel_events_history",
			Description: "查询节点 90 天内内核异常事件（oom_kill / conntrack_full / io_error / fs_ro / segfault / link_state）",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：节点 ID"},
				"name":    map[string]any{"type": "string", "description": "可选：节点名称"},
				"kind":    map[string]any{"type": "string", "description": "可选：事件类型"},
				"range":   map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d（默认 7d）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"limit":   map[string]any{"type": "number", "description": "返回上限（默认 200）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				var nid int64
				if _, hasID := args["node_id"]; hasID || mcpStrArg(args, "name", "") != "" {
					id, _, err := c.resolveNodeID(ctx, args)
					if err != nil {
						return nil, err
					}
					nid = id
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "7d"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 7*86400)
				items, err := ms.QueryKernelEvents(ctx, nid, fromTS, toTS, mcpStrArg(args, "kind", ""), int(mcpInt64Arg(args, "limit", 200)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "pkg_inventory_history",
			Description: "查询节点 90 天内关键软件包（openssh/openssl/kernel/glibc/sudo/curl/systemd）版本快照历史，用于 CVE 暴露窗口回溯",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "可选：节点 ID"},
				"name":    map[string]any{"type": "string", "description": "可选：节点名称"},
				"range":   map[string]any{"type": "string", "description": "7d / 30d / 90d（默认 30d）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"limit":   map[string]any{"type": "number", "description": "返回上限（默认 50）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				var nid int64
				if _, hasID := args["node_id"]; hasID || mcpStrArg(args, "name", "") != "" {
					id, _, err := c.resolveNodeID(ctx, args)
					if err != nil {
						return nil, err
					}
					nid = id
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "30d"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 30*86400)
				items, err := ms.QueryPkgInventory(ctx, nid, fromTS, toTS, int(mcpInt64Arg(args, "limit", 50)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
		mcp.Tool{
			Name:        "node_audit_timeline",
			Description: "一键聚合节点 90 天内变更执行（ops）、SSH/sudo 认证（auth）、端口/服务/配置哈希漂移（drift）、内核事件（kernel）与资源异常（anomaly）到同一条分钟级时间轴",
			Scope:       apikey.ScopeOpsRead,
			Group:       "node_ops",
			GroupLabel:  "节点运维与审计",
			InputSchema: mcpObjSchema(map[string]any{
				"node_id": map[string]any{"type": "number", "description": "节点 ID"},
				"name":    map[string]any{"type": "string", "description": "节点名称"},
				"range":   map[string]any{"type": "string", "description": "1h / 24h / 7d / 30d / 90d（默认 24h）"},
				"from":    map[string]any{"type": "number", "description": "起始 Unix 秒"},
				"to":      map[string]any{"type": "number", "description": "结束 Unix 秒"},
				"limit":   map[string]any{"type": "number", "description": "返回上限（默认 200）"},
			}),
			Call: func(ctx context.Context, _ apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				nid, nname, err := c.resolveNodeID(ctx, args)
				if err != nil {
					return nil, err
				}
				fromTS, toTS := parseRangeWindow(mcpStrArg(args, "range", "24h"), mcpInt64Arg(args, "from", 0), mcpInt64Arg(args, "to", 0), 86400)
				items, err := ms.QueryAuditTimeline(ctx, nid, fromTS, toTS, int(mcpInt64Arg(args, "limit", 200)))
				if err != nil {
					return nil, err
				}
				return map[string]any{"node_id": nid, "node_name": nname, "from": fromTS, "to": toTS, "count": len(items), "items": items}, nil
			},
		},
	)
}
