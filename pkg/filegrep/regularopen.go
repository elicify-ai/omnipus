// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package filegrep

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// RegularOpener is the safe-open capability a caller supplies on a Root
// (Root.OpenRegular). The engine uses it for reads that need an open file
// handle beyond the content scan: the root's .gitignore/.ignore files and the
// Linux creation-time read, which runs only while a created bound is set.
//
// Contract for an implementation:
//   - name is a slash-separated fs.ValidPath relative to the Root's FS,
//     exactly the name the engine passes to that FS;
//   - the same protected-file check the Root's FS applies runs first;
//   - the open goes through the admitted root (never a host path), read-only
//     and non-blocking, so a name swapped to a pipe cannot stall the walk;
//   - the opened handle itself is checked to be a regular file (directories
//     and every other kind are refused), and that same handle is returned —
//     the name is never reopened.
//
// A Root without the capability (an in-memory file system in tests) reports
// every creation time as unknown and reads ignore files with a plain open.
// OpenRegularIn implements the open part for an *os.Root.
type RegularOpener func(name string) (fs.File, error)

// ErrNotRegular is wrapped by OpenRegularIn when the opened handle is not a
// regular file.
var ErrNotRegular = errors.New("not a regular file")

// OpenRegularIn opens name through bound with read-only, non-blocking flags,
// checks the opened handle is a regular file and returns that handle. It
// applies no protected-file check of its own: the caller runs that check
// before calling (see RegularOpener).
func OpenRegularIn(bound *os.Root, name string) (fs.File, error) {
	if bound == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	f, err := bound.OpenFile(name, regularOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: fmt.Errorf("stat opened file: %w", err)}
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: fmt.Errorf("%w (%s)", ErrNotRegular, info.Mode().Type())}
	}
	return f, nil
}
