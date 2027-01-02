package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"moshiro/internal/update"
)

const (
	containerTriggerFile  = ".podman-update-trigger"
	containerCancelFile   = ".podman-update-cancel"
	containerStatusFile   = ".podman-update-status.json"
	containerRollbackFile = ".podman-rollback.json"
	containerPolicyFile   = ".podman-update-policy.json"
	releaseNotesCacheFile = ".update-release-notes.json"

	hostTakeoverHintAfter = 20 * time.Second
)

type releaseNotesCache struct {
	Version      string `json:"version"`
	ReleaseNotes string `json:"release_notes"`
	ReleaseURL   string `json:"release_url,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

func (s *Service) releaseNotesPath() string {
	return s.containerPath(releaseNotesCacheFile)
}

func (s *Service) saveReleaseNotesLocked(version, notes, url string) {
	if strings.TrimSpace(version) == "" || strings.TrimSpace(notes) == "" {
		return
	}
	p := s.releaseNotesPath()
	if p == "" {
		return
	}
	_ = writeJSONAtomic(p, releaseNotesCache{
		Version:      strings.TrimSpace(version),
		ReleaseNotes: notes,
		ReleaseURL:   strings.TrimSpace(url),
		UpdatedAt:    s.now().UTC().Format(time.RFC3339),
	})
}

func (s *Service) hydrateReleaseNotesLocked() {
	if strings.TrimSpace(s.snapshot.ReleaseNotes) != "" {
		return
	}
	p := s.releaseNotesPath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var cached releaseNotesCache
	if err := json.Unmarshal(raw, &cached); err != nil {
		return
	}
	if strings.TrimSpace(cached.ReleaseNotes) == "" {
		return
	}
	cur := strings.TrimSpace(s.cfg.CurrentVersion)
	if cur != "" && cached.Version == cur {
		s.snapshot.ReleaseNotes = cached.ReleaseNotes
		if s.snapshot.ReleaseURL == "" && cached.ReleaseURL != "" {
			s.snapshot.ReleaseURL = cached.ReleaseURL
		}
	}
}

type containerPullConfig struct {
	Policy            string `json:"policy"`
	Mirror            string `json:"mirror"`
	AgentGithubMirror string `json:"agent_github_mirror,omitempty"`
	GithubMirror      string `json:"github_mirror,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

type containerUpdateTrigger struct {
	Action        string `json:"action"` // "apply" | "rollback"
	FromVersion   string `json:"from_version,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
	PullPolicy    string `json:"pull_policy,omitempty"`
	ImageMirror   string `json:"image_mirror,omitempty"`
	TriggeredAt   string `json:"triggered_at"`
	DeadlineAt    string `json:"deadline_at"`
}

type containerUpdateCancel struct {
	CancelledAt string `json:"cancelled_at"`
	Reason      string `json:"reason,omitempty"`
}

type containerUpdateStatus struct {
	State           string `json:"state"`
	Phase           string `json:"phase,omitempty"`
	Message         string `json:"message,omitempty"`
	Progress        int    `json:"progress,omitempty"`
	DownloadedBytes int64  `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64  `json:"total_bytes,omitempty"`
	FromVersion     string `json:"from_version,omitempty"`
	TargetVersion   string `json:"target_version,omitempty"`
	TriggeredAt     string `json:"triggered_at,omitempty"`
	DeadlineAt      string `json:"deadline_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
	HasBackup       bool   `json:"has_backup,omitempty"`
	RolledBack      bool   `json:"rolled_back,omitempty"`
}

type containerRollbackManifest struct {
	HasBackup       bool   `json:"has_backup"`
	PreviousVersion string `json:"previous_version,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

func (s *Service) isContainerMode() bool {
	return s.cfg.RuntimeMode == "container"
}

func (s *Service) containerPath(name string) string {
	dir := s.dataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func writeJSONAtomic(path string, v any) error {
	if path == "" {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return os.WriteFile(path, raw, 0o644)
	}
	return nil
}

func normalizeContainerPullPolicy(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", update.ContainerPullMirror:
		return update.ContainerPullMirror, true
	case update.ContainerPullAuto:
		return update.ContainerPullAuto, true
	case update.ContainerPullDirect:
		return update.ContainerPullDirect, true
	default:
		return "", false
	}
}

func normalizeContainerMirror(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return update.DefaultContainerMirror
	}
	low := strings.ToLower(s)
	if low == "off" || low == "none" || low == "disabled" {
		return ""
	}
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.Trim(s, "/")
	if s == "" || strings.ContainsAny(s, " \t\r\n\"'\\") {
		return update.DefaultContainerMirror
	}
	return s
}

func (s *Service) containerPullConfig() (string, string) {
	policy, mirror, _ := s.loadMirrorPolicyConfig()
	return policy, mirror
}

func (s *Service) loadMirrorPolicyConfig() (policy, containerMirror, ghMirror string) {
	policy = update.ContainerPullMirror
	containerMirror = update.DefaultContainerMirror
	ghMirror = githubMirrorPrefix()
	if envPolicy := os.Getenv("MOSHIRO_CONTAINER_PULL_POLICY"); envPolicy != "" {
		if norm, ok := normalizeContainerPullPolicy(envPolicy); ok {
			policy = norm
		}
	}
	if envMirror, ok := os.LookupEnv("MOSHIRO_CONTAINER_MIRROR"); ok {
		containerMirror = normalizeContainerMirror(envMirror)
	}
	if p := s.containerPath(containerPolicyFile); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var cfg containerPullConfig
			if json.Unmarshal(raw, &cfg) == nil {
				if norm, ok := normalizeContainerPullPolicy(cfg.Policy); ok && cfg.Policy != "" {
					policy = norm
				}
				if cfg.Mirror != "" {
					containerMirror = normalizeContainerMirror(cfg.Mirror)
				}
				if cfg.GithubMirror != "" {
					ghMirror = normalizeGitHubMirror(cfg.GithubMirror)
				}
			}
		}
	}
	return policy, containerMirror, ghMirror
}

