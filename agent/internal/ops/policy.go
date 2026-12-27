package ops

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"moshiro-agent/internal/telemetry"
)

var validPkgRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.+:_-]{0,127}$`)

// Canonical alias table lets external MCP callers pass logical names like "openssh"
// regardless of whether the target node uses apt, apk, dnf, zypper, pacman, or opkg.
var pkgAliases = map[string]map[string]string{
	"openssh": {
		"apt":    "openssh-server",
		"dnf":    "openssh-server",
		"yum":    "openssh-server",
		"zypper": "openssh-server",
		"opkg":   "openssh-server",
		"apk":    "openssh",
		"pacman": "openssh",
	},
	"sshd": {
		"apt":    "openssh-server",
		"dnf":    "openssh-server",
		"yum":    "openssh-server",
		"zypper": "openssh-server",
		"opkg":   "openssh-server",
		"apk":    "openssh",
		"pacman": "openssh",
	},
	"ca-certs": {
		"apt":    "ca-certificates",
		"apk":    "ca-certificates",
		"dnf":    "ca-certificates",
		"yum":    "ca-certificates",
		"zypper": "ca-certificates",
		"opkg":   "ca-bundle",
		"pacman": "ca-certificates",
	},
}

// ValidatePackageName strictly rejects shell metacharacters, flags, and path traversal.
func ValidatePackageName(name string) bool {
	return validPkgRe.MatchString(name)
}

// ResolvePackageName maps logical aliases (e.g. "openssh") to the distro's native package name.
func ResolvePackageName(pkgManager, name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("empty package name")
	}
	low := strings.ToLower(trimmed)
	if byPM, ok := pkgAliases[low]; ok {
		if mapped, ok2 := byPM[pkgManager]; ok2 {
			return mapped, nil
		}
	}
	if !ValidatePackageName(trimmed) {
		return "", fmt.Errorf("invalid package name: %q", trimmed)
	}
	return trimmed, nil
}

// ResolveAndValidatePackages validates every requested package and checks the local allowlist if set.
func ResolveAndValidatePackages(pkgManager string, requested, allowlist []string) ([]string, error) {
	out := make([]string, 0, len(requested))
	seen := make(map[string]bool, len(requested))
	for _, raw := range requested {
		pkg, err := ResolvePackageName(pkgManager, raw)
		if err != nil {
			return nil, err
		}
		if len(allowlist) > 0 && !matchesAllowlist(pkg, raw, allowlist) {
			return nil, fmt.Errorf("package %q is not allowed by local ops_allowed_packages policy", pkg)
		}
		if !seen[pkg] {
			seen[pkg] = true
			out = append(out, pkg)
		}
	}
	return out, nil
}

func matchesAllowlist(resolved, original string, allowlist []string) bool {
	for _, pat := range allowlist {
		p := strings.TrimSpace(pat)
		if p == "" {
			continue
		}
		if p == "*" {
			return true
		}
		if ok, _ := path.Match(p, resolved); ok {
			return true
		}
		if ok, _ := path.Match(p, original); ok {
			return true
		}
	}
	return false
}

func IsSSHDPackage(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return low == "openssh" || low == "openssh-server" || strings.HasPrefix(low, "openssh-")
}

// TruncateOutput keeps head+tail when output exceeds limit and redacts secrets.
func TruncateOutput(raw string, limit int) (string, bool) {
	if limit <= 0 || limit > MaxOutputBytes {
		limit = MaxOutputBytes
	}
	sanitized := telemetry.SanitizeCmdline(raw)
	if len(sanitized) <= limit {
		return sanitized, false
	}
	if limit < 128 {
		return sanitized[:limit], true
	}
	head := limit / 3
	tail := limit - head - 32
	if tail < 32 {
		return sanitized[:limit], true
	}
	return sanitized[:head] + "\n... [output truncated] ...\n" + sanitized[len(sanitized)-tail:], true
}
