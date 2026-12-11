//go:build !windows

package datadir

import "golang.org/x/sys/unix"

// FreeBytes returns the free space on the disk that holds path (0 when unknown).
func FreeBytes(path string) uint64 {
	var st unix.Statfs_t
	if err := unix.Statfs(existingParent(path), &st); err != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
}
