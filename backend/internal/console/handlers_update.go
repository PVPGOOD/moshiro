package console

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"moshiro/backend/internal/httpx"
	"moshiro/backend/internal/system"
	"moshiro/backend/internal/updater"
	"moshiro/internal/update"
)

type containerUpdateStatus struct {
	State     string `json:"state"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

func (c *Console) applyContainerUpdateStatus(snap update.Snapshot) update.Snapshot {
	if c.dbPath == "" || system.DetectRuntime().Mode != "container" {
		return snap
	}
	statusPath := filepath.Join(filepath.Dir(c.dbPath), ".podman-update-status.json")
	raw, err := os.ReadFile(statusPath)
	if err != nil {
		return snap
	}
	var st containerUpdateStatus
	if json.Unmarshal(raw, &st) != nil || st.State == "" {
		return snap
	}
	// Only overlay container status when it is newer than (or as new as) the last check.
	if st.UpdatedAt != "" && snap.CheckedAt != "" {
		stTime, err1 := time.Parse(time.RFC3339, st.UpdatedAt)
		chkTime, err2 := time.Parse(time.RFC3339, snap.CheckedAt)
		if err1 == nil && err2 == nil && stTime.Before(chkTime) {
			return snap
		}
	}
	switch st.State {
	case "applying":
		snap.State = update.StateApplying
		snap.StateLabel = update.StateApplying.Label()
	case "failed":
		snap.State = update.StateFailed
		snap.StateLabel = update.StateFailed.Label()
	case "succeeded":
		if snap.State != update.StateAvailable {
			snap.State = update.StateSucceeded
			snap.StateLabel = update.StateSucceeded.Label()
		}
	default:
		return snap
	}
	if st.Message != "" {
		snap.Message = st.Message
	}
	if st.UpdatedAt != "" {
		snap.UpdatedAt = st.UpdatedAt
	}
	return snap
}

func (c *Console) writeContainerUpdateTrigger() {
	if c.dbPath == "" {
		return
	}
	triggerPath := filepath.Join(filepath.Dir(c.dbPath), ".podman-update-trigger")
	_ = os.WriteFile(triggerPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
	statusPath := filepath.Join(filepath.Dir(c.dbPath), ".podman-update-status.json")
	raw, _ := json.Marshal(containerUpdateStatus{
		State:     "applying",
		Message:   "已触发容器更新",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	_ = os.WriteFile(statusPath, append(raw, '\n'), 0o644)
}

func (c *Console) updateStatus(_ *http.Request) (httpx.Result, error) {
	return httpx.OK(c.applyContainerUpdateStatus(c.updater.Status())), nil
}

func (c *Console) checkUpdate(r *http.Request) (httpx.Result, error) {
	snap, err := c.updater.Check(r.Context())
	if err != nil {
		if errors.Is(err, updater.ErrBusy) {
			return httpx.Result{}, httpx.ErrTooManyRequests
		}
		return httpx.OK(c.applyContainerUpdateStatus(snap)), nil
	}
	if !snap.AgentsPaused && snap.TargetVersion != "" && c.agentHub != nil {
		_, _ = c.agentHub.TriggerUpdateAll(r.Context(), false, snap.TargetVersion)
	}
	if system.DetectRuntime().Mode == "container" && snap.State == update.StateAvailable {
		c.writeContainerUpdateTrigger()
		snap = c.applyContainerUpdateStatus(snap)
	}
	return httpx.OK(snap), nil
}

func (c *Console) downloadUpdate(r *http.Request) (httpx.Result, error) {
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
