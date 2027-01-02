package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"moshiro/internal/update"
)

var stableTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// Only supervised native deployments opt in. Leave paused and staged downloads to the operator.
func (s *Service) automaticCheck() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.automaticTimer = time.AfterFunc(15*time.Minute, s.automaticCheck)
	state := s.snapshot.State
	skip := s.busy || state.IsActive() || state == update.StatePaused || state == update.StatePending
	s.mu.Unlock()
	if skip {
		return
	}
	snap, err := s.Check(context.Background())
	if err != nil || !stableTag.MatchString(snap.TargetVersion) {
		return
	}
	if snap.State == update.StateAvailable {
		_, _ = s.startApply(snap.TargetVersion)
		return
	}
	// Announce only a full release already running past the boot guard window.
	s.mu.Lock()
	ready := !s.closed && s.snapshot.TargetVersion == snap.TargetVersion && snap.TargetVersion == s.cfg.CurrentVersion && s.downloadURL != "" && s.checksumURL != ""
	s.mu.Unlock()
	if ready && s.cfg.OnStableRelease != nil {
		s.cfg.OnStableRelease(snap.TargetVersion)
	}
}

// Remember attempts across restarts so a failed release cannot trigger a rollback loop.
func (s *Service) allowAutomaticLocked(target string) bool {
	if s.closed || s.busy || s.snapshot.State != update.StateAvailable || s.snapshot.TargetVersion != target ||
		s.checksumURL == "" || (!s.isWebOnlyUpdateLocked() && s.downloadURL == "") ||
		(s.cfg.WebDir != "" && s.webDisplayURL == "") || (s.cfg.AdminWebDir != "" && s.webAdminURL == "") {
		return false
	}
	path := filepath.Join(s.dataDir(), ".last-automatic-update")
	previous, err := os.ReadFile(path)
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || string(previous) == target {
		return false
	}
	if err = os.WriteFile(path, []byte(target), 0600); err != nil {
		s.logf("WARN", "无法记录自动更新版本，已跳过本次安装")
		return false
	}
	s.logf("INFO", "开始自动更新到 "+target)
	return true
}
