package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"moshiro/internal/update"
)

const defaultUpdateTimeout = 10 * time.Minute

var (
	ErrNoUpdate       = errors.New("no update available")
	ErrContainerMode  = errors.New("container runtime must be updated by pulling a new image; call update_apply directly instead of update_download")
	ErrChecksumFailed = errors.New("sha256 checksum mismatch")
	ErrBusy           = errors.New("update operation already in progress")
	ErrNotDownloading = errors.New("no active download")
)

type Config struct {
	AutoUpdate      bool
	OnStableRelease func(string)
	CurrentVersion  string
	RuntimeMode     string
	BinaryPath      string
	BinaryName      string
	WebDir          string
	AdminWebDir     string
	DBPath          string
	ReleaseAPI      string
	Workers         int
	UpdateTimeout   time.Duration
	Client          *http.Client
	OnRestart       func()
	Now             func() time.Time
}

type Service struct {
	cfg    Config
	client *http.Client

	agentMirror      string
	mu               sync.Mutex
	logMu            sync.Mutex
	closed           bool
	busy             bool
	pauseRequested   bool
	cancelRequested  bool
	cancelFn         context.CancelFunc
	automaticTimer   *time.Timer
	watchdogTimer    *time.Timer
	snapshot         update.Snapshot
	downloadURL      string
	webDisplayURL    string
	webAdminURL      string
	checksumURL      string
	publishedAt      string
	downloadedPath   string
	webDisplayCached string
	webAdminCached   string
}

func New(cfg Config) *Service {
	if cfg.ReleaseAPI == "" {
		cfg.ReleaseAPI = defaultReleaseAPI
	}
	if cfg.BinaryName == "" {
		cfg.BinaryName = "moshiro-backend"
		if runtime.GOOS == "windows" {
			cfg.BinaryName += ".exe"
		}
	}
	if cfg.Workers <= 0 {
		cfg.Workers = defaultWorkers
	}
	if cfg.UpdateTimeout <= 0 {
		cfg.UpdateTimeout = defaultUpdateTimeout
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	s := &Service{
		cfg:    cfg,
		client: client,
		snapshot: update.Snapshot{
			State:          update.StateHealthy,
			StateLabel:     update.StateHealthy.Label(),
			CurrentVersion: cfg.CurrentVersion,
			HasBackup:      HasBackup(cfg.BinaryPath),
		},
	}
	s.mu.Lock()
	s.syncRuntimeMirrorsLocked()
	s.reconcileWebOverlayLocked()
	s.hydrateReleaseNotesLocked()
	if s.automaticEnabled() {
		s.automaticTimer = time.AfterFunc(time.Minute, s.automaticCheck)
	}
	if s.isContainerMode() {
		s.reconcileContainerStatusLocked(s.now())
	}
	s.mu.Unlock()
	return s
}

func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.automaticTimer != nil {
		s.automaticTimer.Stop()
	}
	s.stopWatchdogLocked()
	if s.cancelFn != nil {
		s.cancelFn()
	}
}

func (s *Service) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

func (s *Service) updateTimeout() time.Duration {
	if s.cfg.UpdateTimeout > 0 {
		return s.cfg.UpdateTimeout
	}
	return defaultUpdateTimeout
}

func (s *Service) stagingDir() string {
	return filepath.Join(filepath.Dir(s.cfg.BinaryPath), ".moshiro-update")
}

func (s *Service) triggerMode() string {
	if s.isContainerMode() {
		return "container"
	}
	return "native"
}

func (s *Service) automaticEnabled() bool {
	return s.cfg.AutoUpdate && s.cfg.RuntimeMode == "managed" && s.cfg.OnRestart != nil
}

