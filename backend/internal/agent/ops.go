package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"moshiro/backend/internal/metrics"
)

type OpsCapabilities struct {
	OS                   string            `json:"os"`
	Arch                 string            `json:"arch"`
	DistroID             string            `json:"distro_id,omitempty"`
	DistroVersion        string            `json:"distro_version,omitempty"`
	PkgManager           string            `json:"pkg_manager"`
	IsRoot               bool              `json:"is_root"`
	InContainer          bool              `json:"in_container"`
	ExecutionMode        string            `json:"execution_mode"`
	HelperAvailable      bool              `json:"helper_available"`
	AllowOpsPatch        bool              `json:"allow_ops_patch"`
	AllowShellExec       bool              `json:"allow_shell_exec"`
	AllowShellReboot     bool              `json:"allow_shell_reboot"`
	AllowedPackages      []string          `json:"allowed_packages,omitempty"`
	RebootRequired       bool              `json:"reboot_required"`
	RebootPackages       []string          `json:"reboot_packages,omitempty"`
	PendingUpdatesCount  int               `json:"pending_updates_count,omitempty"`
	SecurityUpdatesCount int               `json:"security_updates_count,omitempty"`
	KeyPkgVersions       map[string]string `json:"key_pkg_versions,omitempty"`
	Notes                string            `json:"notes,omitempty"`
}

type OpsPkgUpdate struct {
	Name     string `json:"name"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Security bool   `json:"security,omitempty"`
}

type OpsPkgCheckRequest struct {
	RequestID    string   `json:"request_id,omitempty"`
	SecurityOnly bool     `json:"security_only,omitempty"`
	Packages     []string `json:"packages,omitempty"`
	Refresh      *bool    `json:"refresh,omitempty"`
}

type OpsPkgUpgradeRequest struct {
	RequestID    string   `json:"request_id,omitempty"`
	SecurityOnly bool     `json:"security_only,omitempty"`
	Packages     []string `json:"packages,omitempty"`
	DryRun       *bool    `json:"dry_run,omitempty"`
	RestartSSHD  *bool    `json:"restart_sshd,omitempty"`
	TimeoutSec   int      `json:"timeout_sec,omitempty"`
}

type OpsPkgResult struct {
	RequestID      string         `json:"request_id,omitempty"`
	PkgManager     string         `json:"pkg_manager"`
	ExecutionMode  string         `json:"execution_mode"`
	DryRun         bool           `json:"dry_run"`
	SecurityOnly   bool           `json:"security_only,omitempty"`
	OK             bool           `json:"ok"`
	ExitCode       int            `json:"exit_code"`
	DurationMS     int64          `json:"duration_ms"`
	Updates        []OpsPkgUpdate `json:"updates,omitempty"`
	Upgraded       []OpsPkgUpdate `json:"upgraded,omitempty"`
	RebootRequired bool           `json:"reboot_required"`
	RebootPackages []string       `json:"reboot_packages,omitempty"`
	SSHDChecked    bool           `json:"sshd_checked,omitempty"`
	SSHDRestarted  bool           `json:"sshd_restarted,omitempty"`
	StdoutTail     string         `json:"stdout_tail,omitempty"`
	StderrTail     string         `json:"stderr_tail,omitempty"`
	Error          string         `json:"error,omitempty"`
}

type ShellExecRequest struct {
	RequestID      string `json:"request_id,omitempty"`
	Cmd            string `json:"cmd"`
	Cwd            string `json:"cwd,omitempty"`
	TimeoutSec     int    `json:"timeout_sec,omitempty"`
	MaxOutputBytes int    `json:"max_output_bytes,omitempty"`
}

type ShellExecResult struct {
	RequestID     string `json:"request_id,omitempty"`
	ExecutionMode string `json:"execution_mode"`
	OK            bool   `json:"ok"`
	ExitCode      int    `json:"exit_code"`
	DurationMS    int64  `json:"duration_ms"`
	Truncated     bool   `json:"truncated,omitempty"`
	Stdout        string `json:"stdout,omitempty"`
	Stderr        string `json:"stderr,omitempty"`
	Error         string `json:"error,omitempty"`
}

type ShellRebootRequest struct {
	RequestID string `json:"request_id,omitempty"`
	Confirm   bool   `json:"confirm"`
	DelaySec  int    `json:"delay_sec,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type ShellRebootResult struct {
	RequestID     string `json:"request_id,omitempty"`
	ExecutionMode string `json:"execution_mode"`
	OK            bool   `json:"ok"`
	Scheduled     bool   `json:"scheduled"`
	DelaySec      int    `json:"delay_sec"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
}

type OpsAuditBatch struct {
	AuthMinutes  []metrics.AuthMinute  `json:"auth_minutes,omitempty"`
	DriftEvents  []metrics.DriftEvent  `json:"drift_events,omitempty"`
	KernelEvents []metrics.KernelEvent `json:"kernel_events,omitempty"`
	PkgInventory *metrics.PkgInventory `json:"pkg_inventory,omitempty"`
}

func (h *Hub) roundTripOps(ctx context.Context, nodeID int64, msgType, reqID string, payload any, wait time.Duration) (json.RawMessage, error) {
	h.mu.RLock()
	ac := h.conns[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return nil, ErrOffline
	}
	ch := make(chan json.RawMessage, 1)
	h.mu.Lock()
	h.opsWaiters[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.opsWaiters, reqID)
		h.mu.Unlock()
	}()
	if err := ac.writeEnvelope(ctx, msgType, payload); err != nil {
		return nil, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case raw := <-ch:
		return raw, nil
	case <-timer.C:
		return nil, errors.New("agent ops RPC timeout")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *Hub) deliverOpsResult(reqID string, raw json.RawMessage) {
	if reqID == "" {
		return
	}
	h.mu.RLock()
	ch := h.opsWaiters[reqID]
	h.mu.RUnlock()
	if ch != nil {
		cp := make(json.RawMessage, len(raw))
		copy(cp, raw)
		select {
		case ch <- cp:
		default:
		}
	}
}

func (h *Hub) RequestOpsCapabilities(ctx context.Context, nodeID int64) (OpsCapabilities, error) {
	hexID, err := randomHex(8)
	if err != nil {
		return OpsCapabilities{}, err
	}
	reqID := "ocap_" + hexID
	raw, err := h.roundTripOps(ctx, nodeID, "ops.capabilities", reqID, map[string]any{"request_id": reqID}, 15*time.Second)
	if err != nil {
		return OpsCapabilities{}, err
	}
	var wrap struct {
		Capabilities OpsCapabilities `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return OpsCapabilities{}, err
	}
	return wrap.Capabilities, nil
}

