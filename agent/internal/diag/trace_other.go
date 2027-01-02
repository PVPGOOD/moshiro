//go:build !linux && !windows && !darwin

package diag

import (
	"context"
	"fmt"
	"net"
)

func executeTrace(_ context.Context, _ net.IP, _ string, _, _, _ int) (*TraceResult, error) {
	return nil, fmt.Errorf("traceroute not supported on this platform")
}

func executeTraceStream(ctx context.Context, ip net.IP, proto string, port, maxHops, queries int, _ func(TraceHop)) (*TraceResult, error) {
	return executeTrace(ctx, ip, proto, port, maxHops, queries)
}
