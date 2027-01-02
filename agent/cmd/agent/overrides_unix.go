//go:build !windows

package main

import (
	"os"
	"syscall"
)

func trustedOverride(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == 0 || int(stat.Uid) == os.Geteuid()) && info.Mode().Perm()&0022 == 0
}
