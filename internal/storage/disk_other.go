//go:build !linux && !darwin && !windows

package storage

import "math"

// DiskStats returns simulated unlimited space on non-Linux platforms.
func DiskStats(path string) (available uint64, total uint64, err error) {
	return math.MaxInt64, math.MaxInt64, nil
}

// SyncPath is a no-op on non-Linux platforms.
func SyncPath(path string) error {
	return nil
}
