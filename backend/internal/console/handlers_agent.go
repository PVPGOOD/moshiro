package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"moshiro/backend/internal/agent"
	"moshiro/backend/internal/httpx"
)

type requestOriginKey struct{}

func withRequestOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, requestOriginKey{}, strings.TrimSpace(origin))
}

func envAgentOrigin() string {
	for _, key := range []string{"MOSHIRO_AGENT_ORIGIN", "MOSHIRO_PUBLIC_ORIGIN"} {
		if v := strings.TrimRight(strings.TrimSpace(os.Getenv(key)), "/"); v != "" {
			return v
		}
	}
	return ""
}

func (c *Console) originFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestOriginKey{}).(string); ok && v != "" {
		return v
	}
	if env := envAgentOrigin(); env != "" {
		return env
	}
	return strings.TrimRight(strings.TrimSpace(c.notify.AdminOrigin()), "/")
}

// agentOrigin resolves the admin backend origin used by Agent install, enroll, WSS connect,
// and config push. In dual-port mode /api/v1/agent/* is served on the admin port only (never
// on the guest display port), with optional MOSHIRO_AGENT_ORIGIN / MOSHIRO_PUBLIC_ORIGIN override.
func (c *Console) agentOrigin(r *http.Request) string {
	if env := envAgentOrigin(); env != "" {
		return env
	}
	if origin := strings.TrimRight(strings.TrimSpace(c.notify.AdminOrigin()), "/"); origin != "" {
		return origin
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1:8080"
	}
	return scheme + "://" + host
}

func (c *Console) agentInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rawToken := r.PathValue("token")
	if len(rawToken) == 5 {
		if !c.installBudget.Allow() || !c.installClients.Allow("install", r, httpx.RateSetup) {
			http.Error(w, "try again later", http.StatusTooManyRequests)
			return
		}
		token, windows, err := c.agents.ResolveInstallCode(r.Context(), rawToken)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if token == "" {
			http.NotFound(w, r)
			return
		}
		c.writeInstallScript(w, r, token, windows)
		return
	}
	isPS := strings.HasSuffix(rawToken, ".ps1")
	token := strings.TrimSuffix(rawToken, ".ps1")
	ok, err := c.agents.HasToken(r.Context(), token)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "invalid or expired token", http.StatusNotFound)
		return
	}
	c.writeInstallScript(w, r, token, isPS)
}

func (c *Console) writeInstallScript(w http.ResponseWriter, r *http.Request, token string, isPS bool) {
	origin := c.agentOrigin(r)
	ghMirror := agent.DefaultGitHubMirror
	if c.updater != nil {
		ghMirror = c.updater.GitHubMirror()
	}
	if isPS {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(agent.RenderPowerShellScriptWithMirror(origin, token, ghMirror)))
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = w.Write([]byte(agent.RenderShellScriptWithMirror(origin, token, ghMirror)))
}

func (c *Console) agentInstallStatus(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	var input agent.InstallStatusInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := c.agents.RecordInstallStatus(r.Context(), token, input); err != nil {
		switch {
		case errors.Is(err, agent.ErrInvalidToken):
			w.WriteHeader(http.StatusNotFound)
		case errors.Is(err, agent.ErrBadInput):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, agent.ErrDisabled):
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Console) enrollAgent(r *http.Request) (httpx.Result, error) {
	var input agent.EnrollInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	res, err := c.agents.Enroll(r.Context(), c.agentOrigin(r), input)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrInvalidToken):
			return httpx.Result{}, httpx.NewError(http.StatusUnauthorized, "invalid_request")
		case errors.Is(err, agent.ErrDisabled):
			return httpx.Result{}, httpx.NewError(http.StatusForbidden, "forbidden")
		default:
			return httpx.Result{}, err
		}
	}
	// The newly issued credential has not left this handler yet. Retire the previous session.
	c.agentHub.Disconnect(res.NodeID)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_enrolled",
		Actor:  "agent:" + res.Name,
		Target: res.Name,
		Detail: input.OS + "/" + input.Arch,
	})
	return httpx.OK(res), nil
}

