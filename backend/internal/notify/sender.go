package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func ValidateURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid webhook URL")
	}
	return nil
}

func FormatText(msg Message) string {
	var b strings.Builder
	b.WriteString("[Moshiro] ")
	if msg.Title != "" {
		b.WriteString(msg.Title)
	} else if msg.Label != "" {
		b.WriteString(msg.Label)
	} else {
		b.WriteString(msg.Event)
	}
	if msg.Actor != "" {
		b.WriteString("\n操作者：")
		b.WriteString(msg.Actor)
	}
	if msg.Target != "" {
		b.WriteString("\n目标：")
		b.WriteString(msg.Target)
	}
	if msg.Detail != "" {
		b.WriteString("\n详情：")
		b.WriteString(msg.Detail)
	}
	if msg.IP != "" {
		b.WriteString("\nIP：")
		b.WriteString(msg.IP)
	}
	if msg.UA != "" {
		b.WriteString("\nUA：")
		b.WriteString(msg.UA)
	}
	if msg.RequestID != "" {
		b.WriteString("\n请求 ID：")
		b.WriteString(msg.RequestID)
	}
	if msg.AuditURL != "" {
		b.WriteString("\n审计：")
		b.WriteString(msg.AuditURL)
	}
	t := time.Now()
	if msg.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, msg.CreatedAt); err == nil {
			t = parsed
		}
	}
	bj := time.FixedZone("UTC+8", 8*3600)
	b.WriteString("\n时间：")
	b.WriteString(t.In(bj).Format("2006-01-02 15:04:05"))
	b.WriteString(" (UTC+8)")
	return b.String()
}

func Send(ctx context.Context, client *http.Client, cfg Config, msg Message) (int, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	if err := ValidateURL(cfg.URL); err != nil {
		return 0, err
	}
	if strings.TrimSpace(cfg.URL) == "" {
		return 0, fmt.Errorf("webhook URL is empty")
	}

	var body []byte
	var err error
	if cfg.Provider == ProviderShiroBot {
		body, err = json.Marshal(map[string]any{
			"text": FormatText(msg),
		})
	} else {
		if msg.Text == "" {
			msg.Text = FormatText(msg)
		}
		body, err = json.Marshal(msg)
	}
	if err != nil {
		return 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(cfg.URL), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	if cfg.Secret != "" {
		if cfg.Provider == ProviderShiroBot {
			req.Header.Set("Authorization", "Bearer "+cfg.Secret)
			req.Header.Set("X-Webhook-Token", cfg.Secret)
		} else {
			mac := hmac.New(sha256.New, []byte(cfg.Secret))
			mac.Write(body)
			req.Header.Set("X-Moshiro-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
	}

	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("webhook returned HTTP %d", res.StatusCode)
	}
	return res.StatusCode, nil
}
