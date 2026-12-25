//go:build !windows

package sandbox

import (
	"os"
	"syscall"
)

// openConfigNoBlock opens a git config file for reading without blocking, so
// a named pipe in its place returns at once instead of waiting for a writer.
// The caller checks that it is a regular file before reading.
func openConfigNoBlock(p string) (*os.File, error) {
	// #nosec G304 -- reading the config of the repository under inspection is
	// this function's purpose; the caller bounds the read.
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