func (s *Service) snapshotViewLocked() update.Snapshot {
	snap := s.snapshot
	snap.StateLabel = snap.State.Label()
	snap.AutomaticUpdateLabel = "未开启"
	if s.isContainerMode() {
		snap.AutomaticUpdateLabel = "由容器平台管理"
	} else if s.automaticEnabled() {
		snap.AutomaticUpdateLabel = "已开启，每 15 分钟检查一次"
	}
	snap.WebVersion = s.effectiveWebVersionLocked()
	if snap.UpdateScope != "" {
		snap.UpdateScopeLabel = update.ScopeLabel(snap.UpdateScope)
	}
	snap.TriggerMode = s.triggerMode()
	pullPolicy, imageMirror, ghMirror := s.loadMirrorPolicyConfig()
	snap.GithubMirror = ghMirror
	snap.AgentGithubMirror = s.agentMirror
	if s.isContainerMode() {
		snap.ContainerPullPolicy = pullPolicy
		snap.ContainerPullPolicyLabel = update.ContainerPullPolicyLabel(pullPolicy)
		snap.ContainerPullPolicyOptions = update.DefaultContainerPullPolicyOptions()
		snap.ContainerMirror = imageMirror
		snap.HasBackup = snap.HasBackup || s.hasContainerBackup() || s.hasWebBackup()
	} else {
		snap.HasBackup = HasBackup(s.cfg.BinaryPath) || s.hasWebBackup()
	}
	snap.HasLogs = s.hasLogs()
	snap.ChangelogCategories = update.DefaultChangelogCategories()
	return snap
}

func (s *Service) AgentGitHubMirror() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agentMirror
}

// GitHubMirror returns the active GitHub mirror prefix, or empty when disabled.
func (s *Service) GitHubMirror() string {
	return githubMirrorPrefix()
}

func (s *Service) Status() update.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isContainerMode() {
		s.reconcileContainerStatusLocked(s.now())
	}
	return s.snapshotViewLocked()
}

func (s *Service) Advisory() update.Advisory {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isWebOnlyUpdateLocked() || s.checksumURL == "" {
		return update.Advisory{Paused: s.snapshot.AgentsPaused}
	}
	return update.Advisory{
		TargetVersion: s.snapshot.TargetVersion,
		ReleaseURL:    s.snapshot.ReleaseURL,
		ChecksumURL:   s.checksumURL,
		PublishedAt:   s.publishedAt,
		Paused:        s.snapshot.AgentsPaused,
	}
}

func (s *Service) SetAgentsPaused(paused bool) update.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.AgentsPaused = paused
	s.snapshot.UpdatedAt = s.now().UTC().Format(time.RFC3339)
	if paused {
		s.snapshot.Message = "已暂停向 Agent 推送更新建议"
	} else {
		s.snapshot.Message = "已恢复向 Agent 推送更新建议"
	}
	return s.snapshotViewLocked()
}

func (s *Service) transitionLocked(next update.State, message string) {
	prev := s.snapshot.State
	if prev != "" && !update.CanTransition(prev, next) {
		s.logf("WARN", fmt.Sprintf("状态机非常规迁移: %s -> %s (%s)", prev, next, message))
	}
	now := s.now().UTC().Format(time.RFC3339)
	s.snapshot.State = next
	s.snapshot.StateLabel = next.Label()
	s.snapshot.Message = message
	s.snapshot.UpdatedAt = now
	if !next.IsActive() {
		s.snapshot.DeadlineAt = ""
	}
}

