//go:build !windows

package fileutil

// isPlatformDiskFull has nothing to add to ENOSPC outside Windows.
func isPlatformDiskFull(error) bool { return false }
