package ops

import (
	"context"
	"strings"
	"time"
)

func macLog(ctx context.Context, start, end int64, predicate string) (string, bool) {
	local := func(ts int64) string { return time.Unix(ts, 0).Local().Format(time.DateTime) }
	return auditOutput(ctx, "/usr/bin/log", "show", "--style", "compact", "--info", "--start", local(start), "--end", local(end), "--predicate", predicate)
}

func collectAuthDelta(offsets map[string]int64, minTS int64) *AuthMinute {
	if offsets["minute"] == minTS {
		return nil
	}
	out, ok := macLog(context.Background(), minTS-60, minTS, `process == "sshd" OR process == "sshd-session" OR process == "sudo"`)
	if !ok {
		return nil
	}
	offsets["minute"] = minTS
	a := AuthMinute{TS: minTS - 60}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, "Failed password") || strings.Contains(line, "Failed publickey"):
			a.SSHFailed++
		case strings.Contains(line, "Accepted password") || strings.Contains(line, "Accepted publickey"):
			a.SSHAccepted++
		case strings.Contains(line, "COMMAND="):
			a.SudoCount++
		}
	}
	if a.SSHFailed+a.SSHAccepted+a.SudoCount == 0 {
		return nil
	}
	return &a
}

func collectDriftState(ctx context.Context) (ports, services, hashes map[string]string) {
	if out, ok := auditOutput(ctx, "/usr/sbin/netstat", "-an", "-p", "tcp"); ok {
		ports = desktopPorts(out, true)
	}
	if out, ok := auditOutput(ctx, "/bin/launchctl", "list"); ok {
		services = map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && f[2] != "Label" && !strings.HasPrefix(f[2], "application.") {
				services[f[2]] = "loaded"
			}
		}
	}
	return ports, services, hostsHash("/etc/hosts")
}

func collectKernelEvents(ctx context.Context, seen map[string]bool, ts int64) []KernelEvent {
	start, end, ok := minuteWindow(seen, ts)
	if !ok {
		return nil
	}
	out, ok := macLog(ctx, start, end, `process == "kernel" AND (messageType == error OR messageType == fault)`)
	if !ok {
		return nil
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "kernel[0]") {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return []KernelEvent{countEvent(start, "kernel_error", "error", n)}
}
