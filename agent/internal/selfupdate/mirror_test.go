package selfupdate

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMirrorPolicy(t *testing.T) {
	t.Setenv("MOSHIRO_GITHUB_MIRROR", "off")
	var urls []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		urls = append(urls, r.URL.String())
		data := `{"tag_name":"v1.0.0"}`
		switch {
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			data = strings.Repeat("0", 64) + "  file.zip"
		case strings.HasSuffix(r.URL.Path, "/file.zip"):
			data = "archive"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	u := New(Config{GitHubMirror: "https://initial.example", HTTPClient: client, CurrentVersion: "v1.0.0"})
	ctx := t.Context()
	if err := u.CheckAndApply(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	u.SetSources("https://new.example", "https://new.example/")
	if err := u.CheckAndApply(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := u.fetchExpectedSHA256(ctx, "https://github.com/test/SHA256SUMS", "file.zip", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := u.downloadFile(ctx, "https://github.com/test/file.zip", filepath.Join(t.TempDir(), "file"), "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	u.SetSources("", "off")
	if err := u.CheckAndApply(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	u.SetSources("https://custom.example/api", "https://new.example/")
	if err := u.CheckAndApply(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://initial.example/https://api.github.com/", "https://new.example/https://api.github.com/", "https://new.example/https://github.com/", "https://new.example/https://github.com/", "https://api.github.com/", "https://custom.example/api/"}
	if len(urls) != len(want) {
		t.Fatal(urls)
	}
	for i, url := range urls {
		if !strings.HasPrefix(url, want[i]) {
			t.Fatalf("unexpected route %d: %s", i, url)
		}
	}
}

func TestMirrorReadTimeoutAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "github.com" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("direct"))}, nil
		}
		return srv.Client().Transport.RoundTrip(r)
	})}
	u := New(Config{GitHubMirror: srv.URL, HTTPClient: client, IdleTimeout: 200 * time.Millisecond})
	path := filepath.Join(t.TempDir(), "file")
	if _, err := u.downloadFile(t.Context(), "https://github.com/test/file.zip", path, "v1"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "direct" {
		t.Fatalf("partial file retained %s %v", b, err)
	}
}
func TestMirrorSlowStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 10 {
			w.Write([]byte("a"))
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()
	u := New(Config{GitHubMirror: srv.URL, HTTPClient: srv.Client(), IdleTimeout: 300 * time.Millisecond})
	if _, err := u.downloadFile(t.Context(), "https://github.com/test/file.zip", filepath.Join(t.TempDir(), "file"), "v1"); err != nil {
		t.Fatal(err)
	}
}
func TestMirrorErrors(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})}
	u := New(Config{GitHubMirror: "https://example.org", HTTPClient: client})
	_, err := u.fetchRelease(context.Background(), "v1")
	if err == nil || !strings.Contains(err.Error(), "查询版本（镜像）HTTP 404") || !strings.Contains(err.Error(), "查询版本（直连）HTTP 404") {
		t.Fatal(err)
	}
}
