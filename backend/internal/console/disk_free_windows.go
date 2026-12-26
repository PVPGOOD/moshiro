//go:build windows

package console

import "golang.org/x/sys/windows"

func diskSpaceForPath(dir string) (total, free uint64) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0
	}
	return totalBytes, freeAvail
}
