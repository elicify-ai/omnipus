// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"errors"
	"io/fs"
	"os"

	"github.com/elicify-ai/omnipus/pkg/filegrep"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// errFileSearchNoSafeOpen is the refusal a Library root returns for a file it
// cannot open safely, because its guard supplied no safe-open capability.
var errFileSearchNoSafeOpen = errors.New("this folder cannot open files safely")

// fileSearchSafeOpen returns the guard's safe-open capability for a Library
// root (tools.RegularOpenerFor). It never returns nil: when the guard has no
// such capability, the result refuses every file that exists, so the engine
// skips the root's .gitignore/.ignore files and counts them as unreadable,
// and treats a creation-date read as a per-file problem, instead of falling
// back to a plain open that can wait on a special file. A name the guard
// reports as missing stays missing, so an absent ignore file is not counted.
func fileSearchSafeOpen(guarded fs.FS, bound *os.Root) filegrep.RegularOpener {
	if open := tools.RegularOpenerFor(guarded, bound); open != nil {
		return open
	}
	return func(name string) (fs.File, error) {
		if sfs, ok := guarded.(fs.StatFS); ok {
			if _, err := sfs.Stat(name); errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		return nil, &fs.PathError{Op: "open", Path: name, Err: errFileSearchNoSafeOpen}
	}
}

// fileSearchIgnoreFS is the file system filegrep.LoadAncestorIgnore reads a
// Library root's ancestor .gitignore/.ignore files through: every Open is the
// root's safe open, so an ancestor ignore file that is not a regular file is
// refused without waiting and skipped.
type fileSearchIgnoreFS struct {
	open filegrep.RegularOpener
}

func (s fileSearchIgnoreFS) Open(name string) (fs.File, error) {
	return s.open(name)
}
