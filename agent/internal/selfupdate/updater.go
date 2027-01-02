package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultAPIBase = "https://api.github.com/repos/PVPGOOD/moshiro"

type Status struct {
	State         string `json:"state"`
	Progress      int    `json:"progress"`
	TargetVersion string `json:"target_version,omitempty"`
	Message       string `json:"message,omitempty"`
}

type Config struct {
	CurrentVersion string
	APIBase        string
	GitHubMirror   string
	IdleTimeout    time.Duration
	BinaryPath     string
	HTTPClient     *http.Client
	OnStatus       func(Status)
	OnRestart      func(exePath string)
}

type Updater struct {
	cfg Config
	mu  sync.Mutex
	run bool
}

func New(cfg Config) *Updater {
	if strings.TrimSpace(cfg.APIBase) == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	cfg.GitHubMirror = initialMirror(cfg.GitHubMirror)
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 45 * time.Second
	}
	if cfg.BinaryPath == "" {
		cfg.BinaryPath, _ = os.Executable()
	}
	if cfg.OnRestart == nil {
		cfg.OnRestart = func(exePath string) {
			// Windows 登录任务按失败重启策略重新载入已替换的程序。
			if os.Getenv("MOSHIRO_SUPERVISED") == "task" {
				os.Exit(1)
			}
			// When supervised by systemd (or MOSHIRO_SUPERVISED=1), exit cleanly so the
			// supervisor restarts the updated binary in-place instead of spawning a duplicate.
			if os.Getenv("INVOCATION_ID") != "" || os.Getenv("MOSHIRO_SUPERVISED") == "1" {
				os.Exit(0)
			}
			_ = restartDetached(exePath)
			os.Exit(0)
		}
	}
	return &Updater{cfg: cfg}
}

func (u *Updater) SetSources(base, mirror string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if mirror != "" {
		u.cfg.GitHubMirror = normalizeMirror(mirror)
	}
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	// A GitHub proxy prefix cannot serve /releases directly.
	if trimmed == "" || trimmed == strings.TrimRight(u.cfg.GitHubMirror, "/") || trimmed == strings.TrimRight(defaultGitHubMirror, "/") {
		u.cfg.APIBase = DefaultAPIBase
	} else {
		u.cfg.APIBase = trimmed
	}
}

func (u *Updater) emit(st Status) {
	if u.cfg.OnStatus != nil {
		u.cfg.OnStatus(st)
	}
}

type releaseInfo struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// CheckAndApply checks GitHub Releases directly from the Agent, downloads & verifies SHA-256,
// atomically swaps the binary, and restarts when an update is available (or forced).
func (u *Updater) CheckAndApply(ctx context.Context, force bool, targetVersion string) error {
	u.mu.Lock()
	if u.run {
		u.mu.Unlock()
		return errors.New("update already in progress")
	}
	u.run = true
	job := Updater{cfg: u.cfg}
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.run = false
		u.mu.Unlock()
	}()

	// Freeze the API and mirror for the whole download and verification.
	return job.apply(ctx, force, targetVersion)
}

func (u *Updater) apply(ctx context.Context, force bool, targetVersion string) error {
	rel, err := u.fetchRelease(ctx, targetVersion)
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: targetVersion, Message: err.Error()})
		return err
	}
	if targetVersion == "" && rel.webOnly() {
		u.emit(Status{State: "idle", Message: "本次仅发布前端资源，未更新 Agent"})
		return nil
	}
	if !force && !isNewerVersion(u.cfg.CurrentVersion, rel.TagName) {
		u.emit(Status{State: "up_to_date", Progress: 100, TargetVersion: rel.TagName, Message: "当前已是最新版本"})
		return nil
	}

	assetName, assetURL, sumsURL, err := selectAssets(rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}

	expectedHash, err := u.fetchExpectedSHA256(ctx, sumsURL, assetName, rel.TagName)
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}

	tmpDir, err := os.MkdirTemp("", "moshiro-agent-upd-*")
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, assetName)
	actualHash, err := u.downloadFile(ctx, assetURL, archivePath, rel.TagName)
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}
	if !strings.EqualFold(actualHash, expectedHash) {
		err := fmt.Errorf("SHA-256 mismatch: expected %s, got %s", expectedHash, actualHash)
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}

	u.emit(Status{State: "applying", Progress: 88, TargetVersion: rel.TagName, Message: "校验通过，正在替换程序"})

	binName := "moshiro-agent"
	if runtime.GOOS == "windows" {
		binName = "moshiro-agent.exe"
	}
	extractedPath := filepath.Join(tmpDir, binName)
	if runtime.GOOS == "windows" {
		err = extractFromZip(archivePath, binName, extractedPath)
	} else {
		err = extractFromTarGz(archivePath, binName, extractedPath)
	}
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}

	if err := swapBinary(u.cfg.BinaryPath, extractedPath); err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: rel.TagName, Message: err.Error()})
		return err
	}

	u.emit(Status{State: "succeeded", Progress: 100, TargetVersion: rel.TagName, Message: "更新已就绪，正在重启"})
	go func() {
		time.Sleep(400 * time.Millisecond)
		u.cfg.OnRestart(u.cfg.BinaryPath)
	}()
	return nil
}

