package sandbox

import (
	"testing"

	"golang.org/x/sys/unix"
)

// ForceSeccompLoadFailure1969 exposes the kernel failure seam to the external test for spec section 1, T2.
func ForceSeccompLoadFailure1969(t *testing.T) func() int {
	t.Helper()
	load := loadSeccompFilter
	t.Cleanup(func() { loadSeccompFilter = load })
	calls := 0
	loadSeccompFilter = func(_ *unix.SockFprog) (uintptr, unix.Errno) {
		calls++
		return 0, unix.EPERM
	}
	return func() int { return calls }
}
