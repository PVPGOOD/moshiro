package migrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"moshiro/backend/internal/metrics"
)

type recorder func(id, target, detail string)

func stepAgentCollectColumns(ctx context.Context, mainDB *sql.DB, cfg Config, record recorder) []StepResult {
	if mainDB == nil || !tableExists(ctx, mainDB, "agent_nodes") {
		return nil
	}
	var out []StepResult
	cols := []struct {
		name string
		ddl  string
	}{
		{"cpu_freq_enabled", `ALTER TABLE agent_nodes ADD COLUMN cpu_freq_enabled INTEGER NOT NULL DEFAULT 1`},
		{"proc_sample_sec", `ALTER TABLE agent_nodes ADD COLUMN proc_sample_sec INTEGER NOT NULL DEFAULT 60`},
		{"proc_top_k", `ALTER TABLE agent_nodes ADD COLUMN proc_top_k INTEGER NOT NULL DEFAULT 10`},
	}
	var missing []string
	for _, c := range cols {
		if !columnExists(ctx, mainDB, "agent_nodes", c.name) {
			missing = append(missing, c.name)
		}
	}
	if len(missing) > 0 {
		sr := StepResult{
			ID:          "moshiro_agent_collect_columns",
			Target:      "moshiro",
			Description: "补齐 agent_nodes 的 CPU 频率与 Top-K 进程采样配置列",
			Detail:      "missing: " + strings.Join(missing, ", "),
		}
		if cfg.DryRun {
			sr.Status = "planned"
		} else {
			var stepErr error
			for _, c := range cols {
				if !columnExists(ctx, mainDB, "agent_nodes", c.name) {
					if _, err := mainDB.ExecContext(ctx, c.ddl); err != nil {
						stepErr = err
						break
					}
				}
			}
			if stepErr != nil {
				sr.Status = "error"
				sr.Detail = stepErr.Error()
			} else {
				sr.Status = "applied"
				record(sr.ID, sr.Target, sr.Detail)
			}
		}
		out = append(out, sr)
	} else {
		out = append(out, StepResult{
			ID:          "moshiro_agent_collect_columns",
			Target:      "moshiro",
			Description: "补齐 agent_nodes 的 CPU 频率与 Top-K 进程采样配置列",
			Status:      "skipped",
			Detail:      "already up to date",
		})
	}

	var badCount int64
	_ = mainDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM agent_nodes
		WHERE telemetry_sample_sec < 1 OR telemetry_report_sec < 1 OR light_report_sec < 1
		   OR proc_top_k < 0 OR proc_sample_sec < 0
	`).Scan(&badCount)
	if badCount > 0 {
		sr := StepResult{
			ID:          "config_backfill_agent_defaults",
			Target:      "config",
			Description: "回填历史节点的默认采样周期与 Top-K 阈值",
			Detail:      fmt.Sprintf("%d node(s) need normalization", badCount),
		}
		if cfg.DryRun {
			sr.Status = "planned"
		} else {
			_, err := mainDB.ExecContext(ctx, `
				UPDATE agent_nodes SET
					telemetry_sample_sec = CASE WHEN telemetry_sample_sec < 1 THEN 1 ELSE telemetry_sample_sec END,
					telemetry_report_sec = CASE WHEN telemetry_report_sec < 1 THEN 3 ELSE telemetry_report_sec END,
					light_report_sec = CASE WHEN light_report_sec < 1 THEN 3 ELSE light_report_sec END,
					proc_sample_sec = CASE WHEN proc_sample_sec < 0 THEN 60 ELSE proc_sample_sec END,
					proc_top_k = CASE WHEN proc_top_k < 0 THEN 10 ELSE proc_top_k END
			`)
			if err != nil {
				sr.Status = "error"
				sr.Detail = err.Error()
			} else {
				sr.Status = "applied"
				record(sr.ID, sr.Target, sr.Detail)
			}
		}
		out = append(out, sr)
	}
	return out
}

func stepPruneLegacyResults(ctx context.Context, mainDB *sql.DB, now time.Time, cfg Config, record recorder) []StepResult {
	if mainDB == nil || !tableExists(ctx, mainDB, "agent_probe_results") {
		return nil
	}
	probeCut := now.AddDate(0, 0, -cfg.ProbeDetailDays).Format(time.RFC3339)
	sampleCut := now.AddDate(0, 0, -cfg.RTTSamplesDays).Format(time.RFC3339)
	diagCut := now.AddDate(0, 0, -cfg.DiagDetailDays).Format(time.RFC3339)

	var oldProbes, oldSamples, oldDiags int64
	_ = mainDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_probe_results WHERE created_at < ?`, probeCut).Scan(&oldProbes)
	_ = mainDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_probe_results WHERE created_at < ? AND rtt_samples_json <> '[]' AND rtt_samples_json <> ''`, sampleCut).Scan(&oldSamples)
	if tableExists(ctx, mainDB, "agent_diag_results") {
		_ = mainDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_diag_results WHERE created_at < ?`, diagCut).Scan(&oldDiags)
	}
	if oldProbes == 0 && oldSamples == 0 && oldDiags == 0 {
		return nil
	}
	sr := StepResult{
		ID:          "moshiro_prune_legacy_results",
		Target:      "moshiro",
		Description: fmt.Sprintf("清理超期明细（探针>%dd、RTT样本>%dd、诊断>%dd）", cfg.ProbeDetailDays, cfg.RTTSamplesDays, cfg.DiagDetailDays),
		Detail:      fmt.Sprintf("probe_rows=%d, rtt_samples=%d, diag_rows=%d", oldProbes, oldSamples, oldDiags),
	}
	if cfg.DryRun || !cfg.PruneLegacy {
		sr.Status = "planned"
		if !cfg.DryRun && !cfg.PruneLegacy {
			sr.Status = "skipped"
			sr.Detail += " (pass prune_legacy=true to execute)"
		}
		return []StepResult{sr}
	}
	_, _ = mainDB.ExecContext(ctx, `UPDATE agent_probe_results SET rtt_samples_json = '[]' WHERE created_at < ? AND rtt_samples_json <> '[]' AND rtt_samples_json <> ''`, sampleCut)
	_, _ = mainDB.ExecContext(ctx, `DELETE FROM agent_probe_results WHERE created_at < ?`, probeCut)
	if tableExists(ctx, mainDB, "agent_diag_results") {
		_, _ = mainDB.ExecContext(ctx, `DELETE FROM agent_diag_results WHERE created_at < ?`, diagCut)
	}
	sr.Status = "applied"
	record(sr.ID, sr.Target, sr.Detail)
	return []StepResult{sr}
}

