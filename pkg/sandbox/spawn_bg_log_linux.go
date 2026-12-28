//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// openChildLog opens the log file name in the folder dir for appending and
// reading, creating it when it is missing. root is opened by its path; below
// it no link is followed: every folder from root down to dir is opened
// relative to the folder before it with O_NOFOLLOW, and so is the file. The
// open does not wait (O_NONBLOCK), and only an ordinary file with a single
// name is returned; anything else at the name is an error, and so is a dir
// that does not lie in root (childLogBase).
func openChildLog(root, dir, name string) (*os.File, error) {
	base, rel, err := childLogBase(root, dir)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: base, Err: err}
	}
	defer func() { closeUnwritten(fd) }() // a folder handle used for looking up only
	if rel != "." {
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			next, openErr := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if openErr != nil {
				return nil, &os.PathError{Op: "openat", Path: part, Err: openErr}
			}
			closeUnwritten(fd) // as above; the deferred close takes next
			fd = next
		}
	}
	flags := unix.O_RDWR | unix.O_APPEND | unix.O_CREAT | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	logFD, err := unix.Openat(fd, name, flags, 0o600)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	var st unix.Stat_t
	if statErr := unix.Fstat(logFD, &st); statErr != nil {
		closeUnwritten(logFD)
		return nil, &os.PathError{Op: "fstat", Path: name, Err: statErr}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		closeUnwritten(logFD)
		return nil, fmt.Errorf("%s: %w", name, errChildLogNotOrdinary)
	}
	// The child gets this handle as its output: without the no-wait flag.
	if _, flagErr := unix.FcntlInt(uintptr(logFD), unix.F_SETFL, unix.O_APPEND); flagErr != nil {
		closeUnwritten(logFD)
		return nil, &os.PathError{Op: "fcntl", Path: name, Err: flagErr}
	}
	return os.NewFile(uintptr(logFD), filepath.Join(dir, name)), nil
}

// closeUnwritten closes a handle nothing was written through: a folder used
// for looking up, or a log file that is not handed on. A failed close loses
// no data, and the caller already returns its own result.
func closeUnwritten(fd int) {
	if err := unix.Close(fd); err != nil {
		_ = err
	}
}
