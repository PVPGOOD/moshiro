package diag

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestMacLoop(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "::1"} {
		r, e := sendICMPEcho(context.Background(), net.ParseIP(a), 1, 64, time.Second)
		if e != nil || r.Status != "ok" {
			t.Errorf("%s %v %v", a, r, e)
		}
	}
}
