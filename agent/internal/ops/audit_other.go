//go:build !linux && !darwin && !windows

package ops

import "context"

func collectAuthDelta(_ map[string]int64, _ int64) *AuthMinute {
	return nil
}

func collectDriftState(_ context.Context) (ports, services, hashes map[string]string) {
	return map[string]string{}, map[string]string{}, map[string]string{}
}

func collectKernelEvents(_ context.Context, _ map[string]bool, _ int64) []KernelEvent {
	return nil
}
