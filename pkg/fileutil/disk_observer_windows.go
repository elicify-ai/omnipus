//go:build windows

package fileutil

import (
	"errors"
	"syscall"
)

// Windows reports a full disk as ERROR_DISK_FULL (112) or
// ERROR_HANDLE_DISK_FULL (39), not ENOSPC.
func isPlatformDiskFull(err error) bool {
	return errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))
}