func (c *Console) listDisplayAgents(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListPublicNodes(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) listMetricDays(r *http.Request) (httpx.Result, error) {
	items, err := c.agents.ListMetricDays(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(map[string]any{"items": items}), nil
}

func (c *Console) deleteMetricDay(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	day := strings.TrimSpace(r.PathValue("day"))
	res, err := c.agents.DeleteMetricDay(r.Context(), day)
	if err != nil {
		if strings.Contains(err.Error(), "invalid day format") {
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_day")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "metrics_day_deleted",
		Actor:  actor.Username,
		Target: res.Day,
		Detail: fmt.Sprintf("遥测 %d / 互测 %d / 单测 %d（共 %d）", res.TelemetryCount, res.ProbeCount, res.DiagCount, res.Total),
	})
	return httpx.OK(res), nil
}

func (c *Console) streamDisplayAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	rc := http.NewResponseController(w)
	sendSnapshot := func() error {
		view, err := c.agents.ListPublicNodes(r.Context())
		if err != nil {
			return err
		}
		raw, err := json.Marshal(view)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: agents\ndata: %s\n\n", raw); err != nil {
			return err
		}
		return rc.Flush()
	}

	if err := sendSnapshot(); err != nil {
		return
	}

	ch, unsubscribe := c.agentHub.SubscribeDisplay()
	defer unsubscribe()
	probeCh, unsubProbe := c.agentHub.SubscribeProbeTicks()
	defer unsubProbe()

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time
	defer func() {
		if debounce != nil {
			debounce.Stop()
		}
	}()

	for {
		select {
		case <-r.Context().Done():
			return
		case ticks := <-probeCh:
			if raw, err := json.Marshal(ticks); err == nil {
				if _, err := fmt.Fprintf(w, "event: probe_ticks\ndata: %s\n\n", raw); err != nil {
					return
				}
				if err := rc.Flush(); err != nil {
					return
				}
			}
		case <-ch:
			if debounce == nil {
				debounce = time.NewTimer(800 * time.Millisecond)
				debounceCh = debounce.C
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			if err := sendSnapshot(); err != nil {
				return
			}
		case <-pingTicker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func (c *Console) getDisplayAgentHistory(r *http.Request) (httpx.Result, error) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	q := r.URL.Query()
	fromTS, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	toTS, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	days, _ := strconv.Atoi(q.Get("days"))
	hist, err := c.agents.GetPublicNodeHistory(r.Context(), name, fromTS, toTS, days)
	if err != nil {
		if errors.Is(err, agent.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	return httpx.OK(hist), nil
}

func (c *Console) listDisplayTasks(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListPublicTasks(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) getDisplayTaskDetail(r *http.Request) (httpx.Result, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	sinceHours, _ := strconv.Atoi(r.URL.Query().Get("since_hours"))
	detail, err := c.agents.GetPublicTaskDetail(r.Context(), id, sinceHours)
	if err != nil {
		if errors.Is(err, agent.ErrTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	return httpx.OK(detail), nil
}

func (c *Console) getDisplayTaskHistory(r *http.Request) (httpx.Result, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	q := r.URL.Query()
	fromTS, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	toTS, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	days, _ := strconv.Atoi(q.Get("days"))
	hist, err := c.agents.GetPublicTaskHistory(r.Context(), id, fromTS, toTS, days, q.Get("direction"), q.Get("ip_family"))
	if err != nil {
		if errors.Is(err, agent.ErrTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	return httpx.OK(hist), nil
}

func (c *Console) listAgents(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListNodes(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) getAgentDisplayConfig(r *http.Request) (httpx.Result, error) {
	cfg, err := c.agents.GetDisplayConfig(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(cfg), nil
}

func (c *Console) saveAgentDisplayConfig(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input agent.DisplayTelemetryFields
	if err := httpx.DecodeJSON(r, &input, 1024); err != nil {
		return httpx.Result{}, err
	}
	saved, err := c.agents.SaveDisplayConfig(r.Context(), input)
	if err != nil {
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_display_updated",
		Actor:  actor.Username,
		Target: "display",
	})
	return httpx.OK(saved), nil
}

func (c *Console) triggerAgentUpdate(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	node, err := c.agents.GetNode(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	var input struct {
		Force         bool   `json:"force"`
		TargetVersion string `json:"target_version"`
	}
	if r.ContentLength > 0 {
		if err := httpx.DecodeJSON(r, &input, 1024); err != nil {
			return httpx.Result{}, err
		}
	}
	if err := c.agentHub.TriggerUpdate(r.Context(), id, input.Force, input.TargetVersion); err != nil {
		if errors.Is(err, agent.ErrOffline) {
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "agent_offline")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_update_triggered",
		Actor:  actor.Username,
		Target: node.Name,
		Detail: input.TargetVersion,
	})
	return httpx.OK(map[string]any{"status": "dispatched", "node_id": id}), nil
}

func (c *Console) triggerAllAgentUpdates(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input struct {
		Force         bool   `json:"force"`
		TargetVersion string `json:"target_version"`
	}
	if r.ContentLength > 0 {
		if err := httpx.DecodeJSON(r, &input, 1024); err != nil {
			return httpx.Result{}, err
		}
	}
	res, err := c.agentHub.TriggerUpdateAll(r.Context(), input.Force, input.TargetVersion)
	if err != nil {
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_update_all_triggered",
		Actor:  actor.Username,
		Target: strconv.Itoa(len(res.Dispatched)) + " nodes",
		Detail: input.TargetVersion,
	})
	return httpx.OK(res), nil
}

func (c *Console) createAgent(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input agent.CreateNodeInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	created, err := c.agents.CreateNode(r.Context(), c.agentOrigin(r), input)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrConflict):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "conflict")
		default:
			return httpx.Result{}, err
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_created",
		Actor:  actor.Username,
		Target: created.Node.Name,
		Detail: created.Node.Region,
	})
	return httpx.Created(created), nil
}

func (c *Console) updateAgent(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	var input agent.UpdateNodeInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	updated, err := c.agents.UpdateNodeAndSync(r.Context(), id, input, c.agentHub)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		case errors.Is(err, agent.ErrConflict):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "conflict")
		default:
			return httpx.Result{}, err
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_updated",
		Actor:  actor.Username,
		Target: updated.Name,
		Detail: updated.StateLabel,
	})
	return httpx.OK(updated), nil
}

func (c *Console) rotateAgentToken(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	created, err := c.agents.RotateToken(r.Context(), c.agentOrigin(r), id)
	if err != nil {
		if errors.Is(err, agent.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_token_rotated",
		Actor:  actor.Username,
		Target: created.Node.Name,
	})
	return httpx.OK(created), nil
}

func (c *Console) uninstallAgent(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	node, dispatched, err := c.agentHub.TriggerUninstall(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{Action: "agent_uninstall_requested", Actor: actor.Username, Target: node.Name})
	return httpx.OK(map[string]any{"status": "uninstalling", "dispatched": dispatched, "node": node}), nil
}

func (c *Console) deleteAgent(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	node, err := c.agents.GetNode(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	c.agentHub.Disconnect(id)
	if err := c.agents.DeleteNode(r.Context(), id); err != nil {
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_deleted",
		Actor:  actor.Username,
		Target: node.Name,
	})
	return httpx.OK(map[string]any{"status": "ok"}), nil
}

func (c *Console) listAgentTasks(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListTasks(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) createAgentTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var input agent.CreateTaskInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	task, err := c.agents.CreateTask(r.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		default:
			return httpx.Result{}, err
		}
	}
	c.agentHub.SyncNodes(r.Context(), task.SourceAgentID, task.TargetAgentID)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_task_created",
		Actor:  actor.Username,
		Target: task.SourceAgentName + " -> " + task.TargetAgentName,
		Detail: task.Protocol,
	})
	return httpx.Created(task), nil
}

