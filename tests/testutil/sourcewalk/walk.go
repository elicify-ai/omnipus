// Package sourcewalk supports guards that inspect a checkout shared by tests.
package sourcewalk

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// WalkDir visits source entries, ignoring only disappeared descendants. A
// visitor can return the error from reading or parsing the visited entry.
func WalkDir(root string, visit func(string, fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return walkError(root, path, err)
		}
		return entryError(root, path, visit(path, entry))
	})
}

// Walk applies the same rule as WalkDir for visitors that use FileInfo.
func Walk(root string, visit func(string, fs.FileInfo) error) error {
	return filepath.Walk(root, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return walkError(root, path, err)
		}
		return entryError(root, path, visit(path, info))
	})
}

func walkError(root, path string, err error) error {
	if path != root && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func entryError(root, path string, err error) error {
	if EntryDisappeared(root, path, err) {
		return nil
	}
	return err
}

// EntryDisappeared reports a missing-path error for the specified descendant,
// including from a read deferred until after enumeration. An unrelated missing
// file, the starting path itself, and all other errors are not suppressible.
func EntryDisappeared(root, path string, err error) bool {
	if !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || filepath.Clean(pathErr.Path) != filepath.Clean(path) {
		return false
	}
	rel, relErr := filepath.Rel(root, path)
	return relErr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
