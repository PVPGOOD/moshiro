package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moshiro/internal/update"
)

func buildWebTarGz(t *testing.T, indexHTML string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	data := []byte(indexHTML)
	if err := tw.WriteHeader(&tar.Header{
		Name: "index.html",
		Mode: 0o644,
		Size: int64(len(data)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestWebOnlyHotUpdateAndRollbackInContainerMode(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moshiro.db")
	bundledDisplay := filepath.Join(dir, "bundled-display")
	bundledAdmin := filepath.Join(dir, "bundled-admin")
	for _, d := range []string{bundledDisplay, bundledAdmin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "index.html"), []byte("bundled"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dispBytes, dispSum := buildWebTarGz(t, "<title>Display v0.8.1</title>")
	admBytes, admSum := buildWebTarGz(t, "<title>Admin v0.8.1</title>")

	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v0.8.1",
			HTMLURL: "https://example.com/releases/v0.8.1",
			Body:    "Web hot update",
			Assets: []releaseAsset{
				{Name: "moshiro-web-display.tar.gz", BrowserDownloadURL: serverURL + "/display.tar.gz"},
				{Name: "moshiro-web-admin.tar.gz", BrowserDownloadURL: serverURL + "/admin.tar.gz"},
				{Name: "SHA256SUMS", BrowserDownloadURL: serverURL + "/SHA256SUMS"},
			},
		})
	})
	mux.HandleFunc("/display.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(dispBytes)
	})
	mux.HandleFunc("/admin.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(admBytes)
	})
	mux.HandleFunc("/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(dispSum + "  moshiro-web-display.tar.gz\n" + admSum + "  moshiro-web-admin.tar.gz\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL

	svc := New(Config{
		CurrentVersion: "v0.8.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		WebDir:         bundledDisplay,
		AdminWebDir:    bundledAdmin,
		ReleaseAPI:     srv.URL + "/releases/latest",
		Client:         srv.Client(),
	})
	defer svc.Close()

	// Check detects web-only release.
	snap, err := svc.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateAvailable || snap.UpdateScope != update.ScopeWeb || snap.UpdateScopeLabel != "前端热更新" {
		t.Fatalf("unexpected web check snapshot: %+v", snap)
	}

	// Apply hot-updates both display and admin in-place without writing podman trigger!
	if _, err := svc.StartApply(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap = svc.Status()
		if !snap.State.IsActive() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if snap.State != update.StateSucceeded || snap.WebVersion != "v0.8.1" {
		t.Fatalf("expected succeeded web hot update, got %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(dir, containerTriggerFile)); !os.IsNotExist(err) {
		t.Fatalf("web-only hot update must not trigger container restart")
	}

	// ActiveWebDirs now serves the hot-updated directories.
	activeDisp, activeAdm := svc.ActiveWebDirs(bundledDisplay, bundledAdmin)
	gotDisp, _ := os.ReadFile(filepath.Join(activeDisp, "index.html"))
	gotAdm, _ := os.ReadFile(filepath.Join(activeAdm, "index.html"))
	if !strings.Contains(string(gotDisp), "Display v0.8.1") || !strings.Contains(string(gotAdm), "Admin v0.8.1") {
		t.Fatalf("unexpected active web contents: display=%q admin=%q", string(gotDisp), string(gotAdm))
	}

	// Rollback restores bundled web directories without restarting container.
	rbSnap, err := svc.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if rbSnap.State != update.StateSucceeded || rbSnap.WebVersion != "v0.8.0" {
		t.Fatalf("unexpected web rollback snapshot: %+v", rbSnap)
	}
	activeDisp, activeAdm = svc.ActiveWebDirs(bundledDisplay, bundledAdmin)
	if activeDisp != bundledDisplay || activeAdm != bundledAdmin {
		t.Fatalf("expected fallback to bundled dirs after rollback, got %q / %q", activeDisp, activeAdm)
	}

	// Re-apply v0.8.1, then simulate container upgrading to v0.9.0 -> stale overlay must auto-clear.
	if _, err := svc.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartApply(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !svc.Status().State.IsActive() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	upgraded := New(Config{
		CurrentVersion: "v0.9.0",
		RuntimeMode:    "container",
		DBPath:         dbPath,
		WebDir:         bundledDisplay,
		AdminWebDir:    bundledAdmin,
	})
	defer upgraded.Close()
	activeDisp, activeAdm = upgraded.ActiveWebDirs(bundledDisplay, bundledAdmin)
	if activeDisp != bundledDisplay || activeAdm != bundledAdmin {
		t.Fatalf("expected stale v0.8.1 overlay cleared after upgrade to v0.9.0, got %q / %q", activeDisp, activeAdm)
	}
}

func TestExtractUserReleaseNotes(t *testing.T) {
	body := `## 下载地址

> 下载对应平台发行包。

### Linux
- [amd64](https://example.com)

## 更新日志

> 本版本优化更新体验。

### 新增

- **热更新（PR #62、PR #64）**：免重启生效。

> 完整变更记录见 [CHANGELOG.md](https://example.com/CHANGELOG.md)
`
	got := extractUserReleaseNotes(body)
	if strings.Contains(got, "下载地址") || strings.Contains(got, "Linux") || strings.Contains(got, "完整变更记录见") || strings.Contains(got, "PR #62") {
		t.Fatalf("expected boilerplate and PR refs stripped, got:\n%s", got)
	}
	if !strings.Contains(got, "本版本优化更新体验") || !strings.Contains(got, "免重启生效") {
		t.Fatalf("expected user-facing notes preserved, got:\n%s", got)
	}
}