func (s *Service) syncRuntimeMirrorsLocked() {
	if p := s.containerPath(containerPolicyFile); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var cfg containerPullConfig
			if json.Unmarshal(raw, &cfg) == nil {
				if cfg.GithubMirror != "" {
					setRuntimeGitHubMirror(cfg.GithubMirror, true)
				}
				s.agentMirror = cfg.AgentGithubMirror
			}
		}
	}
	// Capture the previous shared setting before the first independent edit.
	if s.agentMirror == "" {
		s.agentMirror = githubMirrorPrefix()
	}
	if s.agentMirror == "" {
		s.agentMirror = "off"
	}
}

func (s *Service) SetContainerPolicy(policy, mirror, ghMirror, agentMirror string) (update.Snapshot, error) {
	normPolicy, ok := normalizeContainerPullPolicy(policy)
	if !ok {
		return s.Status(), fmt.Errorf("invalid container pull policy %q", policy)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, curMirror, curGH := s.loadMirrorPolicyConfig()
	nextMirror := curMirror
	if strings.TrimSpace(mirror) != "" {
		nextMirror = normalizeContainerMirror(mirror)
	}
	if nextMirror == "" && normPolicy != update.ContainerPullDirect {
		nextMirror = update.DefaultContainerMirror
	}
	nextGH, ok := update.MirrorSetting(ghMirror)
	if !ok {
		return s.snapshotViewLocked(), fmt.Errorf("invalid GitHub mirror")
	}
	if nextGH == "" {
		nextGH = curGH
	}
	nextAgent, ok := update.MirrorSetting(agentMirror)
	if !ok {
		return s.snapshotViewLocked(), fmt.Errorf("invalid Agent GitHub mirror")
	}
	if nextAgent == "" {
		nextAgent = s.agentMirror
	}
	if nextGH == "" {
		nextGH = "off"
	}
	cfg := containerPullConfig{
		Policy:            normPolicy,
		Mirror:            nextMirror,
		GithubMirror:      nextGH,
		AgentGithubMirror: nextAgent,
		UpdatedAt:         s.now().UTC().Format(time.RFC3339),
	}
	if p := s.containerPath(containerPolicyFile); p != "" {
		if err := writeJSONAtomic(p, cfg); err != nil {
			return s.snapshotViewLocked(), err
		}
	}
	s.agentMirror = nextAgent
	setRuntimeGitHubMirror(nextGH, true)
	s.logf("INFO", fmt.Sprintf("更新镜像与加速配置: 策略=%s, container=%s, github=%s", update.ContainerPullPolicyLabel(normPolicy), nextMirror, nextGH))
	return s.snapshotViewLocked(), nil
}

func (s *Service) readContainerStatus() (containerUpdateStatus, bool) {
	path := s.containerPath(containerStatusFile)
	if path == "" {
		return containerUpdateStatus{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return containerUpdateStatus{}, false
	}
	var st containerUpdateStatus
	if err := json.Unmarshal(raw, &st); err != nil || st.State == "" {
		return containerUpdateStatus{}, false
	}
	return st, true
}

func (s *Service) readContainerRollback() (containerRollbackManifest, bool) {
	path := s.containerPath(containerRollbackFile)
	if path == "" {
		return containerRollbackManifest{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return containerRollbackManifest{}, false
	}
	var m containerRollbackManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return containerRollbackManifest{}, false
	}
	return m, m.HasBackup
}

func (s *Service) hasContainerBackup() bool {
	if m, ok := s.readContainerRollback(); ok && m.HasBackup {
		return true
	}
	if st, ok := s.readContainerStatus(); ok && st.HasBackup {
		return true
	}
	return false
}

func parseRFC3339(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts, true
	}
	return time.Time{}, false
}

func (s *Service) containerDeadline(st containerUpdateStatus) (time.Time, bool) {
	if dl, ok := parseRFC3339(st.DeadlineAt); ok {
		return dl, true
	}
	if tr, ok := parseRFC3339(st.TriggeredAt); ok {
		return tr.Add(s.updateTimeout()), true
	}
	if up, ok := parseRFC3339(st.UpdatedAt); ok {
		return up.Add(s.updateTimeout()), true
	}
	return time.Time{}, false
}

func (s *Service) stopWatchdogLocked() {
	if s.watchdogTimer != nil {
		s.watchdogTimer.Stop()
		s.watchdogTimer = nil
	}
}

func (s *Service) ensureContainerWatchdogLocked(deadline time.Time) {
	s.stopWatchdogLocked()
	if s.closed {
		return
	}
	wait := deadline.Sub(s.now())
	if wait <= 0 {
		wait = 10 * time.Millisecond
	}
	s.watchdogTimer = time.AfterFunc(wait, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return
		}
		s.reconcileContainerStatusLocked(s.now())
	})
}

