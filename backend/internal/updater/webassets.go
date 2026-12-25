package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"moshiro/internal/update"
)

const webVersionFile = ".version.json"

type webOverlayMeta struct {
	Version         string `json:"version"`
	PreviousVersion string `json:"previous_version,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
	HasBackup       bool   `json:"has_backup,omitempty"`
}

func (s *Service) webOverlayRoot() string {
	dir := s.dataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "web")
}

func (s *Service) webOverlayDisplayDir() string {
	root := s.webOverlayRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "display")
}

func (s *Service) webOverlayAdminDir() string {
	root := s.webOverlayRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "admin")
}

func (s *Service) webStagingDir() string {
	root := s.webOverlayRoot()
	if root == "" {
		return s.stagingDir()
	}
	return filepath.Join(root, ".staging")
}

func (s *Service) webMetaPath() string {
	root := s.webOverlayRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, webVersionFile)
}

func (s *Service) readWebMeta() (webOverlayMeta, bool) {
	p := s.webMetaPath()
	if p == "" {
		return webOverlayMeta{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return webOverlayMeta{}, false
	}
	var m webOverlayMeta
	if err := json.Unmarshal(raw, &m); err != nil || strings.TrimSpace(m.Version) == "" {
		return webOverlayMeta{}, false
	}
	return m, true
}

func (s *Service) writeWebMeta(meta webOverlayMeta) error {
	root := s.webOverlayRoot()
	if root == "" {
		return nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	return writeJSONAtomic(s.webMetaPath(), meta)
}

func dirHasIndex(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil
}

// ActiveWebDirs returns the effective display and admin static directories,
// preferring hot-updated overlay directories under dataDir/web when present.
func (s *Service) ActiveWebDirs(fallbackDisplay, fallbackAdmin string) (string, string) {
	display := fallbackDisplay
	admin := fallbackAdmin
	if d := s.webOverlayDisplayDir(); dirHasIndex(d) {
		display = d
	}
	if a := s.webOverlayAdminDir(); dirHasIndex(a) {
		admin = a
	}
	return display, admin
}

func (s *Service) effectiveWebVersionLocked() string {
	cur := strings.TrimSpace(s.cfg.CurrentVersion)
	meta, ok := s.readWebMeta()
	if !ok {
		return cur
	}
	if cur == "" || cur == "dev" {
		return meta.Version
	}
	if update.CompareVersions(meta.Version, cur) >= 0 {
		return meta.Version
	}
	return cur
}

func (s *Service) hasWebOverlayActive() bool {
	meta, ok := s.readWebMeta()
	if !ok {
		return false
	}
	if !dirHasIndex(s.webOverlayDisplayDir()) && !dirHasIndex(s.webOverlayAdminDir()) {
		return false
	}
	cur := strings.TrimSpace(s.cfg.CurrentVersion)
	if cur == "" || cur == "dev" {
		return true
	}
	return update.CompareVersions(meta.Version, cur) > 0
}

func (s *Service) hasWebBackup() bool {
	return HasBackup(s.webOverlayDisplayDir()) || HasBackup(s.webOverlayAdminDir()) || s.hasWebOverlayActive()
}

// reconcileWebOverlayLocked clears stale hot-updated web overlays when the binary
// or container image has itself been upgraded past the overlay version.
func (s *Service) reconcileWebOverlayLocked() {
	meta, ok := s.readWebMeta()
	if !ok {
		return
	}
	cur := strings.TrimSpace(s.cfg.CurrentVersion)
	if cur == "" || cur == "dev" {
		return
	}
	if update.CompareVersions(cur, meta.Version) > 0 {
		root := s.webOverlayRoot()
		if root != "" {
			_ = os.RemoveAll(root)
			s.logf("INFO", fmt.Sprintf("后端已升级至 %s（高于前端热覆盖 %s），已清理旧前端覆盖目录", cur, meta.Version))
		}
	}
}

func (s *Service) isWebOnlyUpdateLocked() bool {
	return s.snapshot.UpdateScope == update.ScopeWeb
}

func (s *Service) downloadAndVerifyWebBundle(ctx context.Context, displayURL, adminURL, csURL string) (string, string, error) {
	stage := s.webStagingDir()
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return "", "", err
	}

	type item struct {
		name string
		url  string
	}
	var items []item
	if displayURL != "" {
		items = append(items, item{name: "moshiro-web-display.tar.gz", url: displayURL})
	}
	if adminURL != "" {
		items = append(items, item{name: "moshiro-web-admin.tar.gz", url: adminURL})
	}
	if len(items) == 0 {
		return "", "", ErrNoUpdate
	}

	var displayArchive, adminArchive string
	totalItems := len(items)
	for idx, it := range items {
		dst := filepath.Join(stage, it.name)
		basePct := idx * 100 / totalItems
		spanPct := 100 / totalItems
		gotSum, err := downloadResumable(ctx, s.client, it.url, dst, s.cfg.Workers, func(done, total int64) {
			s.mu.Lock()
			s.snapshot.DownloadedBytes = done
			s.snapshot.TotalBytes = total
			if total > 0 {
				pct := basePct + int(done*int64(spanPct)/total)
				if pct > 99 {
					pct = 99
				}
				s.snapshot.Progress = pct
			}
			s.mu.Unlock()
		})
		if err != nil {
			return "", "", err
		}
		if csURL != "" {
			wantSum, err := fetchExpectedChecksum(ctx, s.client, csURL, it.name)
			if err != nil {
				return "", "", err
			}
			if !strings.EqualFold(gotSum, wantSum) {
				cleanupDownload(dst)
				_ = os.Remove(dst)
				return "", "", fmt.Errorf("%w: %s got %s want %s", ErrChecksumFailed, it.name, gotSum, wantSum)
			}
		}
		if it.name == "moshiro-web-display.tar.gz" {
			displayArchive = dst
		} else {
			adminArchive = dst
		}
	}
	return displayArchive, adminArchive, nil
}

func (s *Service) handleWebDownloadError(dlCtx context.Context, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pauseRequested {
		s.transitionLocked(update.StatePaused, "前端资源下载已暂停，可随时继续")
		s.logf("INFO", "前端资源下载已暂停")
		return
	}
	if s.cancelRequested {
		_ = os.RemoveAll(s.webStagingDir())
		s.webDisplayCached = ""
		s.webAdminCached = ""
		s.snapshot.Progress = 0
		s.snapshot.DownloadedBytes = 0
		s.snapshot.TotalBytes = 0
		s.transitionLocked(update.StateCancelled, "已取消前端热更新")
		s.logf("INFO", "已取消前端热更新")
		return
	}
	if errors.Is(dlCtx.Err(), context.DeadlineExceeded) {
		_ = os.RemoveAll(s.webStagingDir())
		s.webDisplayCached = ""
		s.webAdminCached = ""
		s.snapshot.Progress = 0
		s.snapshot.DownloadedBytes = 0
		s.snapshot.TotalBytes = 0
		msg := "前端热更新下载超时（超过 10 分钟），已自动终止"
		s.transitionLocked(update.StateFailed, msg)
		s.logf("ERROR", msg+": "+err.Error())
		return
	}
	s.transitionLocked(update.StateFailed, err.Error())
	s.logf("ERROR", "前端热更新下载失败: "+err.Error())
}

func (s *Service) startWebDownloadLocked() (update.Snapshot, error) {
	if s.busy {
		return s.snapshotViewLocked(), ErrBusy
	}
	if (s.webDisplayURL == "" && s.webAdminURL == "") || update.CompareVersions(s.snapshot.TargetVersion, s.effectiveWebVersionLocked()) <= 0 {
		return s.snapshotViewLocked(), ErrNoUpdate
	}
	timeout := s.updateTimeout()
	deadline := s.now().UTC().Add(timeout)
	dlCtx, cancel := context.WithTimeout(context.Background(), timeout)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	displayURL := s.webDisplayURL
	adminURL := s.webAdminURL
	csURL := s.checksumURL
	targetVersion := s.snapshot.TargetVersion
	s.transitionLocked(update.StateDownloading, "正在下载前端静态资源包")
	s.snapshot.DeadlineAt = deadline.Format(time.RFC3339)
	s.logf("INFO", fmt.Sprintf("开始下载前端热更新 %s", targetVersion))
	snap := s.snapshotViewLocked()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.busy = false
			s.cancelFn = nil
			s.mu.Unlock()
		}()
		dispArc, admArc, err := s.downloadAndVerifyWebBundle(dlCtx, displayURL, adminURL, csURL)
		if err != nil {
			s.handleWebDownloadError(dlCtx, err)
			return
		}
		s.mu.Lock()
		s.webDisplayCached = dispArc
		s.webAdminCached = admArc
		s.snapshot.Progress = 100
		s.transitionLocked(update.StatePending, "前端资源已下载并校验完成，等待替换")
		s.logf("INFO", fmt.Sprintf("前端热更新资源 %s 校验完成，等待替换", targetVersion))
		s.mu.Unlock()
	}()
	return snap, nil
}

func (s *Service) startWebApplyLocked() (update.Snapshot, error) {
	if s.busy {
		return s.snapshotViewLocked(), ErrBusy
	}
	if (s.webDisplayURL == "" && s.webAdminURL == "") || update.CompareVersions(s.snapshot.TargetVersion, s.effectiveWebVersionLocked()) <= 0 {
		return s.snapshotViewLocked(), ErrNoUpdate
	}
	timeout := s.updateTimeout()
	deadline := s.now().UTC().Add(timeout)
	dlCtx, cancel := context.WithTimeout(context.Background(), timeout)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	displayURL := s.webDisplayURL
	adminURL := s.webAdminURL
	csURL := s.checksumURL
	targetVersion := s.snapshot.TargetVersion
	cachedDisp := s.webDisplayCached
	cachedAdm := s.webAdminCached
	hasCached := (displayURL == "" || (cachedDisp != "" && fileExists(cachedDisp))) &&
		(adminURL == "" || (cachedAdm != "" && fileExists(cachedAdm)))
	if hasCached {
		s.transitionLocked(update.StateApplying, "正在原子替换双端前端静态目录")
	} else {
		s.transitionLocked(update.StateDownloading, "正在下载前端静态资源包")
	}
	s.snapshot.DeadlineAt = deadline.Format(time.RFC3339)
	s.logf("INFO", fmt.Sprintf("开始前端热更新 %s -> %s（免重启生效）", s.effectiveWebVersionLocked(), targetVersion))
	snap := s.snapshotViewLocked()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.busy = false
			s.cancelFn = nil
			s.mu.Unlock()
		}()
		dispArc, admArc := cachedDisp, cachedAdm
		if !hasCached {
			var err error
			dispArc, admArc, err = s.downloadAndVerifyWebBundle(dlCtx, displayURL, adminURL, csURL)
			if err != nil {
				s.handleWebDownloadError(dlCtx, err)
				return
			}
		}
		_, _ = s.installWebBundle(dlCtx, dispArc, admArc, targetVersion)
	}()
	return snap, nil
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func (s *Service) installWebBundle(ctx context.Context, displayArchive, adminArchive, targetVersion string) (update.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return s.fail(err)
	}
	s.mu.Lock()
	s.transitionLocked(update.StateApplying, "正在原子替换双端前端静态目录")
	prevVer := s.effectiveWebVersionLocked()
	s.mu.Unlock()

	root := s.webOverlayRoot()
	if root == "" {
		return s.fail(errors.New("web overlay directory unavailable"))
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return s.fail(err)
	}
	stage := s.webStagingDir()
	dispTarget := s.webOverlayDisplayDir()
	admTarget := s.webOverlayAdminDir()

	replacedDisp := false
	if displayArchive != "" {
		extracted := filepath.Join(stage, "display-new")
		if err := extractDirTarGz(displayArchive, extracted); err != nil {
			return s.fail(fmt.Errorf("extract display web: %w", err))
		}
		if !dirHasIndex(extracted) {
			return s.fail(errors.New("display archive missing index.html"))
		}
		if err := ReplaceDir(dispTarget, extracted); err != nil {
			return s.fail(fmt.Errorf("replace display web: %w", err))
		}
		replacedDisp = true
	}

	if adminArchive != "" {
		extracted := filepath.Join(stage, "admin-new")
		if err := extractDirTarGz(adminArchive, extracted); err != nil {
			if replacedDisp {
				_ = RollbackDir(dispTarget)
			}
			return s.fail(fmt.Errorf("extract admin web: %w", err))
		}
		if !dirHasIndex(extracted) {
			if replacedDisp {
				_ = RollbackDir(dispTarget)
			}
			return s.fail(errors.New("admin archive missing index.html"))
		}
		if err := ReplaceDir(admTarget, extracted); err != nil {
			if replacedDisp {
				_ = RollbackDir(dispTarget)
			}
			return s.fail(fmt.Errorf("replace admin web: %w", err))
		}
	}

	if err := ctx.Err(); err != nil {
		if adminArchive != "" {
			_ = RollbackDir(admTarget)
		}
		if replacedDisp {
			_ = RollbackDir(dispTarget)
		}
		return s.fail(fmt.Errorf("前端热更新超时（超过 10 分钟），已自动回退"))
	}

	meta := webOverlayMeta{
		Version:         targetVersion,
		PreviousVersion: prevVer,
		UpdatedAt:       s.now().UTC().Format(time.RFC3339),
		HasBackup:       true,
	}
	if err := s.writeWebMeta(meta); err != nil {
		return s.fail(fmt.Errorf("save web version metadata: %w", err))
	}
	_ = os.RemoveAll(stage)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.webDisplayCached = ""
	s.webAdminCached = ""
	s.snapshot.Progress = 100
	s.snapshot.PreviousVersion = prevVer
	s.snapshot.WebVersion = targetVersion
	msg := fmt.Sprintf("前端已热更新到 %s，刷新页面即可生效", targetVersion)
	s.transitionLocked(update.StateSucceeded, msg)
	s.logf("INFO", msg)
	return s.snapshotViewLocked(), nil
}

func (s *Service) rollbackWebHotUpdateLocked() (update.Snapshot, error) {
	if s.busy {
		return s.snapshotViewLocked(), ErrBusy
	}
	if !s.hasWebBackup() {
		return s.snapshotViewLocked(), ErrNoBackup
	}
	s.transitionLocked(update.StateRollingBack, "正在回滚双端前端静态目录")
	dispTarget := s.webOverlayDisplayDir()
	admTarget := s.webOverlayAdminDir()
	prevMeta, hasMeta := s.readWebMeta()
	targetVer := s.cfg.CurrentVersion
	if hasMeta && prevMeta.PreviousVersion != "" {
		targetVer = prevMeta.PreviousVersion
	}

	hasPrevDirs := HasBackup(dispTarget) || HasBackup(admTarget)
	if hasPrevDirs {
		if err := RollbackDir(dispTarget); err != nil {
			return s.failLocked(err)
		}
		if err := RollbackDir(admTarget); err != nil {
			return s.failLocked(err)
		}
		if update.CompareVersions(targetVer, s.cfg.CurrentVersion) <= 0 {
			_ = os.Remove(s.webMetaPath())
		} else {
			_ = s.writeWebMeta(webOverlayMeta{
				Version:         targetVer,
				PreviousVersion: prevMeta.Version,
				UpdatedAt:       s.now().UTC().Format(time.RFC3339),
				HasBackup:       HasBackup(dispTarget) || HasBackup(admTarget),
			})
		}
	} else {
		// First hot update had no prior overlay; clearing overlay restores bundled web assets.
		_ = os.RemoveAll(s.webOverlayRoot())
		targetVer = s.cfg.CurrentVersion
	}

	msg := fmt.Sprintf("前端已回滚至 %s，刷新页面即可生效", targetVer)
	if targetVer == "" {
		msg = "前端已回滚至内置版本，刷新页面即可生效"
	}
	s.snapshot.WebVersion = s.effectiveWebVersionLocked()
	s.snapshot.Progress = 100
	s.transitionLocked(update.StateSucceeded, msg)
	s.logf("WARN", msg)
	return s.snapshotViewLocked(), nil
}
