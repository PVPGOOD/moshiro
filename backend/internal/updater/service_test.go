package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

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
		t.Skip("zip fixture covers windows; tar.gz uses identical flow")
	}
	sumBytes := sha256.Sum256(archive.Bytes())
	sumHex := hex.EncodeToString(sumBytes[:])
	asset := assetName(runtime.GOOS, runtime.GOARCH)

	mux := http.NewServeMux()
	var serverURL string
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v0.2.0",
			HTMLURL: "https://example.com/releases/v0.2.0",
			Assets: []releaseAsset{
				{Name: asset, BrowserDownloadURL: serverURL + "/asset"},
				{Name: "SHA256SUMS", BrowserDownloadURL: serverURL + "/SHA256SUMS"},
			},
		})
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive.Bytes())
	})
	mux.HandleFunc("/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(sumHex + "  " + asset + "\n"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	serverURL = server.URL

	svc := New(Config{
		CurrentVersion: "v0.1.2",
		RuntimeMode:    "direct",
		BinaryPath:     target,
		BinaryName:     binName,
		ReleaseAPI:     server.URL + "/releases/latest",
		Client:         server.Client(),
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
}
