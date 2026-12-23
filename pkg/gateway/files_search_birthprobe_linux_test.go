// Independent birth-time probe for the files-search filter tests (16.2
// T-I-04). Linux variant: a direct statx call, outside the product.

//go:build linux

package gateway

import (
	"time"

	"golang.org/x/sys/unix"
)

// birthTimeOf reads the OS's own creation time for one path — the
// value-returning half of the probe, for tests that must verify a fixture
// instant lies on its intended side (F3's created-split premise).
func birthTimeOf(path string) (time.Time, bool) {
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

func probeBirthTime(path string) bool {
	_, ok := birthTimeOf(path)
	return ok
}
