//go:build !linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// openChildLog opens the log file name in the folder dir for appending and
// reading, creating it when it is missing. It opens through an os.Root on the
// folder childLogBase names, so no link leads out of that folder, and it
// returns only an ordinary file that is not a link at its name. Compared with
// Linux: a link on the way that stays inside the root is followed, the number
// of names is not checked, and the open has no no-wait flag (the kind is
// looked at before it instead). A dir that does not lie in root is an error
// (childLogBase).
func openChildLog(root, dir, name string) (*os.File, error) {
	base, rel, err := childLogBase(root, dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer closeUnwritten(r) // a folder handle used for looking up only
	p := filepath.Join(rel, name)
	if before, statErr := r.Lstat(p); statErr == nil && !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", name, errChildLogNotOrdinary)
	}
	f, err := r.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		closeUnwritten(f)
		return nil, err
	}
	atName, err := r.Lstat(p)
	if err != nil {
		closeUnwritten(f)
		return nil, err
	}
	if !atName.Mode().IsRegular() {
		closeUnwritten(f)
		return nil, fmt.Errorf("%s: %w", name, errChildLogNotOrdinary)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(opened, atName) {
		closeUnwritten(f)
		return nil, fmt.Errorf("%s: log file changed while opening it", name)
	}
	return f, nil
}

// openChildOutput: a start's own output file without a name is not made here.
// The output of a second start in a folder whose log is in use is then
// discarded (startChildLog).
func openChildOutput(string, string) (*os.File, error) { return nil, errors.ErrUnsupported }

// closeUnwritten closes a handle nothing was written through: a folder used
// for looking up, or a log file that is not handed on. A failed close loses
// no data, and the caller already returns its own result.
func closeUnwritten(c io.Closer) {
	if err := c.Close(); err != nil {
		_ = err
	}
}