func (s *Service) Check(ctx context.Context) (update.Snapshot, error) {
	s.mu.Lock()
	if s.isContainerMode() {
		s.reconcileContainerStatusLocked(s.now())
		if s.snapshot.State.IsActive() {
			snap := s.snapshotViewLocked()
			s.mu.Unlock()
			return snap, ErrBusy
		}
	}
	if s.busy {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrBusy
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	rel, err := fetchLatestRelease(checkCtx, s.client, s.cfg.ReleaseAPI)
	if err != nil {
		s.mu.Lock()
		if errors.Is(err, context.Canceled) {
			s.logf("WARN", "检查更新请求已取消，保留当前状态")
			snap := s.snapshotViewLocked()
			s.mu.Unlock()
			return snap, err
		}
		s.transitionLocked(update.StateFailed, err.Error())
		s.logf("ERROR", "检查更新失败: "+err.Error())
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, err
	}
	now := s.now().UTC().Format(time.RFC3339)
	asset := assetName(runtime.GOOS, runtime.GOARCH)
	downloadURL, _ := findAsset(rel, asset)
	webDisplayURL, _ := findAsset(rel, "moshiro-web-display.tar.gz")
	webAdminURL, _ := findAsset(rel, "moshiro-web-admin.tar.gz")
	checksumURL, _ := findAsset(rel, "SHA256SUMS")

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshot.TargetVersion != rel.TagName || s.downloadURL != downloadURL || s.checksumURL != checksumURL || s.webDisplayURL != webDisplayURL || s.webAdminURL != webAdminURL {
		s.downloadedPath, s.webDisplayCached, s.webAdminCached = "", "", ""
	}
	s.snapshot.CheckedAt = now
	s.snapshot.TargetVersion = rel.TagName
	s.snapshot.ReleaseURL = rel.HTMLURL
	s.snapshot.ReleaseNotes = extractUserReleaseNotes(rel.Body)
	s.saveReleaseNotesLocked(rel.TagName, s.snapshot.ReleaseNotes, rel.HTMLURL)
	s.snapshot.AssetName = asset
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.downloadURL = downloadURL
	s.webDisplayURL = webDisplayURL
	s.webAdminURL = webAdminURL
	s.checksumURL = checksumURL
	s.publishedAt = rel.PublishedAt

	webOnly := rel.webOnly()
	s.snapshot.UpdateScope = update.ScopeFull
	if webOnly {
		s.snapshot.UpdateScope = update.ScopeWeb
		s.snapshot.AssetName = ""
	}
	s.snapshot.UpdateScopeLabel = update.ScopeLabel(s.snapshot.UpdateScope)
	var missing string
	switch {
	case strings.TrimSpace(rel.TagName) == "":
		missing = "版本号"
	case !webOnly && !s.isContainerMode() && downloadURL == "":
		missing = asset
	case (webOnly || !s.isContainerMode()) && checksumURL == "":
		missing = "SHA256SUMS"
	case !webOnly && !s.isContainerMode() && s.cfg.WebDir != "" && webDisplayURL == "":
		missing = "moshiro-web-display.tar.gz"
	case !webOnly && !s.isContainerMode() && s.cfg.AdminWebDir != "" && webAdminURL == "":
		missing = "moshiro-web-admin.tar.gz"
	}
	if missing != "" {
		s.downloadedPath, s.webDisplayCached, s.webAdminCached = "", "", ""
		s.downloadURL, s.webDisplayURL, s.webAdminURL, s.checksumURL = "", "", "", ""
		return s.failLocked(fmt.Errorf("发行包不完整，缺少 %s", missing))
	}
	if webOnly {
		if update.CompareVersions(rel.TagName, s.effectiveWebVersionLocked()) > 0 {
			hasCachedWeb := (webDisplayURL == "" || fileExists(s.webDisplayCached)) &&
				(webAdminURL == "" || fileExists(s.webAdminCached))
			if (s.webDisplayCached != "" || s.webAdminCached != "") && hasCachedWeb {
				s.snapshot.Progress = 100
				s.transitionLocked(update.StatePending, "前端资源已下载并校验完成，等待替换")
				return s.snapshotViewLocked(), nil
			}
			s.transitionLocked(update.StateAvailable, "发现前端热更新 "+rel.TagName)
			s.logf("INFO", fmt.Sprintf("检查更新: 发现前端热更新 %s（当前前端 %s）", rel.TagName, s.effectiveWebVersionLocked()))
		} else {
			s.transitionLocked(update.StateHealthy, "当前已是最新版本")
		}
		return s.snapshotViewLocked(), nil
	}

	if !s.isContainerMode() && s.downloadedPath != "" {
		if _, err := os.Stat(s.downloadedPath); err == nil && s.snapshot.TargetVersion == rel.TagName && update.CompareVersions(rel.TagName, s.cfg.CurrentVersion) > 0 {
			s.snapshot.Progress = 100
			s.transitionLocked(update.StatePending, "已下载并校验完成，等待安装")
			return s.snapshotViewLocked(), nil
		}
		s.downloadedPath = ""
	}

	if update.CompareVersions(rel.TagName, s.cfg.CurrentVersion) > 0 {
		s.transitionLocked(update.StateAvailable, "发现新版本 "+rel.TagName)
		s.logf("INFO", fmt.Sprintf("检查更新: 发现新版本 %s（当前 %s）", rel.TagName, s.cfg.CurrentVersion))
	} else {
		s.transitionLocked(update.StateHealthy, "当前已是最新版本")
	}
	if s.isContainerMode() {
		s.reconcileContainerStatusLocked(s.now())
	}
	return s.snapshotViewLocked(), nil
}

// StartDownload begins downloading and verifying the target release archive in the background.
// When complete it leaves the updater in StatePending so the operator decides when to install.
func (s *Service) StartDownload() (update.Snapshot, error) {
	s.mu.Lock()
	if s.isWebOnlyUpdateLocked() {
		defer s.mu.Unlock()
		return s.startWebDownloadLocked()
	}
	s.mu.Unlock()
	if s.isContainerMode() {
		return s.Status(), ErrContainerMode
	}
	s.mu.Lock()
	if s.busy {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrBusy
	}
	if s.downloadURL == "" || update.CompareVersions(s.snapshot.TargetVersion, s.cfg.CurrentVersion) <= 0 {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrNoUpdate
	}
	timeout := s.updateTimeout()
	deadline := s.now().UTC().Add(timeout)
	dlCtx, cancel := context.WithTimeout(context.Background(), timeout)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	dlURL := s.downloadURL
	csURL := s.checksumURL
	asset := s.snapshot.AssetName
	targetVersion := s.snapshot.TargetVersion
	s.transitionLocked(update.StateDownloading, "正在下载发行包")
	s.snapshot.DeadlineAt = deadline.Format(time.RFC3339)
	s.logf("INFO", fmt.Sprintf("开始下载发行包 %s (%s)", asset, targetVersion))
	snap := s.snapshotViewLocked()
	s.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.busy = false
			s.cancelFn = nil
			s.mu.Unlock()
		}()
		archivePath, err := s.downloadAndVerify(dlCtx, dlURL, csURL, asset)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.downloadedPath = archivePath
		s.snapshot.Progress = 100
		s.transitionLocked(update.StatePending, "已下载并校验完成，等待安装")
		s.logf("INFO", fmt.Sprintf("发行包 %s 校验完成，等待安装", asset))
		s.mu.Unlock()
	}()
	return snap, nil
}

