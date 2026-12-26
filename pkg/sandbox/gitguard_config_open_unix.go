//go:build !windows

package sandbox

import (
	"os"
	"syscall"
)

// openGitFileNoBlock opens a file of git metadata for reading without blocking, so
// a named pipe in its place returns at once instead of waiting for a writer.
// The caller checks that it is a regular file before reading.
func openGitFileNoBlock(p string) (*os.File, error) {
	// #nosec G304 -- reading git metadata of the repository under inspection is
	// this function's purpose; the caller bounds the read.
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
