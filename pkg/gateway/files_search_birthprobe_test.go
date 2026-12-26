// Independent birth-time probe for the files-search filter tests (16.2
// T-I-04: "independent probe selects the branch"). Per-OS, entirely outside
// the product: the probe reads the OS's own birth time for a path and
// reports whether this disk keeps creation dates at all.

//go:build darwin

package gateway

import (
	"syscall"
	"time"
)

// birthTimeOf reads the OS's own creation time for one path — the
// value-returning half of the probe, for tests that must verify a fixture
// instant lies on its intended side (F3's created-split premise).
func birthTimeOf(path string) (time.Time, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return time.Time{}, false
	}
	if st.Birthtimespec.Sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec), true
}

func probeBirthTime(path string) bool {
	_, ok := birthTimeOf(path)
	return ok
}
