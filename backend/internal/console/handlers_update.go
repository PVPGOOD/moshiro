package console

import (
	"errors"
	"net/http"
	"strconv"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/updater"
	"moshiro/internal/update"
)

func (c *Console) updateStatus(_ *http.Request) (httpx.Result, error) {
	return httpx.OK(c.updater.Status()), nil
}

func (c *Console) updateLogs(r *http.Request) (httpx.Result, error) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	return httpx.OK(c.updater.Logs(limit)), nil
}

func (c *Console) checkUpdate(r *http.Request) (httpx.Result, error) {
	snap, err := c.updater.Check(r.Context())
	if err != nil {
		if errors.Is(err, updater.ErrBusy) {
			return httpx.Result{}, httpx.ErrTooManyRequests
		}
		return httpx.OK(snap), nil
	}
	if !snap.AgentsPaused && snap.TargetVersion != "" && snap.UpdateScope != update.ScopeWeb && c.agentHub != nil {
		_, _ = c.agentHub.TriggerUpdateAll(r.Context(), false, snap.TargetVersion)
	}
	return httpx.OK(snap), nil
}

func (c *Console) downloadUpdate(_ *http.Request) (httpx.Result, error) {
	snap, err := c.updater.StartDownload()
	if err != nil {
		switch {
		case errors.Is(err, updater.ErrContainerMode):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "container_update_manual")
		case errors.Is(err, updater.ErrNoUpdate):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "no_update_available")
		case errors.Is(err, updater.ErrBusy):
			return httpx.Result{}, httpx.ErrTooManyRequests
		default:
			return httpx.OK(snap), nil
		}
	}
	return httpx.OK(snap), nil
}

func (c *Console) applyUpdate(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	snap, err := c.updater.StartApply()
	if err != nil {
		switch {
		case errors.Is(err, updater.ErrContainerMode):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "container_update_manual")
		case errors.Is(err, updater.ErrNoUpdate):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "no_update_available")
		case errors.Is(err, updater.ErrBusy):
			return httpx.Result{}, httpx.ErrTooManyRequests
		default:
			return httpx.OK(snap), nil
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{Action: "update_applied", Actor: actor.Username, Detail: snap.TargetVersion})
	return httpx.OK(snap), nil
}

func (c *Console) pauseUpdate(_ *http.Request) (httpx.Result, error) {
	snap, err := c.updater.Pause()
	if err != nil {
		return httpx.OK(snap), nil
	}
	return httpx.OK(snap), nil
}

func (c *Console) cancelUpdate(_ *http.Request) (httpx.Result, error) {
	snap, _ := c.updater.Cancel()
	return httpx.OK(snap), nil
}

func (c *Console) setAgentsPaused(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input struct {
		Paused bool `json:"paused"`
	}
	if err := httpx.DecodeJSON(r, &input, 1024); err != nil {
		return httpx.Result{}, err
	}
	snap := c.updater.SetAgentsPaused(input.Paused)
	c.agentHub.BroadcastConfig(r.Context())
	action := "agent_updates_resumed"
	if input.Paused {
		action = "agent_updates_paused"
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{Action: action, Actor: actor.Username})
	return httpx.OK(snap), nil
}

func (c *Console) setContainerPolicy(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input struct {
		Policy            string `json:"policy"`
		Mirror            string `json:"mirror"`
		AgentGithubMirror string `json:"agent_github_mirror"`
		GithubMirror      string `json:"github_mirror"`
	}
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	previous := c.updater.AgentGitHubMirror()
	snap, err := c.updater.SetContainerPolicy(input.Policy, input.Mirror, input.GithubMirror, input.AgentGithubMirror)
	if err != nil {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_container_policy")
	}
	if previous != snap.AgentGithubMirror {
		c.agentHub.BroadcastConfig(r.Context())
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{Action: "container_policy_updated", Actor: actor.Username, Detail: snap.ContainerPullPolicy})
	return httpx.OK(snap), nil
}

func (c *Console) rollbackUpdate(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	snap, err := c.updater.Rollback()
	if err != nil {
		switch {
		case errors.Is(err, updater.ErrContainerMode):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "container_update_manual")
		case errors.Is(err, updater.ErrNoBackup):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "no_backup_available")
		case errors.Is(err, updater.ErrBusy):
			return httpx.Result{}, httpx.ErrTooManyRequests
		default:
			return httpx.OK(snap), nil
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{Action: "update_rolled_back", Actor: actor.Username})
	return httpx.OK(snap), nil
}
