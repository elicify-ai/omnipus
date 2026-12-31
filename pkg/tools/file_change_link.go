package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// bindFileChangeLink leaves the alias intact. The rename is relative to the
// opened parent of the exact authorized path that determined the stripe.
func (p fileChangePath) bindFileChangeLink(ctx context.Context, handle *PathHandle) *ToolResult {
	if handle.root == nil || handle.skillWrite != nil {
		return nil
	}
	rel, info, err := p.fileChangeLinkTarget(handle)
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
	if target.abs != handle.abs || target.root == nil || target.readOnly || target.skillWrite != nil {
		bindErr := errors.Join(errFileTargetChanged, target.Close())
		return ErrorResult(bindErr.Error()).WithError(bindErr)
	}
	authorized, statErr := target.Stat()
	if closeErr := errors.Join(statErr, target.Close()); closeErr != nil {
		return ErrorResult(closeErr.Error()).WithError(closeErr)
	}
	if !os.SameFile(info, authorized) {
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

func (p fileChangePath) fileChangeLinkTarget(handle *PathHandle) (string, os.FileInfo, error) {
	alias, lookupErr := handle.root.Lstat(handle.rel)
	if errors.Is(lookupErr, fs.ErrNotExist) || (lookupErr == nil && alias.Mode()&fs.ModeSymlink == 0) {
		return "", nil, nil
	}
	rootDir, err := resolveRealpathUnderWorkDir(handle.root.Name(), "")
	if err != nil {
		return "", nil, errors.Join(lookupErr, err)
	}
	if lookupErr != nil {
		// An absolute link in an ancestor cannot be walked by os.Root. Find
		// the leaf via its normalized parent, without following the leaf.
		aliasRel, relErr := safeRelPath(rootDir, filepath.Join(rootDir, handle.rel))
		if relErr != nil || aliasRel == handle.rel {
			return "", nil, errors.Join(lookupErr, relErr)
		}
		alias, err = handle.root.Lstat(aliasRel)
		if err != nil || alias.Mode()&fs.ModeSymlink == 0 {
			return "", nil, errors.Join(lookupErr, err)
		}
	}

	// Check that the alias still means the locked path. This is path
	// resolution only, not host file I/O through an absolute link.
	current, err := resolveRealpathUnderWorkDir(p.path, handle.policy.WorkDir)
	if err != nil {
		return "", nil, err
	}
	if inRootSpelling(current, []string{rootDir}) != handle.abs {
		return "", nil, errFileTargetChanged
	}

	rel, err := filepath.Rel(rootDir, handle.abs)
	if err != nil || !filepath.IsLocal(rel) {
		return "", nil, errors.Join(errFileTargetChanged, err)
	}
	info, err := handle.root.Lstat(rel)
	if err != nil {
		return "", nil, err
	}
	// The resolver keeps a missing leaf's spelling. If this is the same
	// link entry, there is no existing target to bind. Directory targets
	// also keep the existing behavior; this binds regular files only.
	if os.SameFile(alias, info) || info.IsDir() {
		return "", nil, nil
	}
	if !info.Mode().IsRegular() {
		return "", nil, errFileTargetChanged
	}
	return rel, info, nil
}
