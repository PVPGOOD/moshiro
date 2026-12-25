package updater

import (
	"context"
	"errors"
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

	// Direct EOF falls back to mirror.
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.github.com" {
				return nil, io.EOF
			}
			return http.DefaultTransport.RoundTrip(r)
		}),
	}
	res, used, err := doGETWithMirror(context.Background(), client, "https://api.github.com/repos/PVPGOOD/moshiro/releases/latest", nil)
	if err != nil {
		t.Fatalf("expected mirror fallback to succeed, got %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if !strings.HasPrefix(used, srv.URL+"/") || !strings.Contains(string(body), "mirrored:/https://api.github.com/") {
		t.Fatalf("unexpected mirror result: used=%s body=%s", used, string(body))
	}

	// Disabling mirror returns the original error.
	t.Setenv("MOSHIRO_GITHUB_MIRROR", "off")
	if _, _, err := doGETWithMirror(context.Background(), client, "https://api.github.com/repos/PVPGOOD/moshiro/releases/latest", nil); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF with mirror off, got %v", err)
	}
}