// StartApply installs an already downloaded archive in the background, downloads and installs if needed,
// or immediately triggers a Quadlet container update when running in container mode.
func (s *Service) StartApply() (update.Snapshot, error) {
	return s.startApply("")
}

func (s *Service) startApply(automaticTarget string) (update.Snapshot, error) {
	s.mu.Lock()
	if automaticTarget != "" && !s.allowAutomaticLocked(automaticTarget) {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrNoUpdate
	}
	if s.isWebOnlyUpdateLocked() {
		defer s.mu.Unlock()
		return s.startWebApplyLocked()
	}
	if s.isContainerMode() {
		defer s.mu.Unlock()
		return s.startContainerApplyLocked()
	}
	if s.busy {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrBusy
	}
	if s.downloadURL == "" || update.CompareVersions(s.snapshot.TargetVersion, s.cfg.CurrentVersion) <= 0 {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrNoUpdate
	}
	timeout := s.updateTimeout()
	deadline := s.now().UTC().Add(timeout)
	dlCtx, cancel := context.WithTimeout(context.Background(), timeout)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	cached := s.downloadedPath
	dlURL := s.downloadURL
	webURL := s.webDisplayURL
	adminWebURL := s.webAdminURL
	csURL := s.checksumURL
	asset := s.snapshot.AssetName
	targetVersion := s.snapshot.TargetVersion
	hasCached := false
	if cached != "" {
		if _, err := os.Stat(cached); err == nil {
			hasCached = true
		}
	}
	if hasCached {
		s.transitionLocked(update.StateApplying, "正在准备安装文件")
	} else {
		s.transitionLocked(update.StateDownloading, "正在下载发行包")
	}
	s.snapshot.DeadlineAt = deadline.Format(time.RFC3339)
	s.logf("INFO", fmt.Sprintf("开始安装更新 %s -> %s（超时兜底: %s）", s.cfg.CurrentVersion, targetVersion, deadline.Format(time.RFC3339)))
	snap := s.snapshotViewLocked()
	s.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.busy = false
			s.cancelFn = nil
			s.mu.Unlock()
		}()
		archivePath := cached
		if !hasCached {
			var err error
			archivePath, err = s.downloadAndVerify(dlCtx, dlURL, csURL, asset)
			if err != nil {
				return
			}
		}
		_, _ = s.installArchive(dlCtx, archivePath, webURL, adminWebURL, csURL, targetVersion)
	}()
	return snap, nil
}