func (s *Service) cancelTriggerFiles(reason string) {
	if p := s.containerPath(containerTriggerFile); p != "" {
		_ = os.Remove(p)
	}
	if p := s.containerPath(containerCancelFile); p != "" {
		_ = writeJSONAtomic(p, containerUpdateCancel{
			CancelledAt: s.now().UTC().Format(time.RFC3339),
			Reason:      reason,
		})
	}
}

func (s *Service) clearTriggerAndCancelFiles() {
	if p := s.containerPath(containerTriggerFile); p != "" {
		_ = os.Remove(p)
	}
	if p := s.containerPath(containerCancelFile); p != "" {
		_ = os.Remove(p)
	}
}

func isActiveContainerState(state string) bool {
	return state == string(update.StateApplying) ||
		state == string(update.StateDownloading) ||
		state == string(update.StateRollingBack)
}

func (s *Service) containerVersionReached(st containerUpdateStatus) bool {
	cur := strings.TrimSpace(s.cfg.CurrentVersion)
	if cur == "" || cur == "dev" {
		return false
	}
	if st.State == string(update.StateRollingBack) {
		if st.TargetVersion != "" && cur == strings.TrimSpace(st.TargetVersion) {
			return true
		}
		if st.FromVersion != "" && cur != strings.TrimSpace(st.FromVersion) {
			return true
		}
		return false
	}
	if st.TargetVersion != "" && update.CompareVersions(cur, st.TargetVersion) >= 0 {
		return true
	}
	if st.FromVersion != "" && update.CompareVersions(cur, st.FromVersion) > 0 {
		return true
	}
	return false
}

