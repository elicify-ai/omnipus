// The tests' OWN independent birth-time probe (16.2 T-I-04's rule): Linux
// variant via a direct statx call, outside the product.

//go:build linux

package tools

import "golang.org/x/sys/unix"

func probeBirthTimeGrep(path string) bool {
	dirfd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return false
	}
	defer unix.Close(dirfd)
	var stx unix.Statx_t
	if err := unix.Statx(dirfd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stx); err != nil {
		return false
	}
	return stx.Mask&unix.STATX_BTIME != 0 && stx.Btime.Sec > 0
}
