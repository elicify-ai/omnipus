//go:build !windows

package omnpkg

import (
	"os"
	"syscall"
)

// allocatedBytes is the disk space a file really occupies (512-byte blocks).
func allocatedBytes(st os.FileInfo) (int64, bool) {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return sys.Blocks * 512, true
}