func (s *Service) downloadAndVerify(dlCtx context.Context, dlURL, csURL, asset string) (string, error) {
	stage := s.stagingDir()
	if err := os.MkdirAll(stage, 0o700); err != nil {
		_, err = s.fail(err)
		return "", err
	}
	archivePath := filepath.Join(stage, asset)
	gotSum, err := downloadResumable(dlCtx, s.client, dlURL, archivePath, s.cfg.Workers, func(done, total int64) {
		s.mu.Lock()
		s.snapshot.DownloadedBytes = done
		s.snapshot.TotalBytes = total
		if total > 0 {
			pct := int(done * 100 / total)
			if pct > 100 {
				pct = 100
			}
			s.snapshot.Progress = pct
		}
		s.mu.Unlock()
	})
	if err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pauseRequested {
			s.transitionLocked(update.StatePaused, "下载已暂停，可随时继续")
			s.logf("INFO", "下载已暂停")
			return "", err
		}
		if s.cancelRequested {
			cleanupDownload(archivePath)
			_ = os.RemoveAll(stage)
			s.downloadedPath = ""
			s.snapshot.Progress = 0
			s.snapshot.DownloadedBytes = 0
			s.snapshot.TotalBytes = 0
			s.transitionLocked(update.StateCancelled, "已取消下载")
			s.logf("INFO", "下载已取消")
			return "", err
		}
		if errors.Is(dlCtx.Err(), context.DeadlineExceeded) {
			cleanupDownload(archivePath)
			_ = os.RemoveAll(stage)
			s.downloadedPath = ""
			s.snapshot.Progress = 0
			s.snapshot.DownloadedBytes = 0
			s.snapshot.TotalBytes = 0
			msg := "下载超时（超过 10 分钟），已自动终止"
			s.transitionLocked(update.StateFailed, msg)
			s.logf("ERROR", msg+": "+err.Error())
			return "", err
		}
		s.transitionLocked(update.StateFailed, err.Error())
		s.logf("ERROR", "下载失败: "+err.Error())
		return "", err
	}
	if csURL != "" {
		wantSum, err := fetchExpectedChecksum(dlCtx, s.client, csURL, asset)
		if err != nil {
			_, err = s.fail(err)
			return "", err
		}
		if !strings.EqualFold(gotSum, wantSum) {
			cleanupDownload(archivePath)
			_ = os.Remove(archivePath)
			_, err = s.fail(fmt.Errorf("%w: got %s want %s", ErrChecksumFailed, gotSum, wantSum))
			return "", err
		}
	}
	return archivePath, nil
}

func (s *Service) prepareWebAsset(ctx context.Context, stage, url, csURL, assetName, targetDir, extractName string) error {
	if targetDir == "" || url == "" {
		return nil
	}
	archive := filepath.Join(stage, assetName)
	sum, err := downloadResumable(ctx, s.client, url, archive, s.cfg.Workers, nil)
	if err != nil {
		return err
	}
	if csURL != "" {
		want, err := fetchExpectedChecksum(ctx, s.client, csURL, assetName)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, want) {
			return fmt.Errorf("%w: %s got %s want %s", ErrChecksumFailed, assetName, sum, want)
		}
	}
	extracted := filepath.Join(stage, extractName)
	if err := extractDirTarGz(archive, extracted); err != nil {
		return err
	}
	if !dirHasIndex(extracted) {
		return fmt.Errorf("%s 缺少 index.html", assetName)
	}
	return nil
}

