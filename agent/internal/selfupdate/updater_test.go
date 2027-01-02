package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCheckAndApplyWithMockRelease(t *testing.T) {
	newPayload := []byte("fake-moshiro-agent-binary-v0.5.0")
	var archiveBuf bytes.Buffer
	var assetName string
	if runtime.GOOS == "windows" {
		assetName = fmt.Sprintf("moshiro-agent-%s-%s.zip", runtime.GOOS, runtime.GOARCH)
		zw := zip.NewWriter(&archiveBuf)
		w, err := zw.Create("moshiro-agent.exe")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(newPayload)
		_ = zw.Close()
	} else {
		assetName = fmt.Sprintf("moshiro-agent-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
		gz := gzip.NewWriter(&archiveBuf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: "moshiro-agent", Mode: 0o755, Size: int64(len(newPayload))})
		_, _ = tw.Write(newPayload)
		_ = tw.Close()
		_ = gz.Close()
	}
	archiveBytes := archiveBuf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.5.0",
				"assets": []map[string]string{
					{"name": assetName, "browser_download_url": srv.URL + "/dl/" + assetName},
					{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/dl/SHA256SUMS"},
				},
			})
		case "/dl/" + assetName:
			_, _ = w.Write(archiveBytes)
		case "/dl/SHA256SUMS":
			_, _ = fmt.Fprintf(w, "%s  %s\n", sumHex, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "moshiro-agent")
	if err := os.WriteFile(binPath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	restarted := make(chan string, 1)
	var states []string
	upd := New(Config{
		CurrentVersion: "v0.4.0",
		APIBase:        srv.URL,
		BinaryPath:     binPath,
		HTTPClient:     srv.Client(),
		OnStatus: func(st Status) {
			states = append(states, st.State)
		},
		OnRestart: func(p string) {
			restarted <- p
		},
	})
	if err := upd.CheckAndApply(context.Background(), false, ""); err != nil {
		t.Fatalf("CheckAndApply: %v", err)
	}
	got, err := os.ReadFile(binPath)
	if err != nil || !bytes.Equal(got, newPayload) {
		t.Fatalf("binary not replaced: got=%q err=%v", got, err)
	}
	if _, err := os.Stat(binPath + ".prev"); err != nil {
		t.Fatalf("expected backup .prev binary: %v", err)
	}
	if len(states) == 0 || states[len(states)-1] != "succeeded" {
		t.Fatalf("unexpected status progression: %v", states)
	}
}

func TestWebOnlyReleaseSkipsAutomaticUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.7.25", "assets": []map[string]string{
			{"name": "moshiro-web-display.tar.gz", "browser_download_url": "https://example.com/display"},
			{"name": "moshiro-web-admin.tar.gz", "browser_download_url": "https://example.com/admin"},
			{"name": "SHA256SUMS", "browser_download_url": "https://example.com/sums"},
		}})
	}))
	defer srv.Close()
	var last Status
	u := New(Config{CurrentVersion: "v0.7.24", APIBase: srv.URL, HTTPClient: srv.Client(), OnStatus: func(st Status) { last = st }})
	if err := u.CheckAndApply(t.Context(), false, ""); err != nil || last.State != "idle" || last.TargetVersion != "" {
		t.Fatalf("latest: %+v %v", last, err)
	}
	if err := u.CheckAndApply(t.Context(), false, "v0.7.25"); err == nil || last.State != "failed" {
		t.Fatalf("explicit target: %+v %v", last, err)
	}
}
