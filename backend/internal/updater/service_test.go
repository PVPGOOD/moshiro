package updater

import (
	"archive/tar"
	"archive/zip"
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
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"moshiro/internal/update"
)

func TestCheckApplyRollback(t *testing.T) {
	dir := t.TempDir()
	binName := "moshiro-backend"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	target := filepath.Join(dir, binName)
	if err := os.WriteFile(target, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&archive)
		f, err := zw.Create(binName)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte("new-binary"))
		_ = zw.Close()
	} else {
		gz := gzip.NewWriter(&archive)
		tw := tar.NewWriter(gz)
		content := []byte("new-binary")
		if err := tw.WriteHeader(&tar.Header{Name: binName, Mode: 0755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	sumBytes := sha256.Sum256(archive.Bytes())
	sumHex := hex.EncodeToString(sumBytes[:])
	suffix := runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	if runtime.GOOS == "windows" {
		suffix = "windows-" + runtime.GOARCH + ".zip"
	}
	asset := "moshiro-backend-" + suffix
	display, displaySum := buildWebTarGz(t, "new-display")
	admin, adminSum := buildWebTarGz(t, "new-admin")
	displayDir, adminDir := filepath.Join(dir, "display"), filepath.Join(dir, "admin")
	for _, d := range []string{displayDir, adminDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "index.html"), []byte("old"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	var serverURL string
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v0.2.0",
			HTMLURL: "https://example.com/releases/v0.2.0",
			Assets: []releaseAsset{
				{Name: "moshiro-agent-" + suffix, BrowserDownloadURL: serverURL + "/agent"},
				{Name: asset, BrowserDownloadURL: serverURL + "/asset"},
				{Name: "moshiro-web-display.tar.gz", BrowserDownloadURL: serverURL + "/display"},
				{Name: "moshiro-web-admin.tar.gz", BrowserDownloadURL: serverURL + "/admin"},
				{Name: "SHA256SUMS", BrowserDownloadURL: serverURL + "/SHA256SUMS"},
			},
		})
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive.Bytes())
	})
	mux.HandleFunc("/display", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(display) })
	var corruptAdmin atomic.Bool
	mux.HandleFunc("/admin", func(w http.ResponseWriter, _ *http.Request) {
		if corruptAdmin.Load() {
			_, _ = w.Write(display)
			return
		}
		_, _ = w.Write(admin)
	})
	mux.HandleFunc("/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(sumHex + "  " + asset + "\n" + displaySum + "  moshiro-web-display.tar.gz\n" + adminSum + "  moshiro-web-admin.tar.gz\n"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	serverURL = server.URL

	svc := New(Config{
		CurrentVersion: "v0.1.2",
		RuntimeMode:    "direct",
		BinaryPath:     target, WebDir: displayDir, AdminWebDir: adminDir,
		BinaryName: binName,
		ReleaseAPI: server.URL + "/releases/latest",
		Client:     server.Client(),
	})

	snap, err := svc.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateAvailable || snap.TargetVersion != "v0.2.0" {
		t.Fatalf("unexpected check snapshot: %+v", snap)
	}
	if !svc.Advisory().NeedsUpdate("v0.1.2") {
		t.Fatal("expected advisory to indicate update needed")
	}

	corruptAdmin.Store(true)
	if bad, err := svc.Apply(t.Context()); err == nil || bad.State != update.StateFailed {
		t.Fatalf("accepted corrupt admin archive: %v", err)
	}
	if HasBackup(target) || HasBackup(displayDir) || fileExists(markerPath(target)) {
		t.Fatal("installation began before both web archives were verified")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "old-binary" {
		t.Fatalf("binary changed on preflight failure %v", err)
	}
	corruptAdmin.Store(false)
	snap, err = svc.Apply(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateSucceeded || !snap.HasBackup {
		t.Fatalf("unexpected apply snapshot: %+v", snap)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new-binary" {
		t.Fatalf("expected new-binary, got %q", string(got))
	}

	for d, want := range map[string]string{displayDir: "new-display", adminDir: "new-admin"} {
		b, err := os.ReadFile(filepath.Join(d, "index.html"))
		if err != nil || string(b) != want {
			t.Fatalf("web %s: %q %v", d, b, err)
		}
	}
	snap, err = svc.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != update.StateSucceeded {
		t.Fatalf("unexpected rollback snapshot: %+v", snap)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "old-binary" {
		t.Fatalf("expected old-binary after rollback, got %q", string(got))
	}

	if fileExists(markerPath(target)) {
		t.Fatal("rollback left pending marker")
	}
	for _, d := range []string{displayDir, adminDir} {
		b, err := os.ReadFile(filepath.Join(d, "index.html"))
		if err != nil || string(b) != "old" {
			t.Fatalf("web rollback %s: %q %v", d, b, err)
		}
	}
	svc.Close()
	restarted := make(chan struct{}, 1)
	managed := New(Config{AutoUpdate: true, CurrentVersion: "v0.1.2-5-gabcdef", RuntimeMode: "managed", WebDir: displayDir, AdminWebDir: adminDir, BinaryPath: target, BinaryName: binName, ReleaseAPI: server.URL + "/releases/latest", Client: server.Client(), OnRestart: func() { restarted <- struct{}{} }})
	defer managed.Close()
	managed.automaticTimer.Stop()
	managed.automaticCheck()
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatalf("no restart: %s", managed.Status().Message)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new-binary" {
		t.Fatal("automatic update failed")
	}
}

func TestAutomaticReleaseGuards(t *testing.T) {
	s := New(Config{BinaryPath: filepath.Join(t.TempDir(), "backend"), RuntimeMode: "managed", CurrentVersion: "v0.7.17-10-gabcdef", AutoUpdate: true, OnRestart: func() {}})
	defer s.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.State = update.StateAvailable
	s.snapshot.TargetVersion = "v0.7.18"
	s.downloadURL = "https://example.com/asset"
	if s.allowAutomaticLocked("v0.7.18") {
		t.Fatal("missing checksum")
	}
	s.checksumURL = "https://example.com/SHA256SUMS"
	if s.allowAutomaticLocked("v0.7.19") {
		t.Fatal("changed target")
	}
	if !s.allowAutomaticLocked("v0.7.18") || s.allowAutomaticLocked("v0.7.18") {
		t.Fatal("expected exactly one automatic attempt")
	}
	if update.CompareVersions("v0.7.17", s.cfg.CurrentVersion) != 0 || update.CompareVersions("v0.7.18", s.cfg.CurrentVersion) <= 0 {
		t.Fatal("incorrect development build baseline")
	}
}

func TestIncompleteReleaseCannotApply(t *testing.T) {
	asset := assetName(runtime.GOOS, runtime.GOARCH)
	for _, missing := range []string{asset, "SHA256SUMS", "moshiro-web-display.tar.gz", "moshiro-web-admin.tar.gz"} {
		t.Run(missing, func(t *testing.T) {
			rel := githubRelease{TagName: "v0.7.25"}
			for _, name := range []string{asset, "moshiro-agent-linux-amd64.tar.gz", "SHA256SUMS", "moshiro-web-display.tar.gz", "moshiro-web-admin.tar.gz"} {
				if name != missing {
					rel.Assets = append(rel.Assets, releaseAsset{Name: name, BrowserDownloadURL: "https://example.com/" + name})
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(rel) }))
			defer srv.Close()
			dir := t.TempDir()
			s := New(Config{CurrentVersion: "v0.7.24", BinaryPath: filepath.Join(dir, "backend"), WebDir: filepath.Join(dir, "display"), AdminWebDir: filepath.Join(dir, "admin"), ReleaseAPI: srv.URL})
			defer s.Close()
			snap, err := s.Check(t.Context())
			if err == nil || snap.State != update.StateFailed || snap.UpdateScope == update.ScopeWeb || s.Advisory().NeedsUpdate("v0.7.24") {
				t.Fatalf("incomplete release %v %v", snap.State, err)
			}
			if _, err := s.StartApply(); err != ErrNoUpdate {
				t.Fatalf("apply %v", err)
			}
		})
	}
}
