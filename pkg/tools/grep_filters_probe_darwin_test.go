// The tests' OWN independent birth-time probe (16.2 T-I-04's rule, reused
// for BS-33's created rows): it never touches the product. Darwin variant.

//go:build darwin

package tools

import (
	"syscall"
	"time"
)

// birthTimeOfGrep reads the OS's own creation time for one path — the
// value-returning half of the probe, for tests that must verify a fixture
// instant lies on its intended side (F3's created-split premise).
func birthTimeOfGrep(path string) (time.Time, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return time.Time{}, false
	}
	if st.Birthtimespec.Sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec), true
}

func probeBirthTimeGrep(path string) bool {
	_, ok := birthTimeOfGrep(path)
	return ok
}
