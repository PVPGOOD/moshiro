//go:build !linux && !windows

package diag

import (
	"context"
	"fmt"
	"net"
)

func executeTrace(_ context.Context, _ net.IP, _ string, _, _, _ int) (*TraceResult, error) {
	return nil, fmt.Errorf("traceroute not supported on this platform")
}
