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

var (
	ErrNoUpdate       = errors.New("no update available")
	ErrContainerMode  = errors.New("container runtime must be updated by pulling a new image")
	ErrChecksumFailed = errors.New("sha256 checksum mismatch")
	ErrBusy           = errors.New("update operation already in progress")
	ErrNotDownloading = errors.New("no active download")
)

type Config struct {
	CurrentVersion string
	RuntimeMode    string
	BinaryPath     string
	BinaryName     string
	WebDir         string
	ReleaseAPI     string
	Workers        int
	Client         *http.Client
	OnRestart      func()
}

type Service struct {
	cfg    Config
	client *http.Client

	mu              sync.Mutex
	busy            bool
	pauseRequested  bool
	cancelRequested bool
	cancelFn        context.CancelFunc
	snapshot        update.Snapshot
	downloadURL     string
	webDisplayURL   string
	checksumURL     string
	publishedAt     string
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
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &Service{
		cfg:    cfg,
		client: client,
		snapshot: update.Snapshot{
			State:          update.StateHealthy,
			StateLabel:     update.StateHealthy.Label(),
			CurrentVersion: cfg.CurrentVersion,
			HasBackup:      HasBackup(cfg.BinaryPath),
		},
	}
}

func (s *Service) stagingDir() string {
	return filepath.Join(filepath.Dir(s.cfg.BinaryPath), ".moshiro-update")
}

func (s *Service) Status() update.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.snapshot
	snap.StateLabel = snap.State.Label()
	snap.HasBackup = HasBackup(s.cfg.BinaryPath)
	return snap
}

func (s *Service) Advisory() update.Advisory {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	s.snapshot.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if paused {
		s.snapshot.Message = "已暂停向 Agent 推送更新建议"
	} else {
		s.snapshot.Message = "已恢复向 Agent 推送更新建议"
	}
	return s.snapshot
}

func (s *Service) setState(next update.State, message string) {
	now := time.Now().UTC().Format(time.RFC3339)
	s.snapshot.State = next
	s.snapshot.StateLabel = next.Label()
	s.snapshot.Message = message
	s.snapshot.UpdatedAt = now
}

func (s *Service) Check(ctx context.Context) (update.Snapshot, error) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return s.Status(), ErrBusy
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	rel, err := fetchLatestRelease(ctx, s.client, s.cfg.ReleaseAPI)
	if err != nil {
		s.mu.Lock()
		s.setState(update.StateFailed, err.Error())
		snap := s.snapshot
		s.mu.Unlock()
		return snap, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	asset := assetName(runtime.GOOS, runtime.GOARCH)
	downloadURL, _ := findAsset(rel, asset)
	webDisplayURL, _ := findAsset(rel, "moshiro-web-display.tar.gz")
	checksumURL, _ := findAsset(rel, "SHA256SUMS")

	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.CheckedAt = now
	s.snapshot.TargetVersion = rel.TagName
	s.snapshot.ReleaseURL = rel.HTMLURL
	s.snapshot.ReleaseNotes = strings.TrimSpace(rel.Body)
	s.snapshot.AssetName = asset
	s.snapshot.HasBackup = HasBackup(s.cfg.BinaryPath)
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.downloadURL = downloadURL
	s.webDisplayURL = webDisplayURL
	s.checksumURL = checksumURL
	s.publishedAt = rel.PublishedAt

	if update.CompareVersions(rel.TagName, s.cfg.CurrentVersion) > 0 {
		s.setState(update.StateAvailable, "发现新版本 "+rel.TagName)
	} else {
		s.setState(update.StateHealthy, "当前已是最新版本")
	}
	return s.snapshot, nil
}

