//go:build !linux && !windows && !darwin

package diag

import (
	"context"
	"net"
	"time"
)

func sendICMPEcho(_ context.Context, _ net.IP, _ int, _ int, _ time.Duration) (icmpProbeReply, error) {
	return icmpProbeReply{}, errICMPUnavailable
}
