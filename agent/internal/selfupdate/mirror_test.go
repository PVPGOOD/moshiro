package selfupdate

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMirrorFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("mirrored:" + r.URL.Path))
	}))
	defer srv.Close()

	t.Setenv("MOSHIRO_GITHUB_MIRROR", srv.URL+"/")

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "github.com" {
				return nil, io.EOF
			}
			return http.DefaultTransport.RoundTrip(r)
		}),
	}
	res, err := doGETWithMirror(context.Background(), client, "https://github.com/PVPGOOD/moshiro/releases/download/v0.6.3/SHA256SUMS", nil)
	if err != nil {
		t.Fatalf("expected mirror fallback to succeed, got %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "mirrored:/https://github.com/") {
		t.Fatalf("unexpected mirror body: %s", string(body))
	}

	if got := mirrorURL("https://example.com/file"); got != "" {
		t.Fatalf("non-github URL must not be mirrored, got %s", got)
	}
}
