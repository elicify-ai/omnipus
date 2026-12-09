// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Work-file listing for export (#1094 B6, B6W-04, D6-1, D6-4 (b)).
//
// This file opens nothing: every folder comes from the caller's ListFunc,
// which in production is BE2's no-follow directory listing of base S6. Here
// only the classification lives: what travels, what is left out and why.
// Links (mount links included, Q124) are reported by name, never resolved.
// The bytes of each listed file are read later with BE2's CaptureFileIn,
// which refuses a file swapped since the listing (file_changed).

// Reasons a work-tree entry is left out of a bundle (the plan's left_out rows).
const (
	WorkLeftOutVersionHistory = "version_history" // a .git folder or file, at any depth
	WorkLeftOutLink           = "link"            // a link, mount links included
	WorkLeftOutSpecialFile    = "special_file"    // pipe, socket, device
	// WorkLeftOutRuntime: a program installed for this computer under
	// work/.omnipus (CA ruling 3 Dec 2026, 17:30Z); reinstalled on the other
	// computer. The path is .omnipus/env/<runtime>, or .omnipus when no
	// runtime folder can be named.
	WorkLeftOutRuntime = "runtime"
)

// RuntimesDirName is the reserved folder at the root of work/ that holds the
// installed runtimes (pkg/environmentsetup: .omnipus/env). It is never
// exported and never walked: only the names of the runtime folders directly
// under .omnipus/env are listed, and nothing under them is opened.
const RuntimesDirName = ".omnipus"

const runtimesEnvName = "env"

// ErrWorkTreeUnreadable: a folder of the work tree cannot be listed. Never
// skipped quietly: an export that silently missed a folder would look complete.
var ErrWorkTreeUnreadable = errors.New("workspace: work files cannot be listed")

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

// WorkRel is the home-relative, slash-separated path of workspaces/<id>/work.
func WorkRel(id string) (string, error) {
	if !safeID(id) {
		return "", fmt.Errorf("%w: %q", ErrInvalidWorkspaceID, id)
	}
	return path.Join("workspaces", id, "work"), nil
}

// ListWorkFiles lists the regular files under workspaces/<id>/work/<sub>
// (sub "" = the whole tree) through list, which must not follow links. A
// .git entry at any depth, links and special files are left out with their
// reason; a .git folder is not entered. Empty folders produce nothing. A work
// tree that was never made has an empty listing; a sub-folder that is
// missing, a link or not a folder is an error.
func ListWorkFiles(id, sub string, list ListFunc) (WorkTree, error) {
	work, err := WorkRel(id)
	if err != nil {
		return WorkTree{}, err
	}
	start, err := cleanWorkPath(sub, true)
	if err != nil {
		return WorkTree{}, err
	}
	if list == nil {
		return WorkTree{}, errors.New("workspace: ListWorkFiles needs a lister")
	}
	if start == RuntimesDirName || strings.HasPrefix(start, RuntimesDirName+"/") {
		return WorkTree{}, fmt.Errorf("%w: %s holds installed runtimes, which are never exported", ErrWorkTreeUnreadable, start)
	}
	if start != "." {
		if err := checkSubFolder(work, start, list); err != nil {
			return WorkTree{}, err
		}
	}

	var tree WorkTree
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := list(path.Join(work, dir))
		if err != nil {
			if dir == "." && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, dir, err)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, d := range entries {
			p := path.Join(dir, d.Name())
			switch {
			case dir == "." && d.Name() == RuntimesDirName && d.IsDir() && d.Type()&fs.ModeSymlink == 0:
				rows, err := runtimeRows(work, list)
				if err != nil {
					return err
				}
				tree.LeftOut = append(tree.LeftOut, rows...)
			case d.Name() == ".git":
				tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutVersionHistory})
			case d.Type()&fs.ModeSymlink != 0:
				tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutLink})
			case d.IsDir():
				if err := walk(p); err != nil {
					return err
				}
			case d.Type().IsRegular():
				fi, err := d.Info()
				if err != nil {
					return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, p, err)
				}
				tree.Files = append(tree.Files, WorkFile{Path: p, Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime()})
			default:
				tree.LeftOut = append(tree.LeftOut, WorkLeftOut{Path: p, Reason: WorkLeftOutSpecialFile})
			}
		}
		return nil
	}
	if err := walk(start); err != nil {
		return WorkTree{}, err
	}
	return tree, nil
}

// runtimeRows names the installed runtimes: one row per real folder directly
// under work/.omnipus/env, found with two listings (.omnipus, then env) and
// nothing deeper. Without a runtime folder to name, one row names .omnipus.
func runtimeRows(work string, list ListFunc) ([]WorkLeftOut, error) {
	meta := path.Join(work, RuntimesDirName)
	entries, err := list(meta)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, RuntimesDirName, err)
	}
	hasEnv := false
	for _, e := range entries {
		if e.Name() == runtimesEnvName && e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			hasEnv = true
		}
	}
	var rows []WorkLeftOut
	if hasEnv {
		envEntries, err := list(path.Join(meta, runtimesEnvName))
		if err != nil {
			return nil, fmt.Errorf("%w: %s/%s: %w", ErrWorkTreeUnreadable, RuntimesDirName, runtimesEnvName, err)
		}
		sort.Slice(envEntries, func(i, j int) bool { return envEntries[i].Name() < envEntries[j].Name() })
		for _, e := range envEntries {
			if e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
				rows = append(rows, WorkLeftOut{Path: path.Join(RuntimesDirName, runtimesEnvName, e.Name()), Reason: WorkLeftOutRuntime})
			}
		}
	}
	if len(rows) == 0 {
		rows = append(rows, WorkLeftOut{Path: RuntimesDirName, Reason: WorkLeftOutRuntime})
	}
	return rows, nil
}

// checkSubFolder confirms that every component of start is a real folder in
// its parent's listing (never a link), so a sub-folder walk cannot begin
// behind a link.
func checkSubFolder(work, start string, list ListFunc) error {
	dir := "."
	for _, name := range strings.Split(start, "/") {
		entries, err := list(path.Join(work, dir))
		if err != nil {
			return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, dir, err)
		}
		found := false
		for _, e := range entries {
			if e.Name() != name {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() {
				return fmt.Errorf("%w: %s is not a folder", ErrWorkTreeUnreadable, path.Join(dir, name))
			}
			found = true
		}
		if !found {
			return fmt.Errorf("%w: %s: %w", ErrWorkTreeUnreadable, path.Join(dir, name), fs.ErrNotExist)
		}
		dir = path.Join(dir, name)
	}
	return nil
}

// cleanWorkPath turns a slash-separated work-relative path into its clean
// form, refusing anything that is not a plain local path.
func cleanWorkPath(p string, allowRoot bool) (string, error) {
	if p == "" && allowRoot {
		return ".", nil
	}
	if p == "" || strings.Contains(p, `\`) || !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", fmt.Errorf("%w: work path %q is not inside the work folder", ErrWorkTreeUnreadable, p)
	}
	return path.Clean(p), nil
}
