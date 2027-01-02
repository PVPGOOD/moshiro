package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"sync"
	"time"
)

// AuditCollector gathers lightweight, diff-only change/security facts for 90-day minute-level re-auditing.
type AuditCollector struct {
	mu           sync.Mutex
	prevPorts    map[string]string
	prevServices map[string]string
	prevHashes   map[string]string
	lastPkgSig   string
	lastPkgAt    time.Time
	authOffset   map[string]int64
	seenKernel   map[string]bool
	initialized  bool
}

func NewAuditCollector() *AuditCollector {
	return &AuditCollector{
		prevPorts:    make(map[string]string),
		prevServices: make(map[string]string),
		prevHashes:   make(map[string]string),
		authOffset:   make(map[string]int64),
		seenKernel:   make(map[string]bool),
	}
}

// CollectBatch gathers auth counts, diff-only port/service/file-hash drift, new kernel events,
// and daily (or forced) key package inventory snapshots.
func (a *AuditCollector) CollectBatch(ctx context.Context, forcePkg bool) AuditBatch {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now().UTC()
	nowTS := now.Unix()
	minTS := nowTS - (nowTS % 60)

	var batch AuditBatch

	if auth := collectAuthDelta(a.authOffset, minTS); auth != nil {
		batch.AuthMinutes = append(batch.AuthMinutes, *auth)
	}

	curPorts, curSvcs, curHashes := collectDriftState(ctx)
	if !a.initialized {
		a.prevPorts = curPorts
		a.prevServices = curSvcs
		a.prevHashes = curHashes
		a.initialized = true
	} else {
		batch.DriftEvents = append(batch.DriftEvents, diffMap(nowTS, "port", a.prevPorts, curPorts)...)
		batch.DriftEvents = append(batch.DriftEvents, diffMap(nowTS, "service", a.prevServices, curSvcs)...)
		batch.DriftEvents = append(batch.DriftEvents, diffMap(nowTS, "file_hash", a.prevHashes, curHashes)...)
		a.prevPorts = curPorts
		a.prevServices = curSvcs
		a.prevHashes = curHashes
	}

	if kevs := collectKernelEvents(ctx, a.seenKernel, nowTS); len(kevs) > 0 {
		batch.KernelEvents = kevs
	}

	if forcePkg || a.lastPkgAt.IsZero() || now.Sub(a.lastPkgAt) >= 24*time.Hour {
		pm := DetectPkgManager()
		if pm != "none" {
			did, dver := DetectDistro()
			rreq, rpkgs := DetectRebootRequired(ctx, pm)
			vers := ReadKeyPkgVersions(ctx, pm)
			sig := buildVersionSig(vers, rreq)
			if forcePkg || sig != a.lastPkgSig || now.Sub(a.lastPkgAt) >= 24*time.Hour {
				a.lastPkgSig = sig
				a.lastPkgAt = now
				batch.PkgInventory = &PkgInventory{
					TS:             nowTS,
					PkgManager:     pm,
					DistroID:       did,
					DistroVersion:  dver,
					RebootRequired: rreq,
					RebootPackages: rpkgs,
					Versions:       vers,
				}
			}
		} else {
			a.lastPkgAt = now
		}
	}

	return batch
}

func (b AuditBatch) Empty() bool {
	return len(b.AuthMinutes) == 0 && len(b.DriftEvents) == 0 && len(b.KernelEvents) == 0 && b.PkgInventory == nil
}

func diffMap(ts int64, kind string, prev, cur map[string]string) []DriftEvent {
	if prev == nil || cur == nil {
		return nil
	}
	var out []DriftEvent
	for k, nv := range cur {
		ov, existed := prev[k]
		if !existed {
			out = append(out, DriftEvent{TS: ts, Kind: kind, Subject: k, Action: "added", NewVal: nv})
		} else if ov != nv {
			out = append(out, DriftEvent{TS: ts, Kind: kind, Subject: k, Action: "changed", OldVal: ov, NewVal: nv})
		}
	}
	for k, ov := range prev {
		if _, exists := cur[k]; !exists {
			out = append(out, DriftEvent{TS: ts, Kind: kind, Subject: k, Action: "removed", OldVal: ov})
		}
	}
	return out
}

func hashFileSHA256(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

func buildVersionSig(vers map[string]string, rebootReq bool) string {
	var sb strings.Builder
	if rebootReq {
		sb.WriteString("R1|")
	}
	for _, k := range []string{"kernel", "openssh", "openssl", "curl", "sudo", "systemd", "glibc"} {
		if v := vers[k]; v != "" {
			sb.WriteString(k)
			sb.WriteByte('=')
			sb.WriteString(v)
			sb.WriteByte('|')
		}
	}
	return sb.String()
}

func maskUsername(u string) string {
	u = strings.TrimSpace(u)
	if len(u) <= 2 {
		return u
	}
	if u == "root" || u == "ubuntu" || u == "debian" || u == "admin" {
		return u
	}
	return u[:2] + "***"
}

// ParseAuthLine classifies one auth.log/secure line into ssh_failed, ssh_accepted, or sudo.
func ParseAuthLine(line string) (event, ip, user string) {
	if strings.Contains(line, "sshd") {
		if strings.Contains(line, "Failed password") || strings.Contains(line, "Invalid user") || strings.Contains(line, "Failed publickey") {
			return "ssh_failed", extractTokenAfter(line, "from"), maskUsername(extractUserFromSSH(line))
		}
		if strings.Contains(line, "Accepted publickey") || strings.Contains(line, "Accepted password") || strings.Contains(line, "Accepted keyboard-interactive") {
			return "ssh_accepted", extractTokenAfter(line, "from"), maskUsername(extractUserFromSSH(line))
		}
	}
	if strings.Contains(line, "sudo:") && strings.Contains(line, "COMMAND=") {
		return "sudo", "", ""
	}
	return "", "", ""
}

func extractTokenAfter(line, marker string) string {
	fields := strings.Fields(line)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == marker {
			return fields[i+1]
		}
	}
	return ""
}

func extractUserFromSSH(line string) string {
	fields := strings.Fields(line)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "for" {
			if fields[i+1] == "invalid" && i+3 < len(fields) && fields[i+2] == "user" {
				return fields[i+3]
			}
			return fields[i+1]
		}
		if fields[i] == "user" && i > 0 && fields[i-1] == "Invalid" {
			return fields[i+1]
		}
	}
	return ""
}

// ClassifyKernelLine detects high-value kernel anomalies (OOM, conntrack full, IO errors, RO remount, segfault).
func ClassifyKernelLine(line string) (kind, severity string) {
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "out of memory: killed process") || strings.Contains(low, "oom-kill:"):
		return "oom_kill", "critical"
	case strings.Contains(low, "nf_conntrack: table full"):
		return "conntrack_full", "critical"
	case strings.Contains(low, "remounting filesystem read-only") || strings.Contains(low, "ext4-fs error"):
		return "fs_ro", "critical"
	case strings.Contains(low, "i/o error, dev") || strings.Contains(low, "blk_update_request: i/o error"):
		return "io_error", "warning"
	case strings.Contains(low, "segfault at "):
		return "segfault", "warning"
	case strings.Contains(low, "link is down") || strings.Contains(low, "link becomes ready"):
		return "link_state", "info"
	default:
		return "", ""
	}
}
