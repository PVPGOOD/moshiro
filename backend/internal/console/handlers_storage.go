package console

import (
	"context"
	"net/http"
	"time"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/migrate"
)

func (c *Console) getStorageOverview(r *http.Request) (httpx.Result, error) {
	return httpx.OK(c.buildStorageOverview(r.Context())), nil
}

func (c *Console) inspectStorageMigration(r *http.Request) (httpx.Result, error) {
	rep, err := migrate.Inspect(r.Context(), c.migrateConfig())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(rep), nil
}

func (c *Console) compactStorage(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		FullVacuum bool `json:"full_vacuum"`
	}
	_ = httpx.DecodeJSON(r, &body, 512)
	ctx := r.Context()
	out := map[string]any{"full_vacuum": body.FullVacuum}
	if ms := c.agents.Metrics(); ms != nil {
		res, err := ms.Compact(ctx, body.FullVacuum)
		if err != nil {
			return httpx.Result{}, err
		}
		out["metrics"] = res
	}
	if c.traffic != nil {
		_ = c.traffic.Compact(ctx, body.FullVacuum)
		out["traffic"] = "compacted"
	}
	if body.FullVacuum {
		_, _ = c.db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL; VACUUM;`)
	} else {
		_, _ = c.db.ExecContext(ctx, `PRAGMA incremental_vacuum(512);`)
	}
	_, _ = c.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	out["moshiro"] = "compacted"
	_ = c.audit.Record(ctx, nil, auditEvent{
		Action: "storage_compacted",
		Actor:  actor.Username,
		Target: "all_dbs",
		Detail: map[bool]string{true: "full_vacuum", false: "incremental"}[body.FullVacuum],
	})
	return httpx.OK(out), nil
}

func (c *Console) pruneStorage(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		DryRun               bool `json:"dry_run"`
		ProbeDetailDays      int  `json:"probe_detail_days"`
		RTTSamplesDays       int  `json:"rtt_samples_days"`
		TrafficRetentionDays int  `json:"traffic_retention_days"`
	}
	_ = httpx.DecodeJSON(r, &body, 1024)
	ctx := r.Context()
	ms := c.agents.Metrics()
	pol := metrics.DefaultStoragePolicy()
	if ms != nil {
		pol = ms.GetStoragePolicy(ctx)
	}
	probeDays := body.ProbeDetailDays
	if probeDays <= 0 {
		probeDays = pol.ProbeDetailDays
	}
	sampleDays := body.RTTSamplesDays
	if sampleDays <= 0 {
		sampleDays = pol.RTTSamplesDays
	}
	trafficDays := body.TrafficRetentionDays
	if trafficDays <= 0 {
		trafficDays = pol.TrafficRetentionDays
	}
	mainRes, err := c.agents.PruneLegacyResults(ctx, probeDays, sampleDays, probeDays, body.DryRun)
	if err != nil {
		return httpx.Result{}, err
	}
	var trafficRows int64
	if c.traffic != nil {
		trafficRows, _ = c.traffic.PruneDays(ctx, trafficDays, body.DryRun)
	}
	var procHot, procChunks int64
	if ms != nil {
		procCut := time.Now().UTC().AddDate(0, 0, -pol.ProcRetentionDays).Unix()
		procHot, procChunks, _ = ms.PruneProcHistory(ctx, 0, procCut, body.DryRun)
		if !body.DryRun {
			ms.Prune(context.Background(), time.Now().UTC())
		}
	}
	if !body.DryRun {
		_ = c.audit.Record(ctx, nil, auditEvent{
			Action: "storage_pruned",
			Actor:  actor.Username,
			Target: "storage",
		})
	}
	return httpx.OK(map[string]any{
		"dry_run":       body.DryRun,
		"moshiro":       mainRes,
		"traffic_rows":  trafficRows,
		"proc_hot_rows": procHot,
		"proc_chunks":   procChunks,
	}), nil
}

func (c *Console) refreshASNCache(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		Source string `json:"source"`
	}
	_ = httpx.DecodeJSON(r, &body, 512)
	src := body.Source
	if src == "" {
		src = "all"
	}
	db := c.agentHub.ASNDB()
	if db == nil {
		return httpx.Result{}, httpx.NewError(http.StatusServiceUnavailable, "asn_db_unavailable")
	}
	res, rerr := db.RefreshSource(r.Context(), src)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "asn_cache_refreshed",
		Actor:  actor.Username,
		Target: src,
	})
	out := map[string]any{"source": src, "results": res}
	if rerr != nil {
		out["error"] = rerr.Error()
	}
	return httpx.OK(out), nil
}

func (c *Console) deleteStorageFile(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		Path   string `json:"path"`
		DryRun bool   `json:"dry_run"`
	}
	if err := httpx.DecodeJSON(r, &body, 1024); err != nil {
		return httpx.Result{}, err
	}
	entry, derr := c.deleteDataFile(r.Context(), body.Path, body.DryRun)
	if derr != nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, derr.Error())
	}
	if !body.DryRun {
		_ = c.audit.Record(r.Context(), nil, auditEvent{
			Action: "storage_file_deleted",
			Actor:  actor.Username,
			Target: entry.Path,
			Detail: entry.ManagedLabel,
		})
	}
	return httpx.OK(map[string]any{"dry_run": body.DryRun, "file": entry}), nil
}

func (c *Console) cleanStorageLegacy(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var body struct {
		DryRun bool `json:"dry_run"`
	}
	_ = httpx.DecodeJSON(r, &body, 512)
	removed, totalBytes, derr := c.cleanLegacyFiles(r.Context(), body.DryRun)
	if derr != nil {
		return httpx.Result{}, derr
	}
	if !body.DryRun {
		_ = c.audit.Record(r.Context(), nil, auditEvent{
			Action: "storage_legacy_cleaned",
			Actor:  actor.Username,
			Target: "legacy_files",
		})
	}
	return httpx.OK(map[string]any{
		"dry_run":     body.DryRun,
		"count":       len(removed),
		"total_bytes": totalBytes,
		"files":       removed,
	}), nil
}