func (c *Console) updateAgentTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	var input agent.UpdateTaskInput
	if err := httpx.DecodeJSON(r, &input, 4096); err != nil {
		return httpx.Result{}, err
	}
	task, err := c.agents.UpdateTask(r.Context(), id, input)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrTaskNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		default:
			return httpx.Result{}, err
		}
	}
	c.agentHub.SyncNodes(r.Context(), task.SourceAgentID, task.TargetAgentID)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_task_updated",
		Actor:  actor.Username,
		Target: task.Name,
		Detail: task.StatusLabel,
	})
	return httpx.OK(task), nil
}

func (c *Console) runAgentTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	task, err := c.agents.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	res, err := c.agentHub.RunTask(r.Context(), id)
	if err != nil {
		return httpx.Result{}, httpx.NewError(http.StatusConflict, "conflict")
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_task_run",
		Actor:  actor.Username,
		Target: task.Name,
		Detail: strings.Join(res.Protocols, ","),
	})
	return httpx.OK(res), nil
}

func (c *Console) listAgentResults(r *http.Request) (httpx.Result, error) {
	q := r.URL.Query()
	taskID, _ := strconv.ParseInt(q.Get("task_id"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	sinceHours, _ := strconv.Atoi(q.Get("since_hours"))
	includeSamples := q.Get("include_samples") == "1" || q.Get("include_samples") == "true"
	items, err := c.agents.ListProbeResults(r.Context(), agent.ProbeQuery{
		TaskID:         taskID,
		Protocol:       q.Get("protocol"),
		Direction:      q.Get("direction"),
		SinceHours:     sinceHours,
		IncludeSamples: includeSamples,
		Limit:          limit,
	})
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(map[string]any{"items": items}), nil
}

func (c *Console) compareAgentResults(r *http.Request) (httpx.Result, error) {
	q := r.URL.Query()
	taskID, _ := strconv.ParseInt(q.Get("task_id"), 10, 64)
	sinceHours, _ := strconv.Atoi(q.Get("since_hours"))
	summary, err := c.agents.CompareProbeResults(r.Context(), taskID, sinceHours, q.Get("direction"))
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(summary), nil
}

func (c *Console) deleteAgentTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	task, err := c.agents.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	if err := c.agents.DeleteTask(r.Context(), id); err != nil {
		return httpx.Result{}, err
	}
	c.agentHub.SyncNodes(r.Context(), task.SourceAgentID, task.TargetAgentID)
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_task_deleted",
		Actor:  actor.Username,
		Target: task.Name,
	})
	return httpx.OK(map[string]any{"status": "ok"}), nil
}

