//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// openChildLogFolder opens the folder dir for looking up. root is opened by
// its path; below it no link is followed: every folder from root down to dir
// is opened relative to the folder before it with O_NOFOLLOW. A dir that does
// not lie in root is an error (childLogBase). The caller closes the handle.
func openChildLogFolder(root, dir string) (int, error) {
	base, rel, err := childLogBase(root, dir)
	if err != nil {
		return -1, err
	}
	fd, err := unix.Open(base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: base, Err: err}
	}
	if rel == "." {
		return fd, nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		next, openErr := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		closeUnwritten(fd) // a folder handle used for looking up only
		if openErr != nil {
			return -1, &os.PathError{Op: "openat", Path: part, Err: openErr}
		}
		fd = next
	}
	return fd, nil
}

// openChildLog opens the log file name in the folder dir for appending and
// reading, creating it when it is missing. The folder is reached without
// following a link below root (openChildLogFolder), and so is the file. The
// open does not wait (O_NONBLOCK), and only an ordinary file with a single
// name is returned; anything else at the name is an error.
func openChildLog(root, dir, name string) (*os.File, error) {
	fd, err := openChildLogFolder(root, dir)
	if err != nil {
		return nil, err
	}
	defer closeUnwritten(fd) // a folder handle used for looking up only
	flags := unix.O_RDWR | unix.O_APPEND | unix.O_CREAT | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	logFD, err := unix.Openat(fd, name, flags, 0o600)
	if err != nil {
		// These errors refer to the final name in the held folder, not a
		// parent path or an inability to read an ordinary file.
		if errors.Is(err, unix.EISDIR) || errors.Is(err, unix.ELOOP) {
			return nil, fmt.Errorf("%s: %w: %w", name, errChildLogNotOrdinary, err)
		}
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	var st unix.Stat_t
	if statErr := unix.Fstat(logFD, &st); statErr != nil {
		closeUnwritten(logFD)
		return nil, &os.PathError{Op: "fstat", Path: name, Err: statErr}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		closeUnwritten(logFD)
		return nil, fmt.Errorf("%s: %w", name, errChildLogNotOrdinary)
	}
	if st.Nlink != 1 {
		closeUnwritten(logFD)
		return nil, fmt.Errorf("%s: expected one name for the log file, found %d", name, st.Nlink)
	}
	// The child gets this handle as its output: without the no-wait flag.
	if _, flagErr := unix.FcntlInt(uintptr(logFD), unix.F_SETFL, unix.O_APPEND); flagErr != nil {
		closeUnwritten(logFD)
		return nil, &os.PathError{Op: "fcntl", Path: name, Err: flagErr}
	}
	return os.NewFile(uintptr(logFD), filepath.Join(dir, name)), nil
}

// openChildOutput makes an output file for one start in the folder dir: an
// ordinary file for appending and reading that has no name in any folder
// (O_TMPFILE) and can't be given one later (O_EXCL), so nothing can be planted
// at it or left behind by it. Its space is given back when the last handle on
// it is closed. The folder is reached like the log's (openChildLogFolder).
func openChildOutput(root, dir string) (*os.File, error) {
	fd, err := openChildLogFolder(root, dir)
	if err != nil {
		return nil, err
	}
	defer closeUnwritten(fd) // a folder handle used for looking up only
	outFD, err := unix.Openat(fd, ".", unix.O_TMPFILE|unix.O_EXCL|unix.O_RDWR|unix.O_APPEND|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: dir, Err: err}
	}
	return os.NewFile(uintptr(outFD), filepath.Join(dir, backgroundLogName+" (this start)")), nil
}

// closeUnwritten closes a handle nothing was written through: a folder used
// for looking up, or a log file that is not handed on. A failed close loses
// no data, and the caller already returns its own result.
func closeUnwritten(fd int) {
	if err := unix.Close(fd); err != nil {
		_ = err
	}
}
