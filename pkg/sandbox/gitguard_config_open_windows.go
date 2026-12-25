//go:build windows

package sandbox

import "os"

// openConfigNoBlock opens a git config file for reading. Windows has no named
// pipes in the file system tree, so a plain open cannot block on one; the
// caller checks that it is a regular file before reading.
func openConfigNoBlock(p string) (*os.File, error) {
	// #nosec G304 -- reading the config of the repository under inspection is
	// this function's purpose; the caller bounds the read.
	return os.OpenFile(p, os.O_RDONLY, 0)
}
