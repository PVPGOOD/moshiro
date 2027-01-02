package ops

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func collectAuthDelta(_ map[string]int64, _ int64) *AuthMinute { return nil } // Security logons include non-SSH sessions.
func collectDriftState(ctx context.Context) (ports, services, hashes map[string]string) {
	dir, e := windows.GetSystemDirectory()
	if e != nil {
		return
	}
	if out, ok := auditOutput(ctx, filepath.Join(dir, "netstat.exe"), "-an", "-p", "tcp"); ok {
		ports = desktopPorts(out, false)
	}
	if out, ok := auditOutput(ctx, filepath.Join(dir, "sc.exe"), "query", "type=", "service", "state=", "active", "bufsize=", "262144"); ok {
		for _, line := range strings.Split(out, "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "SERVICE_NAME:"); ok {
				if services == nil {
					services = map[string]string{}
				}
				services[strings.TrimSpace(name)] = "active"
			}
		}
	}
	return ports, services, hostsHash(filepath.Join(dir, "drivers", "etc", "hosts"))
}

func collectKernelEvents(ctx context.Context, seen map[string]bool, ts int64) []KernelEvent {
	dir, e := windows.GetSystemDirectory()
	if e != nil {
		return nil
	}
	start, end, ok := minuteWindow(seen, ts)
	if !ok {
		return nil
	}
	var events []KernelEvent
	for _, q := range []struct{ log, filter, kind, level string }{
		{"Security", "EventID=4624", "login_success", "info"},
		{"Security", "EventID=4625", "login_failure", "warning"},
		{"System", "Level=1 or Level=2", "system_error", "error"},
	} {
		query := fmt.Sprintf("/q:*[System[(%s) and TimeCreated[@SystemTime>='%s' and @SystemTime<'%s']]]", q.filter, time.Unix(start, 0).UTC().Format(time.RFC3339), time.Unix(end, 0).UTC().Format(time.RFC3339))
		out, ok := auditOutput(ctx, filepath.Join(dir, "wevtutil.exe"), "qe", q.log, query, "/f:xml", "/c:500", "/uni:false")
		if n := strings.Count(out, "<EventRecordID>"); ok && n > 0 {
			ev := countEvent(start, q.kind, q.level, n)
			if n == 500 {
				ev.Message = "至少 500 次"
			}
			events = append(events, ev)
		}
	}
	return events
}
