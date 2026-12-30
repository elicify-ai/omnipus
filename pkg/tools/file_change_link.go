package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// bindFileChangeLink keeps a relative leaf link to a regular file intact.
// A rename acts on the named directory entry, so the read and replacement
// must both use the same authorized target entry, not the symlink entry.
func (p fileChangePath) bindFileChangeLink(ctx context.Context, handle *PathHandle) *ToolResult {
	if handle.root == nil || handle.skillWrite != nil {
		return nil
	}
	rel, info, err := fileChangeLinkTarget(handle)
	if err != nil {
		return ErrorResult(err.Error()).WithError(err)
	}
	if info == nil {
		return nil
	}

	targetPath := p
	targetPath.path = handle.abs
	target, _, refusal := targetPath.authorize(ctx)
	if refusal != nil {
		return refusal
	}
	authorized, statErr := target.Stat()
	if closeErr := errors.Join(statErr, target.Close()); closeErr != nil {
		return ErrorResult(closeErr.Error()).WithError(closeErr)
	}
	if target.abs != handle.abs || target.root == nil || target.readOnly || !os.SameFile(info, authorized) {
		return ErrorResult(errFileTargetChanged.Error()).WithError(errFileTargetChanged)
	}

	// Pin the parent through the existing root. Neither the original link nor
	// the root's host pathname is followed again for the replacement.
	parent, err := handle.root.OpenRoot(filepath.Dir(rel))
	if err != nil {
		return ErrorResult(err.Error()).WithError(err)
	}
	leaf := filepath.Base(rel)
	current, err := parent.Lstat(leaf)
	if err == nil && (!current.Mode().IsRegular() || !os.SameFile(info, current)) {
		err = errFileTargetChanged
	}
	if err != nil {
		err = errors.Join(err, parent.Close())
		return ErrorResult(err.Error()).WithError(err)
	}
	if err := handle.root.Close(); err != nil {
		handle.root = nil
		err = errors.Join(err, parent.Close())
		return ErrorResult(err.Error()).WithError(err)
	}
	handle.root = parent
	handle.rel = leaf
	mode := info.Mode().Perm()
	handle.fileChangeMode = &mode
	return nil
}

func fileChangeLinkTarget(handle *PathHandle) (string, os.FileInfo, error) {
	leaf, err := handle.root.Lstat(handle.rel)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && leaf.Mode()&fs.ModeSymlink == 0) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	link, err := handle.root.Readlink(handle.rel)
	if err != nil || filepath.IsAbs(link) {
		return "", nil, err
	}
	rel := filepath.Join(filepath.Dir(handle.rel), link)
	info, err := handle.root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		// A dangling link, a link to a folder, or a chain retains the
		// existing operation's behavior.
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	viaLink, err := handle.Stat()
	if err == nil && !os.SameFile(info, viaLink) {
		err = errFileTargetChanged
	}
	return rel, info, err
}
