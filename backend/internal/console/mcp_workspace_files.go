package console

import (
	"context"
	"errors"

	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/asn"
	"moshiro/backend/internal/mcp"
)

func (c *Console) registerMCPWorkspaceFileTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "asn_cache_list",
			Description: "列出全部托管 IP/ASN 缓存源（是否存在、磁盘大小、更新时间）",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(_ context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				if db := c.agentHub.ASNDB(); db != nil {
					return db.ListSources(), nil
				}
				return asn.ManagedSourceFiles(), nil
			},
		},
		mcp.Tool{
			Name:        "asn_cache_refresh",
			Description: "重新下载指定或全部托管 IP/ASN 缓存源（source=all 或 ip2asn/bgp_asns/ripe_ipmap/dbip/geolite_city/geolite_asn/merged_ip）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"source": map[string]any{"type": "string", "description": "all 或单个 source code"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				db := c.agentHub.ASNDB()
				if db == nil {
					return nil, errors.New("asn database unavailable")
				}
				src := mcpStrArg(args, "source", "all")
				res, err := db.RefreshSource(ctx, src)
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_asn_cache_refresh", Actor: "key:" + key.Name, Target: src})
				if err != nil {
					return map[string]any{"results": res, "error": err.Error()}, nil
				}
				return map[string]any{"results": res}, nil
			},
		},
		mcp.Tool{
			Name:        "storage_files_list",
			Description: "列出 data/ 工作目录全部文件（标注 managed托管中 / legacy遗留 / unmanaged未托管、类别与可删除标记）",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"managed_state": map[string]any{"type": "string", "description": "all / managed / legacy / unmanaged"},
			}),
			Call: func(_ context.Context, _ apikey.Key, args map[string]any) (any, error) {
				files, totalBytes, _ := c.scanDataFiles(mcpStrArg(args, "managed_state", "all"))
				return map[string]any{"total_bytes": totalBytes, "count": len(files), "items": files}, nil
			},
		},
		mcp.Tool{
			Name:        "storage_file_delete",
			Description: "安全删除 data/ 下的可删除文件（IP/ASN 缓存、更新缓存、备份、遗留或未托管文件；禁止删除活跃数据库）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"path":    map[string]any{"type": "string", "description": "相对 data/ 的文件路径"},
				"dry_run": map[string]any{"type": "boolean", "description": "true 仅预检"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				rel := mcpStrArg(args, "path", "")
				dryRun := mcpBoolArg(args, "dry_run", false)
				entry, err := c.deleteDataFile(ctx, rel, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_storage_file_deleted", Actor: "key:" + key.Name, Target: entry.Path, Detail: entry.ManagedLabel})
				}
				return map[string]any{"dry_run": dryRun, "file": entry}, nil
			},
		},
		mcp.Tool{
			Name:        "storage_legacy_clean",
			Description: "一键查找并删除 data/ 下的全部遗留/残留文件（如旧 ip2region、中断的 web-staging、.tmp/.part/.failed 与未托管旧缓存；支持 dry_run）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"dry_run": map[string]any{"type": "boolean", "description": "true 仅预检不删除"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				dryRun := mcpBoolArg(args, "dry_run", false)
				removed, totalBytes, err := c.cleanLegacyFiles(ctx, dryRun)
				if err != nil {
					return nil, err
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_storage_legacy_cleaned", Actor: "key:" + key.Name, Target: "legacy_files"})
				}
				return map[string]any{"dry_run": dryRun, "count": len(removed), "total_bytes": totalBytes, "files": removed}, nil
			},
		},
	)
}