func (u *Updater) fetchRelease(ctx context.Context, targetVersion string) (releaseInfo, error) {
	base := strings.TrimRight(u.cfg.APIBase, "/")
	endpoint := base + "/releases/latest"
	if v := strings.TrimSpace(targetVersion); v != "" {
		endpoint = base + "/releases/tags/" + v
	}
	var rel releaseInfo
	err := u.fetch(ctx, endpoint, "查询版本", Status{State: "checking", Progress: 5, TargetVersion: targetVersion}, func(r idleReader, _ string) error {
		var next releaseInfo
		if err := json.NewDecoder(io.LimitReader(r, 512*1024)).Decode(&next); err != nil {
			return err
		}
		if next.TagName == "" || targetVersion != "" && next.TagName != strings.TrimSpace(targetVersion) {
			return errors.New("版本信息不匹配")
		}
		rel = next
		return nil
	})
	return rel, err
}

func selectAssets(rel releaseInfo, goos, goarch string) (name, url, sumsURL string, err error) {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	want := fmt.Sprintf("moshiro-agent-%s-%s%s", goos, goarch, ext)
	for _, a := range rel.Assets {
		switch a.Name {
		case "SHA256SUMS":
			sumsURL = a.BrowserDownloadURL
		case want:
			name, url = a.Name, a.BrowserDownloadURL
		}
	}
	if url == "" {
		return "", "", "", fmt.Errorf("no release asset found for %s/%s", goos, goarch)
	}
	if sumsURL == "" {
		return "", "", "", errors.New("release missing SHA256SUMS")
	}
	return name, url, sumsURL, nil
}

func (u *Updater) fetchExpectedSHA256(ctx context.Context, sumsURL, assetName, tag string) (string, error) {
	var hash string
	err := u.fetch(ctx, sumsURL, "下载校验文件", Status{State: "downloading", Progress: 10, TargetVersion: tag}, func(r idleReader, _ string) error {
		body, err := io.ReadAll(io.LimitReader(r, 64*1024))
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(body), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == assetName {
				if b, err := hex.DecodeString(fields[0]); err != nil || len(b) != sha256.Size {
					return errors.New("校验值格式无效")
				}
				hash = fields[0]
				return nil
			}
		}
		return fmt.Errorf("缺少 %s 的校验值", assetName)
	})
	return hash, err
}

func (u *Updater) downloadFile(ctx context.Context, downloadURL, dest, tag string) (string, error) {
	var hash string
	err := u.fetch(ctx, downloadURL, "下载安装包", Status{State: "downloading", Progress: 15, TargetVersion: tag}, func(r idleReader, label string) error {
		var err error
		hash, err = u.saveArchive(r, dest, tag, label)
		return err
	})
	return hash, err
}

func (u *Updater) saveArchive(r idleReader, dest, tag, label string) (string, error) {
	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	total := r.size
	const maxArchiveBytes = 256 << 20
	if total > maxArchiveBytes {
		return "", errors.New("安装包过大")
	}
	var downloaded int64
	lastPct := 15
	buf := make([]byte, 32*1024)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if downloaded+int64(n) > maxArchiveBytes {
				return "", errors.New("安装包过大")
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return "", werr
			}
			_, _ = h.Write(buf[:n])
			downloaded += int64(n)
			if total > 0 {
				pct := 15 + int(downloaded*70/total)
				if pct >= lastPct+10 && pct <= 85 {
					lastPct = pct
					u.emit(Status{State: "downloading", Progress: pct, TargetVersion: tag, Message: "下载安装包（" + label + "）"})
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractFromTarGz(archivePath, targetBase, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) == targetBase {
			out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
	}
	return fmt.Errorf("binary %s not found in archive", targetBase)
}

func extractFromZip(archivePath, targetBase, destPath string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if filepath.Base(f.Name) != targetBase {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return fmt.Errorf("binary %s not found in zip", targetBase)
}

func swapBinary(currentPath, newPath string) error {
	if currentPath == "" {
		return errors.New("binary path is empty")
	}
	dir := filepath.Dir(currentPath)
	staged := filepath.Join(dir, filepath.Base(currentPath)+".new")
	backup := currentPath + ".prev"

	// Copy into same directory so rename is atomic on the same filesystem.
	if err := copyFile(newPath, staged, 0o755); err != nil {
		return err
	}
	_ = os.Remove(backup)
	if _, err := os.Stat(currentPath); err == nil {
		if err := os.Rename(currentPath, backup); err != nil {
			_ = os.Remove(staged)
			return err
		}
	}
	if err := os.Rename(staged, currentPath); err != nil {
		_ = os.Rename(backup, currentPath)
		return err
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func isNewerVersion(current, target string) bool {
	c := strings.TrimSpace(current)
	t := strings.TrimSpace(target)
	if t == "" || c == t {
		return false
	}
	if c == "" || c == "dev" {
		// Dev builds skip silent auto-update unless forced.
		return false
	}
	cv, ok1 := parseSemver(c)
	tv, ok2 := parseSemver(t)
	if !ok1 || !ok2 {
		return c != t
	}
	for i := 0; i < 3; i++ {
		if tv[i] != cv[i] {
			return tv[i] > cv[i]
		}
	}
	return false
}

func parseSemver(v string) ([3]int, bool) {
	v = strings.TrimPrefix(v, "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// Only the two standalone web archives and their checksum list form a web release.
func (r releaseInfo) webOnly() bool {
	if len(r.Assets) != 3 {
		return false
	}
	var display, admin, sums bool
	for _, a := range r.Assets {
		if a.BrowserDownloadURL == "" {
			return false
		}
		switch a.Name {
		case "moshiro-web-display.tar.gz":
			display = true
		case "moshiro-web-admin.tar.gz":
			admin = true
		case "SHA256SUMS":
			sums = true
		}
	}
	return display && admin && sums
}
