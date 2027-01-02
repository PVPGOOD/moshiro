//go:build darwin || windows

package ops

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Never return truncated snapshots as complete service/port lists.
type auditBuffer struct {
	data     bytes.Buffer
	overflow bool
}

func (b *auditBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 2<<20 {
		b.overflow = true
		return len(p), nil
	}
	return b.data.Write(p)
}

func auditOutput(ctx context.Context, bin string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var buf auditBuffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = &buf
	if cmd.Run() != nil || buf.overflow {
		return "", false
	}
	return buf.data.String(), true
}

func desktopPorts(out string, mac bool) map[string]string {
	ports := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		var addr, sep string
		if mac && f[len(f)-1] == "LISTEN" {
			addr, sep = f[3], "."
		} else if !mac && f[0] == "TCP" && f[3] == "LISTENING" {
			addr, sep = f[1], ":"
		} else {
			continue
		}
		i := strings.LastIndex(addr, sep)
		if i < 0 {
			continue
		}
		if n, e := strconv.Atoi(addr[i+1:]); e == nil && n > 0 && n <= 65535 {
			ports[fmt.Sprintf("tcp/%d", n)] = "listen"
		}
	}
	return ports
}

func hostsHash(path string) map[string]string {
	if h := hashFileSHA256(path); h != "" {
		return map[string]string{"hosts": h}
	}
	return nil
}

func minuteWindow(seen map[string]bool, ts int64) (int64, int64, bool) {
	end := ts - ts%60
	key := strconv.FormatInt(end, 10)
	if seen[key] {
		return 0, 0, false
	}
	clear(seen)
	seen[key] = true
	return end - 60, end, true
}

func countEvent(ts int64, kind, level string, n int) KernelEvent {
	return KernelEvent{TS: ts, Kind: kind, Severity: level, Message: fmt.Sprintf("%d 次", n)}
}
