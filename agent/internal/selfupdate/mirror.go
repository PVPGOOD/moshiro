package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const defaultGitHubMirror = "https://gh.qwq.lu/"

func normalizeMirror(raw string) string {
	raw = strings.TrimSpace(raw)
	switch strings.ToLower(raw) {
	case "none", "off", "false", "0":
		return ""
	case "":
		return defaultGitHubMirror
	}
	if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		raw = "https://" + raw
	}
	return strings.TrimRight(raw, "/") + "/"
}

func initialMirror(raw string) string {
	if raw == "" {
		raw = os.Getenv("MOSHIRO_GITHUB_MIRROR")
	}
	return normalizeMirror(raw)
}

func isGitHubURL(rawURL string) bool {
	return strings.HasPrefix(rawURL, "https://api.github.com/") ||
		strings.HasPrefix(rawURL, "https://github.com/") ||
		strings.HasPrefix(rawURL, "https://objects.githubusercontent.com/")
}

type source struct{ label, url string }

func sources(raw, prefix string) []source {
	direct := source{"直连", raw}
	if prefix != "" && isGitHubURL(raw) && !strings.HasPrefix(raw, prefix) {
		return []source{{"镜像", prefix + raw}, direct}
	}
	return []source{direct}
}

// Retry the entire read, including truncated responses and invalid metadata.
func (u *Updater) fetch(ctx context.Context, raw, stage string, status Status, read func(idleReader, string) error) error {
	var failures []error
	for _, src := range sources(raw, u.cfg.GitHubMirror) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status.Message = stage + "（" + src.label + "）"
		u.emit(status)
		err := u.fetchOnce(ctx, src, read)
		if err == nil {
			return nil
		}
		failures = append(failures, fmt.Errorf("%s（%s）%w", stage, src.label, err))
		if ctx.Err() != nil || errors.Is(err, os.ErrPermission) {
			break
		}
	}
	return errors.Join(failures...)
}

type idleReader struct {
	io.Reader
	timer *time.Timer
	idle  time.Duration
	size  int64
}

func (r idleReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 {
		r.timer.Reset(r.idle)
	}
	return n, err
}

func (u *Updater) fetchOnce(ctx context.Context, src source, read func(idleReader, string) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	if strings.Contains(src.url, "https://api.github.com/") {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	timer := time.AfterFunc(u.cfg.IdleTimeout, func() { cancel(fmt.Errorf("连续 %s 未收到数据", u.cfg.IdleTimeout)) })
	defer timer.Stop()
	resp, err := u.cfg.HTTPClient.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		timer.Reset(u.cfg.IdleTimeout)
		err = read(idleReader{resp.Body, timer, u.cfg.IdleTimeout, resp.ContentLength}, src.label)
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}