// reconcileContainerStatusLocked synchronizes in-memory snapshot with the shared
// container status file, self-healing version upgrades and enforcing the 10-minute
// failure fallback (cancelling stale triggers when overdue).
func (s *Service) reconcileContainerStatusLocked(now time.Time) {
	if !s.isContainerMode() || s.dataDir() == "" {
		return
	}
	if m, ok := s.readContainerRollback(); ok {
		s.snapshot.HasBackup = m.HasBackup
		if m.PreviousVersion != "" && s.snapshot.PreviousVersion == "" {
			s.snapshot.PreviousVersion = m.PreviousVersion
		}
	}
	st, ok := s.readContainerStatus()
	if !ok {
		s.stopWatchdogLocked()
		return
	}
	if st.HasBackup {
		s.snapshot.HasBackup = true
	}

	if isActiveContainerState(st.State) {
		// 1. Self-heal if container already restarted on the target/rolled-back version.
		if s.containerVersionReached(st) {
			s.clearTriggerAndCancelFiles()
			s.stopWatchdogLocked()
			msg := fmt.Sprintf("容器已更新到 %s", s.cfg.CurrentVersion)
			if st.State == string(update.StateRollingBack) {
				msg = fmt.Sprintf("容器已回滚到 %s", s.cfg.CurrentVersion)
			}
			nowStr := now.UTC().Format(time.RFC3339)
			reconciled := containerUpdateStatus{
				State:         string(update.StateSucceeded),
				Phase:         "completed",
				Message:       msg,
				Progress:      100,
				FromVersion:   st.FromVersion,
				TargetVersion: s.cfg.CurrentVersion,
				TriggeredAt:   st.TriggeredAt,
				UpdatedAt:     nowStr,
				HasBackup:     s.snapshot.HasBackup || st.HasBackup,
			}
			_ = writeJSONAtomic(s.containerPath(containerStatusFile), reconciled)
			s.logf("INFO", msg+"（重启后自动确认完成）")
			st = reconciled
		} else if dl, hasDL := s.containerDeadline(st); hasDL && !now.Before(dl) {
			// 2. Enforce 10-minute failure fallback: cancel trigger and mark failed.
			s.cancelTriggerFiles("timeout_10m")
			s.stopWatchdogLocked()
			msg := "容器更新超过 10 分钟未完成，已自动取消触发"
			if st.State == string(update.StateRollingBack) {
				msg = "容器回滚超过 10 分钟未完成，已自动取消触发"
			}
			nowStr := now.UTC().Format(time.RFC3339)
			timedOut := containerUpdateStatus{
				State:         string(update.StateFailed),
				Phase:         "timeout",
				Message:       msg,
				Progress:      0,
				FromVersion:   st.FromVersion,
				TargetVersion: st.TargetVersion,
				TriggeredAt:   st.TriggeredAt,
				DeadlineAt:    st.DeadlineAt,
				UpdatedAt:     nowStr,
				HasBackup:     s.snapshot.HasBackup || st.HasBackup,
			}
			_ = writeJSONAtomic(s.containerPath(containerStatusFile), timedOut)
			s.logf("WARN", fmt.Sprintf("%s（phase=%s, target=%s）", msg, st.Phase, st.TargetVersion))
			st = timedOut
		} else if hasDL {
			// Still within 10-minute window: keep watchdog armed.
			s.ensureContainerWatchdogLocked(dl)
		}
	} else {
		s.stopWatchdogLocked()
	}

	// Only overlay settled (non-active) container status when it is at least as new as the last Check.
	if !isActiveContainerState(st.State) && st.UpdatedAt != "" && s.snapshot.CheckedAt != "" {
		stTime, ok1 := parseRFC3339(st.UpdatedAt)
		chkTime, ok2 := parseRFC3339(s.snapshot.CheckedAt)
		if ok1 && ok2 && stTime.Before(chkTime) {
			return
		}
	}

	var nextState update.State
	switch st.State {
	case string(update.StateDownloading):
		nextState = update.StateDownloading
	case string(update.StateApplying):
		nextState = update.StateApplying
	case string(update.StateRollingBack):
		nextState = update.StateRollingBack
	case string(update.StateFailed):
		nextState = update.StateFailed
	case string(update.StateCancelled):
		nextState = update.StateCancelled
	case string(update.StateSucceeded):
		if s.snapshot.State == update.StateAvailable && st.TargetVersion != "" && s.snapshot.TargetVersion != "" && update.CompareVersions(s.snapshot.TargetVersion, st.TargetVersion) > 0 {
			return
		}
		nextState = update.StateSucceeded
	default:
		return
	}

	msg := st.Message
	if isActiveContainerState(st.State) && (st.Phase == "triggered" || st.Phase == "") {
		if tr, ok := parseRFC3339(st.TriggeredAt); ok && now.Sub(tr) >= hostTakeoverHintAfter {
			msg = "已触发容器更新，等待宿主机接管（如未启用 Quadlet 自动更新可随时取消并手动更新）"
		}
	}

	s.snapshot.State = nextState
	s.snapshot.StateLabel = nextState.Label()
	if msg != "" {
		s.snapshot.Message = msg
	}
	if st.UpdatedAt != "" {
		s.snapshot.UpdatedAt = st.UpdatedAt
	}
	if st.TargetVersion != "" && s.snapshot.TargetVersion == "" {
		s.snapshot.TargetVersion = st.TargetVersion
	}
	if st.FromVersion != "" && s.snapshot.PreviousVersion == "" && st.FromVersion != s.cfg.CurrentVersion {
		s.snapshot.PreviousVersion = st.FromVersion
	}
	if isActiveContainerState(st.State) {
		progress := st.Progress
		if progress < 0 {
			progress = 0
		}
		if progress > 100 {
			progress = 100
		}
		s.snapshot.Progress = progress
		s.snapshot.DownloadedBytes = st.DownloadedBytes
		s.snapshot.TotalBytes = st.TotalBytes
		if dl, ok := s.containerDeadline(st); ok {
			s.snapshot.DeadlineAt = dl.UTC().Format(time.RFC3339)
		}
	} else {
		if nextState == update.StateSucceeded {
			s.snapshot.Progress = 100
		} else {
			s.snapshot.Progress = 0
			s.snapshot.DownloadedBytes = 0
			s.snapshot.TotalBytes = 0
		}
		s.snapshot.DeadlineAt = ""
	}
}