func stepTrafficReqBytes(ctx context.Context, cfg Config, record recorder) []StepResult {
	if !fileExists(cfg.TrafficDBPath) {
		return nil
	}
	var tdb *sql.DB
	var err error
	if cfg.DryRun {
		tdb, err = openSQLiteReadOnly(cfg.TrafficDBPath)
	} else {
		tdb, err = openSQLite(cfg.TrafficDBPath)
	}
	if err != nil {
		return nil
	}
	defer tdb.Close()
	if !tableExists(ctx, tdb, "traffic_events") || columnExists(ctx, tdb, "traffic_events", "req_bytes") {
		return nil
	}
	sr := StepResult{
		ID:          "traffic_req_bytes_column",
		Target:      "traffic",
		Description: "为 traffic_events 新增请求体字节列 req_bytes",
		Detail:      "missing column req_bytes",
	}
	if cfg.DryRun {
		sr.Status = "planned"
	} else if _, err := tdb.ExecContext(ctx, `ALTER TABLE traffic_events ADD COLUMN req_bytes INTEGER NOT NULL DEFAULT 0`); err != nil {
		sr.Status = "error"
		sr.Detail = err.Error()
	} else {
		sr.Status = "applied"
		record(sr.ID, sr.Target, sr.Detail)
	}
	return []StepResult{sr}
}

