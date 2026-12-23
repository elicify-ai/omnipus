// Independent birth-time probe for the files-search filter tests (16.2
// T-I-04: "independent probe selects the branch"). Per-OS, entirely outside
// the product: the probe reads the OS's own birth time for a path and
// reports whether this disk keeps creation dates at all.

//go:build darwin

package gateway

import (
	"syscall"
)

func probeBirthTime(path string) bool {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false
	}
	return st.Birthtimespec.Sec > 0
}
