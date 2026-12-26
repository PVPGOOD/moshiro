package console

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"moshiro/backend/internal/apikey"
	"moshiro/backend/internal/asn"
	"moshiro/backend/internal/mcp"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/migrate"
)

func (c *Console) buildStorageDBReports(ctx context.Context) []metrics.DBStorageReport {
	out := make([]metrics.DBStorageReport, 0, 3)
	out = append(out, metrics.InspectDB(ctx, c.db, "moshiro", c.dbPath))
	if ms := c.agents.Metrics(); ms != nil {
		out = append(out, ms.InspectStorage(ctx))
	}
	if c.traffic != nil {
		out = append(out, metrics.InspectDB(ctx, c.traffic.DB(), "traffic", c.traffic.Path()))
	}
	return out
}

func (c *Console) buildStorageOverview(ctx context.Context) map[string]any {
	dataDir := filepath.Dir(c.dbPath)
	if dataDir == "" {
		dataDir = "data"
	}
	files, totalBytes, byCategory := c.scanDataFiles("all")
	var legacyCount int
	var legacyBytes int64
	for _, f := range files {
		if f.ManagedState == ManagedStateLegacy {
			legacyCount++
			legacyBytes += f.Bytes
		}
	}
	displayFiles := files
	if len(displayFiles) > 50 {
		displayFiles = displayFiles[:50]
	}
	categories := make([]storageCategoryEntry, 0, len(byCategory))
	for code, sz := range byCategory {
		pct := 0.0
		if totalBytes > 0 {
			pct = float64(int64(float64(sz)*10000/float64(totalBytes)+0.5)) / 100
		}
		categories = append(categories, storageCategoryEntry{
			Code:    code,
			Label:   storageCategoryLabel(code),
			Bytes:   sz,
			Percent: pct,
		})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Bytes > categories[j].Bytes })
	diskTotal, diskFree := diskSpaceForPath(dataDir)
	pol := metrics.DefaultStoragePolicy()
	if ms := c.agents.Metrics(); ms != nil {
		pol = ms.GetStoragePolicy(ctx)
	}
	asnSources := asn.ManagedSourceFiles()
	if db := c.agentHub.ASNDB(); db != nil {
		asnSources = db.ListSources()
	}
	return map[string]any{
		"data_dir":          dataDir,
		"total_bytes":       totalBytes,
		"disk_total_bytes":  diskTotal,
		"disk_free_bytes":   diskFree,
		"by_category_bytes": byCategory,
		"categories":        categories,
		"largest_files":     displayFiles,
		"legacy_count":      legacyCount,
		"legacy_bytes":      legacyBytes,
		"asn_sources":       asnSources,
		"policy":            pol,
		"databases":         c.buildStorageDBReports(ctx),
	}
}

func (c *Console) migrateConfig() migrate.Config {
	metricsPath := ""
	if ms := c.agents.Metrics(); ms != nil {
		metricsPath = ms.Path()
	}
	trafficPath := ""
	if c.traffic != nil {
		trafficPath = c.traffic.Path()
	}
	pol := metrics.DefaultStoragePolicy()
	if ms := c.agents.Metrics(); ms != nil {
		pol = ms.GetStoragePolicy(context.Background())
	}
	return migrate.Config{
		DBPath:          c.dbPath,
		TrafficDBPath:   trafficPath,
		MetricsDBPath:   metricsPath,
		ProbeDetailDays: pol.ProbeDetailDays,
		RTTSamplesDays:  pol.RTTSamplesDays,
		DiagDetailDays:  pol.ProbeDetailDays,
	}
}

