//go:build !linux && !darwin && !freebsd && !windows

package console

func diskSpaceForPath(string) (uint64, uint64) { return 0, 0 }
