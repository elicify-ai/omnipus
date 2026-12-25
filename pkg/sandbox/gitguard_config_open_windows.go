//go:build windows

package sandbox

import "os"

// openGitFileNoBlock opens a file of git metadata for reading. Windows has no named
// pipes in the file system tree, so a plain open cannot block on one; the
// caller checks that it is a regular file before reading.
func openGitFileNoBlock(p string) (*os.File, error) {
	// #nosec G304 -- reading git metadata of the repository under inspection is
	// this function's purpose; the caller bounds the read.
	return os.OpenFile(p, os.O_RDONLY, 0)
}
