//go:build unix

package ownfolderlock

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// lockFile blocks until this open file holds an exclusive flock (Linux,
// macOS and the other unix systems).
func lockFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func unlockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}