func (h *Hub) RequestOpsPkgCheck(ctx context.Context, nodeID int64, req OpsPkgCheckRequest) (OpsPkgResult, error) {
	hexID, err := randomHex(8)
	if err != nil {
		return OpsPkgResult{}, err
	}
	req.RequestID = "ochk_" + hexID
	raw, err := h.roundTripOps(ctx, nodeID, "ops.pkg_check", req.RequestID, req, 130*time.Second)
	if err != nil {
		return OpsPkgResult{}, err
	}
	var res OpsPkgResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return OpsPkgResult{}, err
	}
	return res, nil
}

func (h *Hub) RequestOpsPkgUpgrade(ctx context.Context, nodeID int64, req OpsPkgUpgradeRequest) (OpsPkgResult, error) {
	hexID, err := randomHex(8)
	if err != nil {
		return OpsPkgResult{}, err
	}
	req.RequestID = "oupg_" + hexID
	wait := 200 * time.Second
	if req.TimeoutSec > 0 && req.TimeoutSec <= 600 {
		wait = time.Duration(req.TimeoutSec+20) * time.Second
	}
	raw, err := h.roundTripOps(ctx, nodeID, "ops.pkg_upgrade", req.RequestID, req, wait)
	if err != nil {
		return OpsPkgResult{}, err
	}
	var res OpsPkgResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return OpsPkgResult{}, err
	}
	return res, nil
}

func (h *Hub) RequestShellExec(ctx context.Context, nodeID int64, req ShellExecRequest) (ShellExecResult, error) {
	hexID, err := randomHex(8)
	if err != nil {
		return ShellExecResult{}, err
	}
	req.RequestID = "shx_" + hexID
	wait := 45 * time.Second
	if req.TimeoutSec > 0 && req.TimeoutSec <= 300 {
		wait = time.Duration(req.TimeoutSec+15) * time.Second
	}
	raw, err := h.roundTripOps(ctx, nodeID, "shell.exec", req.RequestID, req, wait)
	if err != nil {
		return ShellExecResult{}, err
	}
	var res ShellExecResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ShellExecResult{}, err
	}
	return res, nil
}

func (h *Hub) RequestShellReboot(ctx context.Context, nodeID int64, req ShellRebootRequest) (ShellRebootResult, error) {
	hexID, err := randomHex(8)
	if err != nil {
		return ShellRebootResult{}, err
	}
	req.RequestID = "rbt_" + hexID
	raw, err := h.roundTripOps(ctx, nodeID, "shell.reboot", req.RequestID, req, 20*time.Second)
	if err != nil {
		return ShellRebootResult{}, err
	}
	var res ShellRebootResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ShellRebootResult{}, err
	}
	return res, nil
}