func (c *Console) registerMCPStorageTools(srv *mcp.Server) {
	srv.Register(
		mcp.Tool{
			Name:        "storage_overview",
			Description: "查看 Backend data/ 目录磁盘总落地体积、分区剩余空间、按类别占比（db/wal/shm/backup/asn_cache/log）、Top 大文件与当前保留策略",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.buildStorageOverview(ctx), nil
			},
		},
		mcp.Tool{
			Name:        "storage_breakdown",
			Description: "查看 moshiro.db / metrics.db / traffic.db 每个数据库的物理体积、WAL、空闲可回收页及每张表的行数和字节明细",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return c.buildStorageDBReports(ctx), nil
			},
		},
		mcp.Tool{
			Name:        "storage_policy_get",
			Description: "读取当前存储保留周期、压缩编码（zlib/raw）、WAL 上限与磁盘告警阈值策略",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return metrics.DefaultStoragePolicy(), nil
				}
				return ms.GetStoragePolicy(ctx), nil
			},
		},
		mcp.Tool{
			Name:        "storage_policy_set",
			Description: "更新存储保留策略、WAL 大小上限与压缩配置（立即生效）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"raw_retention_min":      map[string]any{"type": "number", "description": "原始 1s 数据保留分钟（15-1440）"},
				"minutely_hot_hours":     map[string]any{"type": "number", "description": "分钟热表保留小时（6-168，超过后自动封块压缩）"},
				"metrics_retention_days": map[string]any{"type": "number", "description": "指标与分钟压缩块保留天数（7-365）"},
				"proc_retention_days":    map[string]any{"type": "number", "description": "进程快照保留天数（7-365）"},
				"probe_detail_days":      map[string]any{"type": "number", "description": "探测/诊断明细保留天数（1-365）"},
				"rtt_samples_days":       map[string]any{"type": "number", "description": "原始 RTT 样本数组保留天数（0-90）"},
				"traffic_retention_days": map[string]any{"type": "number", "description": "HTTP 流量日志保留天数（1-365）"},
				"codec":                  map[string]any{"type": "string", "description": "zlib / raw"},
				"journal_size_limit_mb":  map[string]any{"type": "number", "description": "WAL 上限 MB（1-64）"},
				"disk_warn_percent":      map[string]any{"type": "number", "description": "磁盘告警百分比（50-99）"},
				"max_data_dir_mb":        map[string]any{"type": "number", "description": "data 目录软配额 MB（0 不限）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				if ms == nil {
					return nil, errors.New("metrics store unavailable")
				}
				pol := ms.GetStoragePolicy(ctx)
				if v, ok := args["raw_retention_min"].(float64); ok {
					pol.RawRetentionMin = int(v)
				}
				if v, ok := args["minutely_hot_hours"].(float64); ok {
					pol.MinutelyHotHours = int(v)
				}
				if v, ok := args["metrics_retention_days"].(float64); ok {
					pol.MetricsRetentionDays = int(v)
				}
				if v, ok := args["proc_retention_days"].(float64); ok {
					pol.ProcRetentionDays = int(v)
				}
				if v, ok := args["probe_detail_days"].(float64); ok {
					pol.ProbeDetailDays = int(v)
				}
				if v, ok := args["rtt_samples_days"].(float64); ok {
					pol.RTTSamplesDays = int(v)
				}
				if v, ok := args["traffic_retention_days"].(float64); ok {
					pol.TrafficRetentionDays = int(v)
				}
				if v, ok := args["codec"].(string); ok {
					pol.Codec = strings.TrimSpace(v)
				}
				if v, ok := args["journal_size_limit_mb"].(float64); ok {
					pol.JournalSizeLimitMB = int(v)
				}
				if v, ok := args["disk_warn_percent"].(float64); ok {
					pol.DiskWarnPercent = int(v)
				}
				if v, ok := args["max_data_dir_mb"].(float64); ok {
					pol.MaxDataDirMB = int64(v)
				}
				saved, err := ms.SetStoragePolicy(ctx, pol)
				if err != nil {
					return nil, err
				}
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_storage_policy_set", Actor: "key:" + key.Name, Target: "storage_policy", Detail: saved.Codec})
				return saved, nil
			},
		},
		mcp.Tool{
			Name:        "storage_prune",
			Description: "按当前策略或指定天数清理超期探测明细、RTT 样本、HTTP 日志及过期遥测/进程块（支持 dry_run 预览）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"dry_run":                map[string]any{"type": "boolean", "description": "true 仅统计可清理行数"},
				"probe_detail_days":      map[string]any{"type": "number", "description": "可选：覆盖探测明细保留天数"},
				"rtt_samples_days":       map[string]any{"type": "number", "description": "可选：覆盖 RTT 样本保留天数"},
				"traffic_retention_days": map[string]any{"type": "number", "description": "可选：覆盖 HTTP 流量保留天数"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				ms := c.agents.Metrics()
				pol := metrics.DefaultStoragePolicy()
				if ms != nil {
					pol = ms.GetStoragePolicy(ctx)
				}
				probeDays := int(mcpInt64Arg(args, "probe_detail_days", int64(pol.ProbeDetailDays)))
				sampleDays := int(mcpInt64Arg(args, "rtt_samples_days", int64(pol.RTTSamplesDays)))
				trafficDays := int(mcpInt64Arg(args, "traffic_retention_days", int64(pol.TrafficRetentionDays)))
				dryRun := mcpBoolArg(args, "dry_run", false)

				mainRes, err := c.agents.PruneLegacyResults(ctx, probeDays, sampleDays, probeDays, dryRun)
				if err != nil {
					return nil, err
				}
				var trafficRows int64
				if c.traffic != nil {
					trafficRows, _ = c.traffic.PruneDays(ctx, trafficDays, dryRun)
				}
				var procHot, procChunks int64
				if ms != nil {
					procCut := time.Now().UTC().AddDate(0, 0, -pol.ProcRetentionDays).Unix()
					procHot, procChunks, _ = ms.PruneProcHistory(ctx, 0, procCut, dryRun)
					if !dryRun {
						ms.Prune(ctx, time.Now().UTC())
					}
				}
				if !dryRun {
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_storage_pruned", Actor: "key:" + key.Name, Target: "storage"})
				}
				return map[string]any{"dry_run": dryRun, "moshiro": mainRes, "traffic_rows": trafficRows, "proc_hot_rows": procHot, "proc_chunks": procChunks}, nil
			},
		},
		mcp.Tool{
			Name:        "storage_compact",
			Description: "封块压缩冷分钟数据、回收空闲页（incremental_vacuum 或 full VACUUM）并截断 WAL 文件",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"full_vacuum": map[string]any{"type": "boolean", "description": "是否执行全量 VACUUM（默认 false 执行增量回收）"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				full := mcpBoolArg(args, "full_vacuum", false)
				out := map[string]any{"full_vacuum": full}
				if ms := c.agents.Metrics(); ms != nil {
					res, err := ms.Compact(ctx, full)
					if err != nil {
						return nil, err
					}
					out["metrics"] = res
				}
				if c.traffic != nil {
					_ = c.traffic.Compact(ctx, full)
					out["traffic"] = "compacted"
				}
				if full {
					_, _ = c.db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL; VACUUM;`)
				} else {
					_, _ = c.db.ExecContext(ctx, `PRAGMA incremental_vacuum(512);`)
				}
				_, _ = c.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
				out["moshiro"] = "compacted"
				_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_storage_compacted", Actor: "key:" + key.Name, Target: "all_dbs"})
				return out, nil
			},
		},
		mcp.Tool{
			Name:        "migrate_inspect",
			Description: "遗留数据库与配置一键迁移预检（Dry-Run）：检查缺失列/表、auto_vacuum、WAL 膨胀、可封块历史分钟数据与超期明细",
			Scope:       apikey.ScopeStorageRead,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{}),
			Call: func(ctx context.Context, _ apikey.Key, _ map[string]any) (any, error) {
				return migrate.Inspect(ctx, c.migrateConfig())
			},
		},
		mcp.Tool{
			Name:        "migrate_run",
			Description: "执行幂等遗留一键迁移（默认自动 WAL 安全备份，支持 dry_run / allow_vacuum / prune_legacy）",
			Scope:       apikey.ScopeStorageWrite,
			Group:       "storage",
			GroupLabel:  "存储与迁移",
			InputSchema: mcpObjSchema(map[string]any{
				"dry_run":      map[string]any{"type": "boolean", "description": "true 仅预演不写盘"},
				"backup":       map[string]any{"type": "boolean", "description": "默认 true：变更前自动 VACUUM INTO 备份"},
				"allow_vacuum": map[string]any{"type": "boolean", "description": "默认 false：是否允许转换 auto_vacuum 并执行全量 VACUUM"},
				"prune_legacy": map[string]any{"type": "boolean", "description": "默认 false：是否同时清理超期探针/诊断明细"},
			}),
			Call: func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) {
				cfg := c.migrateConfig()
				cfg.DryRun = mcpBoolArg(args, "dry_run", false)
				cfg.Backup = mcpBoolArg(args, "backup", true)
				cfg.AllowVacuum = mcpBoolArg(args, "allow_vacuum", false)
				cfg.PruneLegacy = mcpBoolArg(args, "prune_legacy", false)
				rep, err := migrate.Run(ctx, cfg)
				if !cfg.DryRun {
					status := "ok"
					if err != nil {
						status = "error"
					}
					_ = c.audit.Record(ctx, nil, auditEvent{Action: "mcp_migrate_run", Actor: "key:" + key.Name, Target: "all_dbs", Detail: status})
				}
				return rep, err
			},
		},
	)
	c.registerMCPWorkspaceFileTools(srv)
}
