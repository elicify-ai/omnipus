// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Work-file listing and reading for export (#1094 B6, B6W-04, D6-1, D6-4).
//
// Every access goes through an os.Root opened at workspaces/<id>/work, so no
// path can leave the work tree, and no link is ever followed: links (mount
// links included) are reported by name only, never read and never resolved.

// Reasons a work-tree entry is left out of a bundle (the plan's left_out rows).
const (
	WorkLeftOutVersionHistory = "version_history" // a .git folder or file, at any depth
	WorkLeftOutLink           = "link"            // a link, mount links included
	WorkLeftOutSpecialFile    = "special_file"    // pipe, socket, device
)

var (
	// ErrWorkTreeUnreadable: a folder of the work tree cannot be listed.
	// Never skipped quietly: an export that silently missed a folder would
	// look complete.
	ErrWorkTreeUnreadable = errors.New("workspace: work files cannot be listed")
	// ErrWorkFileChanged: the file's size or modification time differs from
	// its listing, or changed while it was read (reason file_changed).
	ErrWorkFileChanged = errors.New("workspace: work file changed while it was read")
	// ErrWorkFileNotRegular: the listed file is now a link or not a regular file.
	ErrWorkFileNotRegular = errors.New("workspace: work file is not a regular file")
)

// WorkFile is one regular file of the work tree. Path is slash-separated and
// relative to work/ (also for a listing of a sub-folder).
type WorkFile struct {
	Path    string
	Size    int64
	Mode    fs.FileMode
	ModTime time.Time
}

// WorkLeftOut is one entry that does not travel, with its reason.
type WorkLeftOut struct {
	Path   string
	Reason string
}

// WorkTree is a listing of (part of) a work tree, in lexical path order.
type WorkTree struct {
	Files   []WorkFile
	LeftOut []WorkLeftOut
}

// ListWorkFiles lists the regular files under workspaces/<id>/work/<sub>
// (sub "" = the whole tree). A .git entry at any depth, links and special
// files are left out with their reason; a .git folder is not entered. Empty
// folders produce nothing. A workspace whose work tree was never made has an
// empty listing; a sub-folder that is missing, a link or not a folder is an
// error.
func ListWorkFiles(home, id, sub string) (WorkTree, error) {
	work, err := SafeWorkDir(home, id)
	if err != nil {
		return WorkTree{}, err
	}
	start, err := cleanWorkPath(sub, true)
	if err != nil {
		return WorkTree{}, err
	}
	info, err := os.Lstat(work)
	if errors.Is(err, fs.ErrNotExist) && start == "." {
		return WorkTree{}, nil
	}
	if err != nil {
		return WorkTree{}, fmt.Errorf("%w: %w", ErrWorkTreeUnreadable, err)
	}
	if !info.IsDir() {
		return WorkTree{}, fmt.Errorf("%w: work folder of %s is not a folder", ErrWorkTreeUnreadable, id)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return WorkTree{}, fmt.Errorf("%w: %w", ErrWorkTreeUnreadable, err)
	}
	defer root.Close()
	if start != "." {
		si, err := root.Lstat(start)
		if err != nil {
			return WorkTree{}, fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, sub, err)
		}
		if !si.IsDir() {
			return WorkTree{}, fmt.Errorf("%w: %s is not a folder", ErrWorkTreeUnreadable, sub)
		}
	}

	var tree WorkTree
	walkErr := fs.WalkDir(root.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, p, err)
		}
		if p == start {
			return nil
		}
		switch {
		case d.Name() == ".git":
			tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutVersionHistory})
			if d.IsDir() {
				return fs.SkipDir
			}
		case d.Type()&fs.ModeSymlink != 0:
			tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutLink})
		case d.IsDir():
		case d.Type().IsRegular():
			fi, err := d.Info()
			if err != nil {
				return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, p, err)
			}
			tree.Files = append(tree.Files, WorkFile{Path: p, Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime()})
		default:
			tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutSpecialFile})
		}
		return nil
	})
	if walkErr != nil {
		return WorkTree{}, walkErr
	}
	return tree, nil
}

// cleanWorkPath turns a slash-separated work-relative path into the form
// os.Root takes, refusing anything that is not a plain local path.
func cleanWorkPath(p string, allowRoot bool) (string, error) {
	if p == "" && allowRoot {
		return ".", nil
	}
	if p == "" || strings.Contains(p, `\`) || !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", fmt.Errorf("%w: work path %q is not inside the work folder", ErrWorkTreeUnreadable, p)
	}
	return path.Clean(p), nil
}

// OpenWorkFile opens a file of a listing for reading. It refuses
// (ErrWorkFileNotRegular) when the path is now a link or not a regular file,
// and (ErrWorkFileChanged) when its size or modification time differs from
// the listing. The reader returns ErrWorkFileChanged instead of io.EOF when
// the file changed while it was read. Retrying is the caller's choice (D6-4:
// once, then the export fails naming the file).
func OpenWorkFile(home, id string, f WorkFile) (io.ReadCloser, error) {
	work, err := SafeWorkDir(home, id)
	if err != nil {
		return nil, err
	}
	p, err := cleanWorkPath(f.Path, false)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	before, err := root.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrWorkFileNotRegular, f.Path)
	}
	if before.Size() != f.Size || !before.ModTime().Equal(f.ModTime) {
		return nil, fmt.Errorf("%w: %s", ErrWorkFileChanged, f.Path)
	}
	file, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !os.SameFile(before, after) {
		_ = file.Close()
		return nil, fmt.Errorf("%w: %s was replaced while being opened", ErrWorkFileNotRegular, f.Path)
	}
	return &stableReader{f: file, path: f.Path, size: after.Size(), mod: after.ModTime()}, nil
}

// stableReader reads one opened work file and reports ErrWorkFileChanged at
// the end when the bytes read, the size or the modification time no longer
// match what was opened.
type stableReader struct {
	f    *os.File
	path string
	size int64
	mod  time.Time
	read int64
}

func (r *stableReader) Read(b []byte) (int, error) {
	n, err := r.f.Read(b)
	r.read += int64(n)
	if r.read > r.size {
		return n, fmt.Errorf("%w: %s", ErrWorkFileChanged, r.path)
	}
	if errors.Is(err, io.EOF) {
		st, serr := r.f.Stat()
		if serr != nil {
			return n, serr
		}
		if r.read != r.size || st.Size() != r.size || !st.ModTime().Equal(r.mod) {
			return n, fmt.Errorf("%w: %s", ErrWorkFileChanged, r.path)
		}
	}
	return n, err
}

func (r *stableReader) Close() error { return r.f.Close() }