func stepMetricsSchemaAndSeal(ctx context.Context, now time.Time, cfg Config, record recorder) []StepResult {
	if !fileExists(cfg.MetricsDBPath) {
		return nil
	}
	if cfg.DryRun {
		mdb, err := openSQLiteReadOnly(cfg.MetricsDBPath)
		if err != nil {
			return nil
		}
		defer mdb.Close()
		var out []StepResult
		var missingCols []string
		for _, tc := range [][2]string{
			{"node_telemetry_raw", "cpu_freq"},
			{"node_telemetry_minutely", "cpu_freq_sum"},
			{"node_telemetry_hourly", "cpu_freq_sum"},
		} {
			if tableExists(ctx, mdb, tc[0]) && !columnExists(ctx, mdb, tc[0], tc[1]) {
				missingCols = append(missingCols, tc[0]+"."+tc[1])
			}
		}
		var missingTbls []string
		for _, tbl := range []string{"telemetry_minutely_chunks", "proc_snapshot_hot", "proc_snapshot_chunks", "node_traffic_minutely", "storage_policy", "traffic_quota"} {
			if !tableExists(ctx, mdb, tbl) {
				missingTbls = append(missingTbls, tbl)
			}
		}
		if len(missingCols) > 0 || len(missingTbls) > 0 {
			out = append(out, StepResult{
				ID:          "metrics_compact_schema",
				Target:      "metrics",
				Description: "升级 metrics.db 为支持 CPU 频率、压缩块表、进程快照与流量核算表",
				Status:      "planned",
				Detail:      fmt.Sprintf("cols=%v tables=%v", missingCols, missingTbls),
			})
		}
		if tableExists(ctx, mdb, "node_telemetry_minutely") {
			var sealable int64
			_ = mdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_telemetry_minutely WHERE bucket_ts < ?`, now.Unix()-48*metrics.HourSeconds).Scan(&sealable)
			if sealable > 0 {
				out = append(out, StepResult{
					ID:          "metrics_seal_legacy_minutely",
					Target:      "metrics",
					Description: "将 48 小时前的历史分钟级遥测无损封块压缩进 telemetry_minutely_chunks",
					Status:      "planned",
					Detail:      fmt.Sprintf("%d legacy rows ready to seal", sealable),
				})
			}
		}
		return out
	}

	ms, err := metrics.Open(cfg.MetricsDBPath)
	if err != nil {
		return []StepResult{{
			ID:          "metrics_compact_schema",
			Target:      "metrics",
			Description: "升级 metrics.db schema",
			Status:      "error",
			Detail:      err.Error(),
		}}
	}
	defer ms.Close()

	var out []StepResult
	record("metrics_compact_schema", "metrics", "schema ensured")
	out = append(out, StepResult{
		ID:          "metrics_compact_schema",
		Target:      "metrics",
		Description: "升级 metrics.db 为支持 CPU 频率、压缩块表、进程快照与流量核算表",
		Status:      "applied",
	})
	var policyCount int
	_ = ms.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM storage_policy WHERE id = 1`).Scan(&policyCount)
	if policyCount == 0 {
		pol := metrics.DefaultStoragePolicy()
		if raw, merr := json.Marshal(pol); merr == nil {
			_, _ = ms.DB().ExecContext(ctx, `INSERT OR IGNORE INTO storage_policy (id, policy_json, updated_at) VALUES (1, ?, ?)`, string(raw), now.Format(time.RFC3339))
		}
		record("config_backfill_storage_policy", "config", "default storage policy initialized")
		out = append(out, StepResult{
			ID:          "config_backfill_storage_policy",
			Target:      "config",
			Description: "初始化 storage_policy 默认保留与压缩策略",
			Status:      "applied",
		})
	}
	hotCut := now.Unix() - int64(ms.GetStoragePolicy(ctx).MinutelyHotHours)*metrics.HourSeconds
	cw, rs, serr := ms.SealMinutelyTelemetry(ctx, hotCut)
	if serr != nil {
		out = append(out, StepResult{
			ID:          "metrics_seal_legacy_minutely",
			Target:      "metrics",
			Description: "将历史分钟级遥测无损封块压缩进 telemetry_minutely_chunks",
			Status:      "error",
			Detail:      serr.Error(),
		})
	} else if rs > 0 {
		detail := fmt.Sprintf("chunks=%d rows=%d", cw, rs)
		record("metrics_seal_legacy_minutely", "metrics", detail)
		out = append(out, StepResult{
			ID:          "metrics_seal_legacy_minutely",
			Target:      "metrics",
			Description: "将历史分钟级遥测无损封块压缩进 telemetry_minutely_chunks",
			Status:      "applied",
			Detail:      detail,
		})
	}
	return out
}

func stepIncrementalVacuum(ctx context.Context, target, path string, cfg Config, record recorder) *StepResult {
	if !fileExists(path) {
		return nil
	}
	h := inspectHealth(ctx, target, path)
	if h.AutoVacuum == 2 && h.WALBytes <= 4*1024*1024 {
		return nil
	}
	sr := StepResult{
		ID:          target + "_enable_incremental_vacuum",
		Target:      target,
		Description: "开启 auto_vacuum=INCREMENTAL、设置 4MB WAL 上限并回收空闲页",
		NeedsVacuum: h.AutoVacuum != 2,
		Detail:      fmt.Sprintf("auto_vacuum=%d wal=%d free=%d", h.AutoVacuum, h.WALBytes, h.ReclaimableBytes),
	}
	if cfg.DryRun {
		sr.Status = "planned"
		return &sr
	}
	if !cfg.AllowVacuum && h.AutoVacuum != 2 {
		sr.Status = "skipped"
		sr.Detail += " (pass allow_vacuum=true to convert)"
		return &sr
	}
	db, err := openSQLite(path)
	if err != nil {
		sr.Status = "error"
		sr.Detail = err.Error()
		return &sr
	}
	defer db.Close()
	var opErr error
	if _, err := db.ExecContext(ctx, `PRAGMA journal_size_limit = 4194304;`); err != nil {
		opErr = err
	}
	if opErr == nil && h.AutoVacuum != 2 {
		if _, err := db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL; VACUUM;`); err != nil {
			opErr = err
		}
	} else if opErr == nil {
		_, _ = db.ExecContext(ctx, `PRAGMA incremental_vacuum(512);`)
	}
	if opErr == nil {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	if opErr != nil {
		sr.Status = "error"
		sr.Detail = opErr.Error()
	} else {
		sr.Status = "applied"
		record(sr.ID, sr.Target, sr.Detail)
	}
	return &sr
}
