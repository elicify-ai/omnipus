//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// openPlainFileCheck opens p once and closes it, reading nothing, to learn
// whether a plain file of a copy can be read. It never follows a link and
// never waits on a named pipe; a path that became a link is not an error
// (git reads a link as a link).
func openPlainFileCheck(p string) error {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// readPlainFile reads p only when it is a plain file, within limit bytes
// (#1979 F7). It never follows a link and never waits on a named pipe: the
// file is opened without following links and without blocking, and its
// kind is checked on the open file. A link or a special file is
// errNotPlainFile; a missing file is os.ErrNotExist; a larger file is an
// error.
func readPlainFile(p string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%w: %s", errNotPlainFile, p)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", errNotPlainFile, p)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("gitevidence: %s is larger than %d bytes", p, limit)
	}
	return data, nil
}