// --- Single-node & peer diagnostic tasks + instant diagnostic RPC ---

func (c *Console) listDisplayDiagTasks(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListPublicDiagTasks(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) getDisplayDiagTaskHistory(r *http.Request) (httpx.Result, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	q := r.URL.Query()
	fromTS, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	toTS, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	days, _ := strconv.Atoi(q.Get("days"))
	hist, err := c.agents.GetPublicDiagTaskHistory(r.Context(), id, fromTS, toTS, days)
	if err != nil {
		if errors.Is(err, agent.ErrDiagTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	return httpx.OK(hist), nil
}

func (c *Console) streamAgentDiag(w http.ResponseWriter, r *http.Request) {
	p, ok, err := c.Authenticate(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"internal_error","message":"服务异常，请稍后重试。"}`))
		return
	}
	if !ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"authentication_required","message":"会话已结束，请重新登录。"}`))
		return
	}
	if p.Role != adminRole {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"status":"administrator_required","message":"需要管理员权限。"}`))
		return
	}
	actor, err := c.members.Get(r.Context(), p.ID)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"authentication_required","message":"会话已结束，请重新登录。"}`))
		return
	}
	var req agent.DiagRunRequest
	if err := httpx.DecodeJSON(r, &req, 4096); err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"invalid_request","message":"请求参数无效。"}`))
		return
	}
	if req.AgentID <= 0 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"invalid_request","message":"请选择执行节点。"}`))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	send := func(event string, payload any) {
		raw, merr := json.Marshal(payload)
		if merr != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		_ = rc.Flush()
	}

	send("start", map[string]any{"kind": req.Kind, "message": "正在下发诊断指令…"})
	res, runErr := c.agentHub.RunDiagStream(r.Context(), req.AgentID, req, func(ev agent.DiagEvent) {
		switch ev.Stage {
		case "hop", "ping", "start":
			send(ev.Stage, ev)
		}
	})
	if runErr != nil {
		if r.Context().Err() != nil {
			return
		}
		msg := "诊断执行失败，请稍后重试。"
		switch {
		case errors.Is(runErr, agent.ErrOffline):
			msg = "目标节点当前离线。"
		case errors.Is(runErr, agent.ErrBadInput):
			msg = "诊断参数无效。"
		}
		send("error", map[string]string{"message": msg})
		return
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_run",
		Actor:  actor.Username,
		Target: res.Kind + ":" + res.Target,
		Detail: res.AgentName,
	})
	send("result", res)
}

func (c *Console) runAgentDiag(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var req struct {
		agent.DiagRunRequest
		Bidirectional bool `json:"bidirectional,omitempty"`
	}
	if err := httpx.DecodeJSON(r, &req, 4096); err != nil {
		return httpx.Result{}, err
	}
	if req.AgentID <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	if req.Bidirectional && req.TargetAgentID > 0 {
		bi, err := c.agentHub.RunBidirectionalDiag(r.Context(), req.DiagRunRequest)
		if err != nil {
			if errors.Is(err, agent.ErrBadInput) {
				return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
			}
			return httpx.Result{}, httpx.NewError(http.StatusBadGateway, "diag_failed")
		}
		_ = c.audit.Record(r.Context(), nil, auditEvent{
			Action: "agent_diag_run",
			Actor:  actor.Username,
			Target: req.Kind + ":bidirectional",
			Detail: strconv.FormatInt(req.AgentID, 10) + "<->" + strconv.FormatInt(req.TargetAgentID, 10),
		})
		return httpx.OK(bi), nil
	}
	res, err := c.agentHub.RunDiag(r.Context(), req.AgentID, req.DiagRunRequest)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		case errors.Is(err, agent.ErrOffline):
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "agent_offline")
		default:
			return httpx.Result{}, httpx.NewError(http.StatusBadGateway, "diag_failed")
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_run",
		Actor:  actor.Username,
		Target: res.Kind + ":" + res.Target,
		Detail: res.AgentName,
	})
	return httpx.OK(res), nil
}

