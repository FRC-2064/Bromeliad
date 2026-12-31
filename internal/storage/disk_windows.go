//go:build windows

package storage

import (
	"golang.org/x/sys/windows"
)

// DiskStats returns available and total bytes for path on Windows.
func DiskStats(path string) (available uint64, total uint64, err error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeBytes, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytes, &totalBytes, &totalFree); err != nil {
		return 0, 0, err
	}
	return freeBytes, totalBytes, nil
}

// SyncPath is a no-op on Windows.
func SyncPath(path string) error {
	return nil
}
