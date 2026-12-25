package console

import (
	"net/http"
	"strconv"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/system"
	"moshiro/internal/buildinfo"
)

func (c *Console) adminHealth(_ *http.Request) (httpx.Result, error) {
	state := c.system.State()
	build := buildinfo.Get()
	webVersion := build.Version
	if c.updater != nil {
		if wv := c.updater.Status().WebVersion; wv != "" {
			webVersion = wv
		}
	}
	return httpx.OK(map[string]any{
		"status":      "ok",
		"state":       state,
		"state_label": system.StateLabel(state),
		"build":       build,
		"web_version": webVersion,
		"runtime":     system.DetectRuntime(),
	}), nil
}

func (c *Console) overview(r *http.Request) (httpx.Result, error) {
	ctx := r.Context()
	users, err := c.members.Counts(ctx)
	if err != nil {
		return httpx.Result{}, err
	}
	events, err := c.audit.Count(ctx)
	if err != nil {
		return httpx.Result{}, err
	}
	sys, err := c.system.Status(ctx)
	if err != nil {
		return httpx.Result{}, err
	}
	latestTag := buildinfo.Get().Version
	if c.updater != nil {
		if st := c.updater.Status(); st.TargetVersion != "" {
			latestTag = st.TargetVersion
		}
	}
	agentOv, err := c.agents.GetAdminOverview(ctx, latestTag)
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(struct {
		memberCounts
		Events int                      `json:"events"`
		System system.Status            `json:"system"`
		Agents agent.AdminAgentOverview `json:"agents"`
	}{users, events, sys, agentOv}), nil
}

func (c *Console) auditEvents(r *http.Request) (httpx.Result, error) {
	var before int64
	if cursor := r.URL.Query().Get("before"); cursor != "" {
		id, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || id < 1 {
			return httpx.Result{}, httpx.ErrBadRequest
		}
		before = id
	}
	events, err := c.audit.List(r.Context(), before)
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(events), nil
}