func (c *Console) listAgentDiagTasks(r *http.Request) (httpx.Result, error) {
	view, err := c.agents.ListDiagTasks(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(view), nil
}

func (c *Console) createAgentDiagTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	var in agent.CreateDiagTaskInput
	if err := httpx.DecodeJSON(r, &in, 4096); err != nil {
		return httpx.Result{}, err
	}
	created, err := c.agents.CreateDiagTask(r.Context(), in)
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrBadInput):
			return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
		case errors.Is(err, agent.ErrNotFound):
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		default:
			return httpx.Result{}, err
		}
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_task_created",
		Actor:  actor.Username,
		Target: created.Name,
		Detail: created.Kind,
	})
	return httpx.Created(created), nil
}

func (c *Console) updateAgentDiagTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	var in agent.UpdateDiagTaskInput
	if err := httpx.DecodeJSON(r, &in, 4096); err != nil {
		return httpx.Result{}, err
	}
	updated, err := c.agents.UpdateDiagTask(r.Context(), id, in)
	if err != nil {
		if errors.Is(err, agent.ErrDiagTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_task_updated",
		Actor:  actor.Username,
		Target: updated.Name,
		Detail: updated.Status,
	})
	return httpx.OK(updated), nil
}

func (c *Console) runAgentDiagTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	res, err := c.agentHub.RunDiagTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrDiagTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		if errors.Is(err, agent.ErrOffline) {
			return httpx.Result{}, httpx.NewError(http.StatusConflict, "agent_offline")
		}
		return httpx.Result{}, httpx.NewError(http.StatusBadGateway, "diag_failed")
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_task_run",
		Actor:  actor.Username,
		Target: res.Kind + ":" + res.Target,
		Detail: res.AgentName,
	})
	return httpx.OK(res), nil
}

func (c *Console) deleteAgentDiagTask(r *http.Request) (httpx.Result, error) {
	actor, err := c.requireAdminActor(r.Context())
	if err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(http.StatusBadRequest, "invalid_request")
	}
	t, err := c.agents.GetDiagTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, agent.ErrDiagTaskNotFound) {
			return httpx.Result{}, httpx.NewError(http.StatusNotFound, "not_found")
		}
		return httpx.Result{}, err
	}
	if err := c.agents.DeleteDiagTask(r.Context(), id); err != nil {
		return httpx.Result{}, err
	}
	_ = c.audit.Record(r.Context(), nil, auditEvent{
		Action: "agent_diag_task_deleted",
		Actor:  actor.Username,
		Target: t.Name,
	})
	return httpx.OK(map[string]any{"status": "ok"}), nil
}

func (c *Console) listAgentDiagResults(r *http.Request) (httpx.Result, error) {
	q := r.URL.Query()
	taskID, _ := strconv.ParseInt(q.Get("task_id"), 10, 64)
	agentID, _ := strconv.ParseInt(q.Get("agent_id"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := c.agents.ListDiagResults(r.Context(), taskID, agentID, q.Get("kind"), limit)
	if err != nil {
		return httpx.Result{}, err
	}
	return httpx.OK(map[string]any{"items": items}), nil
}

func (c *Console) liveProcesses(r *http.Request) (httpx.Result, error) {
	if _, err := c.requireAdminActor(r.Context()); err != nil {
		return httpx.Result{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return httpx.Result{}, httpx.NewError(400, "invalid_request")
	}
	snap, err := c.agentHub.RequestProcSnapshot(r.Context(), id, 0)
	switch {
	case errors.Is(err, agent.ErrProcessDenied):
		return httpx.Result{}, httpx.NewError(403, "process_denied")
	case errors.Is(err, agent.ErrOffline):
		return httpx.Result{}, httpx.NewError(409, "agent_offline")
	case errors.Is(err, agent.ErrNotFound):
		return httpx.Result{}, httpx.NewError(404, "not_found")
	case err != nil:
		return httpx.Result{}, httpx.NewError(504, "process_unavailable")
	}
	return httpx.OK(snap), nil
}
