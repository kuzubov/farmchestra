package datadir

import "golang.org/x/sys/windows"

// FreeBytes returns the free space on the disk that holds path (0 when unknown).
func FreeBytes(path string) uint64 {
	p, err := windows.UTF16PtrFromString(existingParent(path))
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return 0
	}
	return free
}