func (s *Service) startContainerApplyLocked() (update.Snapshot, error) {
	now := s.now().UTC()
	s.reconcileContainerStatusLocked(now)
	if s.snapshot.State.IsActive() {
		return s.snapshotViewLocked(), ErrBusy
	}
	if s.snapshot.TargetVersion == "" || update.CompareVersions(s.snapshot.TargetVersion, s.cfg.CurrentVersion) <= 0 {
		return s.snapshotViewLocked(), ErrNoUpdate
	}
	if s.dataDir() == "" {
		return s.snapshotViewLocked(), ErrContainerMode
	}

	deadline := now.Add(s.updateTimeout())
	nowStr := now.Format(time.RFC3339)
	deadlineStr := deadline.Format(time.RFC3339)

	if p := s.containerPath(containerCancelFile); p != "" {
		_ = os.Remove(p)
	}
	st := containerUpdateStatus{
		State:         string(update.StateApplying),
		Phase:         "triggered",
		Message:       "已触发容器更新，等待宿主机拉取镜像",
		Progress:      0,
		FromVersion:   s.cfg.CurrentVersion,
		TargetVersion: s.snapshot.TargetVersion,
		TriggeredAt:   nowStr,
		DeadlineAt:    deadlineStr,
		UpdatedAt:     nowStr,
		HasBackup:     s.hasContainerBackup(),
	}
	if err := writeJSONAtomic(s.containerPath(containerStatusFile), st); err != nil {
		return s.failLocked(fmt.Errorf("write container update status: %w", err))
	}
	pullPolicy, imageMirror := s.containerPullConfig()
	trig := containerUpdateTrigger{
		Action:        "apply",
		FromVersion:   s.cfg.CurrentVersion,
		TargetVersion: s.snapshot.TargetVersion,
		PullPolicy:    pullPolicy,
		ImageMirror:   imageMirror,
		TriggeredAt:   nowStr,
		DeadlineAt:    deadlineStr,
	}
	if err := writeJSONAtomic(s.containerPath(containerTriggerFile), trig); err != nil {
		return s.failLocked(fmt.Errorf("write container update trigger: %w", err))
	}

	s.transitionLocked(update.StateApplying, st.Message)
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.snapshot.DeadlineAt = deadlineStr
	s.snapshot.UpdatedAt = nowStr
	s.ensureContainerWatchdogLocked(deadline)
	s.logf("INFO", fmt.Sprintf("触发容器更新: %s -> %s（超时兜底: %s）", s.cfg.CurrentVersion, s.snapshot.TargetVersion, deadlineStr))
	return s.snapshotViewLocked(), nil
}

