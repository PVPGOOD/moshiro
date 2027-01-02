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
		cfg.HTTPClient = &http.Client{Timeout: 2 * time.Minute}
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

func (u *Updater) SetAPIBase(base string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	if trimmed == "" {
		u.cfg.APIBase = DefaultAPIBase
	} else {
		u.cfg.APIBase = trimmed
	}
}

func (u *Updater) apiBase() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cfg.APIBase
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
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.run = false
		u.mu.Unlock()
	}()

	u.emit(Status{State: "checking", Progress: 5, TargetVersion: targetVersion, Message: "正在检查新版本"})

	rel, err := u.fetchRelease(ctx, targetVersion)
	if err != nil {
		u.emit(Status{State: "failed", Progress: 0, TargetVersion: targetVersion, Message: err.Error()})
		return err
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

	u.emit(Status{State: "downloading", Progress: 15, TargetVersion: rel.TagName, Message: "正在下载校验信息与安装包"})

	expectedHash, err := u.fetchExpectedSHA256(ctx, sumsURL, assetName)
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
	if strings.HasSuffix(assetName, ".zip") {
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
	base := strings.TrimRight(u.apiBase(), "/")
	endpoint := base + "/releases/latest"
	if v := strings.TrimSpace(targetVersion); v != "" {
		endpoint = base + "/releases/tags/" + v
	}
	resp, err := doGETWithMirror(ctx, u.cfg.HTTPClient, endpoint, func(req *http.Request) {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	})
	if err != nil {
		return releaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return releaseInfo{}, fmt.Errorf("release check HTTP %d", resp.StatusCode)
	}
	var rel releaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&rel); err != nil {
		return releaseInfo{}, err
	}
	if rel.TagName == "" {
		return releaseInfo{}, errors.New("release missing tag_name")
	}
	return rel, nil
}

func selectAssets(rel releaseInfo, goos, goarch string) (name, url, sumsURL string, err error) {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	preferred := []string{
		fmt.Sprintf("moshiro-agent-%s-%s%s", goos, goarch, ext),
		fmt.Sprintf("moshiro-%s-%s%s", goos, goarch, ext),
	}
	for _, a := range rel.Assets {
		if a.Name == "SHA256SUMS" {
			sumsURL = a.BrowserDownloadURL
		}
	}
	for _, want := range preferred {
		for _, a := range rel.Assets {
			if a.Name == want {
				name = a.Name
				url = a.BrowserDownloadURL
				break
			}
		}
		if url != "" {
			break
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

func (u *Updater) fetchExpectedSHA256(ctx context.Context, sumsURL, assetName string) (string, error) {
	resp, err := doGETWithMirror(ctx, u.cfg.HTTPClient, sumsURL, func(req *http.Request) {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download SHA256SUMS HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == assetName {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("checksum entry not found for %s", assetName)
}

func (u *Updater) downloadFile(ctx context.Context, downloadURL, dest, tag string) (string, error) {
	hash, err := u.downloadFileOnce(ctx, downloadURL, dest, tag)
	if err == nil || ctx.Err() != nil {
		return hash, err
	}
	alt := mirrorURL(downloadURL)
	if alt == "" {
		return "", err
	}
	return u.downloadFileOnce(ctx, alt, dest, tag)
}

func (u *Updater) downloadFileOnce(ctx context.Context, downloadURL, dest, tag string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := u.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download asset HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	total := resp.ContentLength
	var downloaded int64
	lastPct := 15
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return "", werr
			}
			_, _ = h.Write(buf[:n])
			downloaded += int64(n)
			if total > 0 {
				pct := 15 + int(downloaded*70/total)
				if pct >= lastPct+10 && pct <= 85 {
					lastPct = pct
					u.emit(Status{State: "downloading", Progress: pct, TargetVersion: tag, Message: "正在下载新版本"})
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
