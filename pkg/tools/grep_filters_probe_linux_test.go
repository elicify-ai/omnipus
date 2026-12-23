// The tests' OWN independent birth-time probe (16.2 T-I-04's rule): Linux
// variant via a direct statx call, outside the product.

//go:build linux

package tools

import (
	"time"

	"golang.org/x/sys/unix"
)

// birthTimeOfGrep reads the OS's own creation time for one path — the
// value-returning half of the probe, for tests that must verify a fixture
// instant lies on its intended side (F3's created-split premise).
func birthTimeOfGrep(path string) (time.Time, bool) {
	dirfd, err := unix.Open(path, unix.O_RDONLY|unix.O_PATH, 0)
	if err != nil {
		return time.Time{}, false
	}
	defer unix.Close(dirfd)
	var stx unix.Statx_t
	if err := unix.Statx(dirfd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stx); err != nil {
		return time.Time{}, false
	}
	if stx.Mask&unix.STATX_BTIME == 0 || stx.Btime.Sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec)), true
}

func probeBirthTimeGrep(path string) bool {
	_, ok := birthTimeOfGrep(path)
	return ok
}
