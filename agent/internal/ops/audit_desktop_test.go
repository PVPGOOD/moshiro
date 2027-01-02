//go:build darwin || windows

package ops

import (
	"bytes"
	"io"
	"testing"
)

func TestDesktopAuditLimits(t *testing.T) {
	var b auditBuffer
	_, err := io.Copy(&b, bytes.NewReader(make([]byte, 3<<20)))
	if err != nil || !b.overflow || b.data.Len() > 2<<20 {
		t.Fatal("unbounded audit output")
	}
	if events := diffMap(1, "port", map[string]string{"tcp/443": "listen"}, nil); len(events) != 0 {
		t.Fatal(events)
	}
	for _, tc := range []struct {
		mac  bool
		line string
	}{
		{true, "tcp4 0 0 *.443 *.* LISTEN"},
		{false, "TCP [::]:443 [::]:0 LISTENING 123"},
	} {
		if desktopPorts(tc.line, tc.mac)["tcp/443"] != "listen" {
			t.Fatal(tc)
		}
	}
}
