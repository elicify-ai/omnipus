//go:build linux || darwin

package omnpkg

import (
	"math"

	"golang.org/x/sys/unix"
)

// freeBytesOS asks statfs for the blocks available to an unprivileged
// process (Bavail), not the root-reserved total.
func freeBytesOS(dir string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	free := uint64(st.Bavail) * uint64(st.Bsize) //nolint:unconvert // field widths differ between Linux and macOS
	if free > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(free), nil
}
