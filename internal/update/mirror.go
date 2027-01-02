package update

import (
	"net/url"
	"regexp"
	"strings"
)

var mirrorPrefix = regexp.MustCompile(`^https?://[a-zA-Z0-9._:\[\]-]+(/[a-zA-Z0-9._/-]*)?$`)

// MirrorSetting preserves the distinction between inheritance and direct downloads.
func MirrorSetting(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "":
		return "", true
	case "none", "off", "false", "0":
		return "off", true
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || !mirrorPrefix.MatchString(s) || len(s) > 512 {
		return "", false
	}
	return strings.TrimRight(s, "/") + "/", true
}
