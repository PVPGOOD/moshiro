package updater

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
)

const defaultGitHubMirror = "https://gh.qwq.lu/"

var (
	githubMirrorMu       sync.RWMutex
	githubMirrorOverride string
	githubMirrorHasSet   bool
)

func normalizeGitHubMirror(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return defaultGitHubMirror
	}
	switch strings.ToLower(s) {
	case "none", "off", "false", "0":
		return ""
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		s = "https://" + s
	}
	if !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

func setRuntimeGitHubMirror(raw string, explicit bool) {
	githubMirrorMu.Lock()
	defer githubMirrorMu.Unlock()
	githubMirrorHasSet = explicit
	if explicit {
		githubMirrorOverride = normalizeGitHubMirror(raw)
	} else {
		githubMirrorOverride = ""
	}
}

func githubMirrorPrefix() string {
	githubMirrorMu.RLock()
	hasSet := githubMirrorHasSet
	override := githubMirrorOverride
	githubMirrorMu.RUnlock()
	if hasSet {
		return override
	}
	raw := strings.TrimSpace(os.Getenv("MOSHIRO_GITHUB_MIRROR"))
	if raw == "" {
		return defaultGitHubMirror
	}
	return normalizeGitHubMirror(raw)
}

func isGitHubURL(rawURL string) bool {
	return strings.HasPrefix(rawURL, "https://api.github.com/") ||
		strings.HasPrefix(rawURL, "https://github.com/") ||
		strings.HasPrefix(rawURL, "https://objects.githubusercontent.com/")
}

func mirrorURL(rawURL string) string {
	prefix := githubMirrorPrefix()
	if prefix == "" || !isGitHubURL(rawURL) || strings.HasPrefix(rawURL, prefix) {
		return ""
	}
	return prefix + rawURL
}

func shouldFallbackStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

func doGETWithMirror(ctx context.Context, client *http.Client, rawURL string, setHeaders func(*http.Request)) (*http.Response, string, error) {
	tryOnce := func(target string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		if setHeaders != nil {
			setHeaders(req)
		}
		return client.Do(req)
	}

	res, err := tryOnce(rawURL)
	alt := mirrorURL(rawURL)
	if alt == "" || ctx.Err() != nil {
		return res, rawURL, err
	}
	if err == nil && !shouldFallbackStatus(res.StatusCode) {
		return res, rawURL, nil
	}
	if res != nil {
		res.Body.Close()
	}

	altRes, altErr := tryOnce(alt)
	if altErr != nil {
		if err != nil {
			return nil, rawURL, err
		}
		return nil, alt, altErr
	}
	return altRes, alt, nil
}