func (s *Service) autoRollbackNative(replacedWeb, replacedAdmin bool, cause error) (update.Snapshot, error) {
	s.mu.Lock()
	s.transitionLocked(update.StateRollingBack, "安装失败或超时，正在自动回退到上一版本")
	s.mu.Unlock()

	var rbErrs []string
	if replacedAdmin {
		if err := RollbackDir(s.cfg.AdminWebDir); err != nil {
			rbErrs = append(rbErrs, "admin-web: "+err.Error())
		}
	}
	if replacedWeb {
		if err := RollbackDir(s.cfg.WebDir); err != nil {
			rbErrs = append(rbErrs, "web: "+err.Error())
		}
	}
	// The new backend has not started. Restoring SQLite here would discard live writes.
	if err := RollbackBinary(s.cfg.BinaryPath); err != nil {
		rbErrs = append(rbErrs, "binary: "+err.Error())
	} else {
		ClearPendingUpdate(s.cfg.BinaryPath)
	}
	_ = os.RemoveAll(s.stagingDir())

	msg := "更新失败，已自动回退到上一版本: " + cause.Error()
	if errors.Is(cause, context.DeadlineExceeded) {
		msg = "更新超时（超过 10 分钟），已自动回退到上一版本"
	}
	if len(rbErrs) > 0 {
		msg += "（回退存在异常: " + strings.Join(rbErrs, "; ") + "）"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downloadedPath = ""
	s.transitionLocked(update.StateFailed, msg)
	s.logf("ERROR", msg)
	return s.snapshotViewLocked(), cause
}

func (s *Service) installArchive(ctx context.Context, archivePath, webURL, adminWebURL, csURL, targetVersion string) (update.Snapshot, error) {
	stage := s.stagingDir()
	s.mu.Lock()
	s.transitionLocked(update.StateApplying, "正在准备安装文件")
	s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return s.fail(err)
	}

	newBin := filepath.Join(stage, s.cfg.BinaryName)
	if err := extractBinary(archivePath, s.cfg.BinaryName, newBin); err != nil {
		return s.fail(err)
	}
	if err := s.prepareWebAsset(ctx, stage, webURL, csURL, "moshiro-web-display.tar.gz", s.cfg.WebDir, "web-display-new"); err != nil {
		return s.fail(fmt.Errorf("准备展示端失败: %w", err))
	}
	if err := s.prepareWebAsset(ctx, stage, adminWebURL, csURL, "moshiro-web-admin.tar.gz", s.cfg.AdminWebDir, "web-admin-new"); err != nil {
		return s.fail(fmt.Errorf("准备管理端失败: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return s.fail(err)
	}
	if s.cfg.DBPath != "" {
		if err := BackupSQLite(ctx, s.cfg.DBPath); err != nil {
			return s.fail(fmt.Errorf("backup database: %w", err))
		}
	}
	if err := ReplaceBinary(s.cfg.BinaryPath, newBin); err != nil {
		return s.fail(err)
	}
	if err := MarkPendingUpdate(s.cfg.BinaryPath, targetVersion); err != nil {
		return s.autoRollbackNative(false, false, err)
	}
	replacedWeb := s.cfg.WebDir != "" && webURL != ""
	replacedAdmin := s.cfg.AdminWebDir != "" && adminWebURL != ""
	if replacedWeb {
		if err := ReplaceDir(s.cfg.WebDir, filepath.Join(stage, "web-display-new")); err != nil {
			return s.autoRollbackNative(false, false, err)
		}
	}
	if replacedAdmin {
		if err := ReplaceDir(s.cfg.AdminWebDir, filepath.Join(stage, "web-admin-new")); err != nil {
			return s.autoRollbackNative(replacedWeb, false, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return s.autoRollbackNative(replacedWeb, replacedAdmin, err)
	}
	_ = os.RemoveAll(stage)

	s.mu.Lock()
	s.downloadedPath = ""
	s.snapshot.Progress = 100
	s.snapshot.PreviousVersion = s.cfg.CurrentVersion
	s.snapshot.HasBackup = HasBackup(s.cfg.BinaryPath)
	msg := fmt.Sprintf("已更新到 %s，即将自动重启", targetVersion)
	if s.cfg.OnRestart == nil {
		msg = fmt.Sprintf("已更新到 %s，重启进程后生效", targetVersion)
	}
	s.transitionLocked(update.StateSucceeded, msg)
	s.logf("INFO", msg)
	snap := s.snapshotViewLocked()
	onRestart := s.cfg.OnRestart
	s.mu.Unlock()
	if onRestart != nil {
		onRestart()
	}
	return snap, nil
}

func (s *Service) Apply(ctx context.Context) (update.Snapshot, error) {
	if s.isContainerMode() {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.startContainerApplyLocked()
	}
	s.mu.Lock()
	if s.busy {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrBusy
	}
	if s.downloadURL == "" || update.CompareVersions(s.snapshot.TargetVersion, s.cfg.CurrentVersion) <= 0 {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrNoUpdate
	}
	timeout := s.updateTimeout()
	deadline := s.now().UTC().Add(timeout)
	dlCtx, cancel := context.WithTimeout(ctx, timeout)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	dlURL := s.downloadURL
	webURL := s.webDisplayURL
	adminWebURL := s.webAdminURL
	csURL := s.checksumURL
	asset := s.snapshot.AssetName
	targetVersion := s.snapshot.TargetVersion
	s.transitionLocked(update.StateDownloading, "正在下载发行包")
	s.snapshot.DeadlineAt = deadline.Format(time.RFC3339)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.busy = false
		s.cancelFn = nil
		s.mu.Unlock()
	}()

	archivePath, err := s.downloadAndVerify(dlCtx, dlURL, csURL, asset)
	if err != nil {
		return s.Status(), err
	}
	return s.installArchive(dlCtx, archivePath, webURL, adminWebURL, csURL, targetVersion)
}

func (s *Service) Pause() (update.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy || s.cancelFn == nil {
		return s.snapshotViewLocked(), ErrNotDownloading
	}
	s.pauseRequested = true
	s.cancelFn()
	return s.snapshotViewLocked(), nil
}

func (s *Service) Resume(ctx context.Context) (update.Snapshot, error) {
	return s.Apply(ctx)
}

func (s *Service) Cancel() (update.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy && s.cancelFn != nil {
		s.cancelRequested = true
		s.cancelFn()
		return s.snapshotViewLocked(), nil
	}
	if s.isWebOnlyUpdateLocked() {
		_ = os.RemoveAll(s.webStagingDir())
		s.webDisplayCached = ""
		s.webAdminCached = ""
		s.snapshot.Progress = 0
		s.snapshot.DownloadedBytes = 0
		s.snapshot.TotalBytes = 0
		s.transitionLocked(update.StateCancelled, "已取消前端热更新")
		s.logf("INFO", "已取消前端热更新")
		return s.snapshotViewLocked(), nil
	}
	if s.isContainerMode() {
		return s.cancelContainerUpdateLocked()
	}
	stage := s.stagingDir()
	_ = os.RemoveAll(stage)
	s.downloadedPath = ""
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.transitionLocked(update.StateCancelled, "已取消下载")
	s.logf("INFO", "已取消下载")
	return s.snapshotViewLocked(), nil
}

func (s *Service) Rollback() (update.Snapshot, error) {
	s.mu.Lock()
	if s.hasWebOverlayActive() && s.hasWebBackup() {
		defer s.mu.Unlock()
		return s.rollbackWebHotUpdateLocked()
	}
	s.mu.Unlock()
	if s.isContainerMode() {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.startContainerRollbackLocked()
	}
	s.mu.Lock()
	if s.busy {
		snap := s.snapshotViewLocked()
		s.mu.Unlock()
		return snap, ErrBusy
	}
	s.busy = true
	s.transitionLocked(update.StateRollingBack, "正在回滚至上一版本")
	s.logf("WARN", "开始手动回滚至上一版本")
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	if err := RollbackBinary(s.cfg.BinaryPath); err != nil {
		return s.fail(err)
	}
	ClearPendingUpdate(s.cfg.BinaryPath)
	if err := RollbackDir(s.cfg.WebDir); err != nil {
		return s.fail(err)
	}
	if err := RollbackDir(s.cfg.AdminWebDir); err != nil {
		return s.fail(err)
	}
	if err := RollbackSQLite(s.cfg.DBPath); err != nil {
		return s.fail(fmt.Errorf("rollback database: %w", err))
	}

	s.mu.Lock()
	s.snapshot.HasBackup = HasBackup(s.cfg.BinaryPath)
	msg := "已恢复上一版本，即将自动重启"
	if s.cfg.OnRestart == nil {
		msg = "已恢复上一版本，重启进程后生效"
	}
	s.transitionLocked(update.StateSucceeded, msg)
	s.logf("INFO", msg)
	snap := s.snapshotViewLocked()
	onRestart := s.cfg.OnRestart
	s.mu.Unlock()
	if onRestart != nil {
		onRestart()
	}
	return snap, nil
}

func (s *Service) failLocked(err error) (update.Snapshot, error) {
	s.transitionLocked(update.StateFailed, err.Error())
	s.logf("ERROR", err.Error())
	return s.snapshotViewLocked(), err
}

func (s *Service) fail(err error) (update.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failLocked(err)
}