func (s *Service) Apply(ctx context.Context) (update.Snapshot, error) {
	if s.cfg.RuntimeMode == "container" {
		return s.Status(), ErrContainerMode
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return s.Status(), ErrBusy
	}
	if s.downloadURL == "" || update.CompareVersions(s.snapshot.TargetVersion, s.cfg.CurrentVersion) <= 0 {
		s.mu.Unlock()
		return s.Status(), ErrNoUpdate
	}
	dlCtx, cancel := context.WithCancel(ctx)
	s.busy = true
	s.pauseRequested = false
	s.cancelRequested = false
	s.cancelFn = cancel
	dlURL := s.downloadURL
	webURL := s.webDisplayURL
	csURL := s.checksumURL
	asset := s.snapshot.AssetName
	targetVersion := s.snapshot.TargetVersion
	s.setState(update.StateDownloading, "正在下载发行包")
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.busy = false
		s.cancelFn = nil
		s.mu.Unlock()
	}()

	stage := s.stagingDir()
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return s.fail(err)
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
			s.setState(update.StatePaused, "下载已暂停，可随时继续")
			return s.snapshot, nil
		}
		if s.cancelRequested {
			cleanupDownload(archivePath)
			_ = os.RemoveAll(stage)
			s.snapshot.Progress = 0
			s.snapshot.DownloadedBytes = 0
			s.snapshot.TotalBytes = 0
			s.setState(update.StateCancelled, "已取消下载")
			return s.snapshot, nil
		}
		s.setState(update.StateFailed, err.Error())
		return s.snapshot, err
	}

	if csURL != "" {
		wantSum, err := fetchExpectedChecksum(ctx, s.client, csURL, asset)
		if err != nil {
			return s.fail(err)
		}
		if !strings.EqualFold(gotSum, wantSum) {
			cleanupDownload(archivePath)
			_ = os.Remove(archivePath)
			return s.fail(fmt.Errorf("%w: got %s want %s", ErrChecksumFailed, gotSum, wantSum))
		}
	}

	s.mu.Lock()
	s.setState(update.StateApplying, "正在替换二进制")
	s.mu.Unlock()

	newBin := filepath.Join(stage, s.cfg.BinaryName)
	if err := extractBinary(archivePath, s.cfg.BinaryName, newBin); err != nil {
		return s.fail(err)
	}
	if err := ReplaceBinary(s.cfg.BinaryPath, newBin); err != nil {
		return s.fail(err)
	}
	_ = MarkPendingUpdate(s.cfg.BinaryPath, targetVersion)
	if s.cfg.WebDir != "" && webURL != "" {
		webArchive := filepath.Join(stage, "moshiro-web-display.tar.gz")
		webSum, err := downloadResumable(ctx, s.client, webURL, webArchive, s.cfg.Workers, nil)
		if err != nil {
			return s.fail(err)
		}
		if csURL != "" {
			wantWeb, err := fetchExpectedChecksum(ctx, s.client, csURL, "moshiro-web-display.tar.gz")
			if err == nil && !strings.EqualFold(webSum, wantWeb) {
				return s.fail(fmt.Errorf("%w: web-display got %s want %s", ErrChecksumFailed, webSum, wantWeb))
			}
		}
		newWeb := filepath.Join(stage, "web-display-new")
		if err := extractDirTarGz(webArchive, newWeb); err != nil {
			return s.fail(err)
		}
		if err := ReplaceDir(s.cfg.WebDir, newWeb); err != nil {
			return s.fail(err)
		}
	}
	_ = os.RemoveAll(stage)

	s.mu.Lock()
	s.snapshot.Progress = 100
	s.snapshot.PreviousVersion = s.cfg.CurrentVersion
	s.snapshot.HasBackup = HasBackup(s.cfg.BinaryPath)
	msg := fmt.Sprintf("已更新到 %s，即将自动重启", targetVersion)
	if s.cfg.OnRestart == nil {
		msg = fmt.Sprintf("已更新到 %s，重启进程后生效", targetVersion)
	}
	s.setState(update.StateSucceeded, msg)
	snap := s.snapshot
	onRestart := s.cfg.OnRestart
	s.mu.Unlock()
	if onRestart != nil {
		onRestart()
	}
	return snap, nil
}

func (s *Service) Pause() (update.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy || s.cancelFn == nil {
		return s.snapshot, ErrNotDownloading
	}
	s.pauseRequested = true
	s.cancelFn()
	return s.snapshot, nil
}

func (s *Service) Resume(ctx context.Context) (update.Snapshot, error) {
	return s.Apply(ctx)
}

func (s *Service) Cancel() (update.Snapshot, error) {
	s.mu.Lock()
	if s.busy && s.cancelFn != nil {
		s.cancelRequested = true
		s.cancelFn()
		snap := s.snapshot
		s.mu.Unlock()
		return snap, nil
	}
	stage := s.stagingDir()
	_ = os.RemoveAll(stage)
	s.snapshot.Progress = 0
	s.snapshot.DownloadedBytes = 0
	s.snapshot.TotalBytes = 0
	s.setState(update.StateCancelled, "已取消下载")
	snap := s.snapshot
	s.mu.Unlock()
	return snap, nil
}

func (s *Service) Rollback() (update.Snapshot, error) {
	if s.cfg.RuntimeMode == "container" {
		return s.Status(), ErrContainerMode
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return s.Status(), ErrBusy
	}
	s.busy = true
	s.setState(update.StateRollingBack, "正在回滚至上一版本")
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	if err := RollbackBinary(s.cfg.BinaryPath); err != nil {
		return s.fail(err)
	}
	if err := RollbackDir(s.cfg.WebDir); err != nil {
		return s.fail(err)
	}

	s.mu.Lock()
	s.snapshot.HasBackup = HasBackup(s.cfg.BinaryPath)
	msg := "已恢复上一版本，即将自动重启"
	if s.cfg.OnRestart == nil {
		msg = "已恢复上一版本，重启进程后生效"
	}
	s.setState(update.StateSucceeded, msg)
	snap := s.snapshot
	onRestart := s.cfg.OnRestart
	s.mu.Unlock()
	if onRestart != nil {
		onRestart()
	}
	return snap, nil
}

func (s *Service) fail(err error) (update.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setState(update.StateFailed, err.Error())
	return s.snapshot, err
}
