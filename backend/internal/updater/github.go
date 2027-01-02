package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var devPRRefRe = regexp.MustCompile(`[（(]\s*PR\s*#\d+(?:[、,\s]+PR\s*#\d+)*\s*[）)]`)

// extractUserReleaseNotes strips download-link boilerplate and developer PR refs
// from a GitHub Release body so the admin modal displays clean user-facing notes.
func extractUserReleaseNotes(body string) string {
	raw := strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	if raw == "" {
		return ""
	}
	lines := strings.Split(raw, "\n")
	var out []string
	// Prefer content under "## 更新日志" or "## 更新说明" if present.
	foundNotesHeading := false
	inNotes := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## 更新日志" || trimmed == "## 更新说明" {
			foundNotesHeading = true
			inNotes = true
			continue
		}
		if inNotes && strings.HasPrefix(trimmed, "## ") {
			break
		}
		if inNotes {
			out = append(out, line)
		}
	}
	if !foundNotesHeading {
		skippingDownload := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "## 下载地址" || trimmed == "## 前端热更新产物" {
				skippingDownload = true
				continue
			}
			if skippingDownload && strings.HasPrefix(trimmed, "## ") {
				skippingDownload = false
			}
			if !skippingDownload {
				out = append(out, line)
			}
		}
	}
	cleaned := make([]string, 0, len(out))
	for _, line := range out {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "> 完整变更记录见") {
			continue
		}
		cleaned = append(cleaned, devPRRefRe.ReplaceAllString(line, ""))
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

const defaultReleaseAPI = "https://api.github.com/repos/PVPGOOD/moshiro/releases/latest"

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubRelease struct {
	TagName     string         `json:"tag_name"`
	HTMLURL     string         `json:"html_url"`
	Body        string         `json:"body"`
	PublishedAt string         `json:"published_at"`
	Assets      []releaseAsset `json:"assets"`
}

func assetName(goos, goarch string) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("moshiro-backend-%s-%s.%s", goos, goarch, ext)
}

func fetchLatestRelease(ctx context.Context, client *http.Client, endpoint string) (githubRelease, error) {
	res, _, err := doGETWithMirror(ctx, client, endpoint, func(req *http.Request) {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	})
	if err != nil {
		return githubRelease{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return githubRelease{}, fmt.Errorf("release check returned HTTP %d", res.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rel); err != nil {
		return githubRelease{}, err
	}
	return rel, nil
}

func fetchPreviousRelease(ctx context.Context, client *http.Client, latestEndpoint, targetTag, currentVersion string) (githubRelease, bool) {
	if !strings.HasSuffix(latestEndpoint, "/latest") {
		return githubRelease{}, false
	}
	listURL := strings.TrimSuffix(latestEndpoint, "/latest") + "?per_page=10"
	res, _, err := doGETWithMirror(ctx, client, listURL, func(req *http.Request) {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	})
	if err != nil || res.StatusCode != http.StatusOK {
		if res != nil {
			res.Body.Close()
		}
		return githubRelease{}, false
	}
	defer res.Body.Close()
	var list []githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&list); err != nil {
		return githubRelease{}, false
	}
	// If running an older version than targetTag, prefer the current version's release notes.
	if currentVersion != "" && currentVersion != targetTag {
		for _, r := range list {
			if r.TagName == currentVersion {
				return r, true
			}
		}
	}
	// Otherwise pick the first release immediately older than targetTag.
	seenTarget := false
	for _, r := range list {
		if r.TagName == targetTag {
			seenTarget = true
			continue
		}
		if seenTarget && r.TagName != "" {
			return r, true
		}
	}
	return githubRelease{}, false
}

func findAsset(rel githubRelease, name string) (string, bool) {
	for _, a := range rel.Assets {
		if a.Name == name && a.BrowserDownloadURL != "" {
			return a.BrowserDownloadURL, true
		}
	}
	return "", false
}

func fetchExpectedChecksum(ctx context.Context, client *http.Client, url, targetAsset string) (string, error) {
	res, _, err := doGETWithMirror(ctx, client, url, func(req *http.Request) {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	})
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksum fetch returned HTTP %d", res.StatusCode)
	}
	scanner := bufio.NewScanner(io.LimitReader(res.Body, 1<<20))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == targetAsset {
			return strings.ToLower(fields[0]), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("checksum entry missing for %s", targetAsset)
}

func extractBinary(archivePath, binaryName, dst string) error {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractFromZip(archivePath, binaryName, dst)
	}
	return extractFromTarGz(archivePath, binaryName, dst)
}

func extractFromTarGz(archivePath, binaryName, dst string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if filepath.Base(hdr.Name) == binaryName && hdr.Typeflag == tar.TypeReg {
			return writeExecutable(tr, dst)
		}
	}
	return fmt.Errorf("binary %s not found in archive", binaryName)
}

func extractFromZip(archivePath, binaryName, dst string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if filepath.Base(f.Name) == binaryName {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = writeExecutable(rc, dst)
			rc.Close()
			return err
		}
	}
	return fmt.Errorf("binary %s not found in archive", binaryName)
}

func extractDirTarGz(archivePath, dstDir string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.RemoveAll(dstDir); err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	cleanRoot := filepath.Clean(dstDir) + string(os.PathSeparator)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		rel := filepath.Clean(hdr.Name)
		if rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		target := filepath.Join(dstDir, rel)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanRoot) && filepath.Clean(target) != filepath.Clean(dstDir) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, io.LimitReader(tr, 64<<20))
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return nil
}

func writeExecutable(r io.Reader, dst string) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, io.LimitReader(r, 128<<20))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// Only the two standalone web archives and their checksum list form a web release.
func (r githubRelease) webOnly() bool {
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