func (s *Service) cancelContainerUpdateLocked() (update.Snapshot, error) {
	now := s.now().UTC()
	nowStr := now.Format(time.RFC3339)
	s.cancelTriggerFiles("user_cancelled")
	s.stopWatchdogLocked()
	msg := "已取消容器更新"
	st := containerUpdateStatus{
		State:         string(update.StateCancelled),
		Phase:         "cancelled",
		Message:       msg,
		Progress:      0,
		FromVersion:   s.cfg.CurrentVersion,
		TargetVersion: s.snapshot.TargetVersion,
		UpdatedAt:     nowStr,
		HasBackup:     s.hasContainerBackup(),
	}
	_ = writeJSONAtomic(s.containerPath(containerStatusFile), st)
	s.transitionLocked(update.StateCancelled, msg)
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.snapshot.DeadlineAt = ""
	s.logf("INFO", msg)
	return s.snapshotViewLocked(), nil
}

func (s *Service) startContainerRollbackLocked() (update.Snapshot, error) {
	now := s.now().UTC()
	s.reconcileContainerStatusLocked(now)
	if s.snapshot.State.IsActive() {
		return s.snapshotViewLocked(), ErrBusy
	}
	if !s.hasContainerBackup() {
		return s.snapshotViewLocked(), ErrNoBackup
	}
	targetVer := s.snapshot.PreviousVersion
	if m, ok := s.readContainerRollback(); ok && m.PreviousVersion != "" {
		targetVer = m.PreviousVersion
	}

	deadline := now.Add(s.updateTimeout())
	nowStr := now.Format(time.RFC3339)
	deadlineStr := deadline.Format(time.RFC3339)

	if p := s.containerPath(containerCancelFile); p != "" {
		_ = os.Remove(p)
	}
	st := containerUpdateStatus{
		State:         string(update.StateRollingBack),
		Phase:         "triggered",
		Message:       "已触发容器回滚，等待宿主机恢复上一版本镜像",
		Progress:      0,
		FromVersion:   s.cfg.CurrentVersion,
		TargetVersion: targetVer,
		TriggeredAt:   nowStr,
		DeadlineAt:    deadlineStr,
		UpdatedAt:     nowStr,
		HasBackup:     true,
	}
	if err := writeJSONAtomic(s.containerPath(containerStatusFile), st); err != nil {
		return s.failLocked(fmt.Errorf("write container rollback status: %w", err))
	}
	trig := containerUpdateTrigger{
		Action:        "rollback",
		FromVersion:   s.cfg.CurrentVersion,
		TargetVersion: targetVer,
		TriggeredAt:   nowStr,
		DeadlineAt:    deadlineStr,
	}
	if err := writeJSONAtomic(s.containerPath(containerTriggerFile), trig); err != nil {
		return s.failLocked(fmt.Errorf("write container rollback trigger: %w", err))
	}

	s.transitionLocked(update.StateRollingBack, st.Message)
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.snapshot.DeadlineAt = deadlineStr
	s.snapshot.UpdatedAt = nowStr
	s.ensureContainerWatchdogLocked(deadline)
	s.logf("WARN", fmt.Sprintf("触发容器回滚: %s -> %s（超时兜底: %s）", s.cfg.CurrentVersion, targetVer, deadlineStr))
	return s.snapshotViewLocked(), nil
}
