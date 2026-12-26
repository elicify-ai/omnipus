// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// ClosedFolder is a folder that is closed as a whole, except for the listed
// places in it. Unlike a list of denied paths it also covers entries that do
// not exist yet: what appears in the folder while a child runs is closed to
// that child, and the child cannot create it.
type ClosedFolder struct {
	// DataFolder is the data folder as declared; it may lie behind a link.
	// Path is the closed folder relative to it, slash-separated.
	DataFolder, Path string

	// Readable and Writable are the places that stay open, relative to Path.
	// Every writable place is also readable. The folders on the way to a
	// readable place can be passed through and listed, nothing more.
	Readable, Writable []string
}

// workFolderPlacesClosed closes the folders that hold every work folder's
// installed programs and document cache, except for the places this child may
// use: the turn's own places, its allowances, and the folders granted to it
// that lie inside. A grant for a folder above opens nothing here.
func workFolderPlacesClosed(authored fspolicy.FSPolicy, in TurnPolicyInput) []ClosedFolder {
	if !filepath.IsAbs(in.HomePath) {
		return nil
	}
	home := filepath.Clean(in.HomePath)
	places := slices.Concat(authored.HomeGuard.OwnPlaces, in.AllowRoots)
	for _, granted := range slices.Concat([]string{authored.WorkDir}, authored.AllowedRoots, in.AllowedPaths) {
		places = append(places, fspolicy.AllowRoot{Path: granted, Writable: true})
	}

	return OpenInClosedFolders([]ClosedFolder{
		{DataFolder: home, Path: fspolicy.InstalledProgramsRoot},
		{DataFolder: home, Path: fspolicy.DocumentCacheRoot},
	}, places...)
}

// OpenInClosedFolders returns folders with places added to what stays open in
// the folder each lies in. A place in none of them changes nothing.
func OpenInClosedFolders(folders []ClosedFolder, places ...fspolicy.AllowRoot) []ClosedFolder {
	opened := slices.Clone(folders)
	for i := range opened {
		folder := &opened[i]
		folder.Readable, folder.Writable = slices.Clone(folder.Readable), slices.Clone(folder.Writable)
		for _, place := range places {
			rel, inside := folder.relative(place.Path)
			if !inside {
				continue
			}
			folder.Readable = addPlace(folder.Readable, rel)
			if place.Writable {
				folder.Writable = addPlace(folder.Writable, rel)
			}
		}
	}
	return opened
}

// spellings returns the folder's path below the data folder as declared and,
// when it differs, below the data folder as resolved. Nothing below the data
// folder is resolved: every folder there is made by Omnipus and never a link
// (environmentsetup refuses one).
func (f ClosedFolder) spellings() []string {
	name := filepath.FromSlash(f.Path)
	declared := filepath.Clean(f.DataFolder)
	paths := []string{filepath.Join(declared, name)}
	if resolved, _ := resolveSeatbeltPath(declared); resolved != declared {
		paths = append(paths, filepath.Join(resolved, name))
	}
	return paths
}

// leaveToClosedFolders returns writeDenied without the paths whose writes a
// closed folder already refuses. Such a path must not get a write deny of its
// own: that deny has no exceptions, so it would also close the writable places
// inside the path (the cache and temp folders inside the read-only programs).
// A path that a writable place of the closed folder contains keeps its deny,
// because there the closed folder refuses nothing.
func leaveToClosedFolders(writeDenied []string, folders []ClosedFolder) []string {
	return slices.DeleteFunc(slices.Clone(writeDenied), func(path string) bool {
		return slices.ContainsFunc(folders, func(f ClosedFolder) bool {
			rel, inside := f.relative(path)
			return inside && !slices.ContainsFunc(f.Writable, func(open string) bool { return relativeWithin(open, rel) })
		})
	})
}

// resolveRulePath is resolveSeatbeltPath for the path of a filesystem rule. In
// a closed folder only the way to that folder is resolved: a link in an own
// place is not followed.
func (rs *renderSeatbeltProfileState) resolveRulePath(path string) (target string, traversal []string) {
	for _, folder := range rs.policy.ClosedFolders {
		if rel, inside := folder.relative(path); inside {
			spellings := folder.spellings()
			_, traversal = resolveSeatbeltPath(folder.DataFolder)
			return filepath.Join(spellings[len(spellings)-1], rel), traversal
		}
	}
	return resolveSeatbeltPath(path)
}

// relative returns place relative to the folder when it is the folder or lies
// in it, in either spelling.
func (f ClosedFolder) relative(place string) (string, bool) {
	if !filepath.IsAbs(place) {
		return "", false
	}
	for _, base := range f.spellings() {
		if rel, err := filepath.Rel(base, filepath.Clean(place)); err == nil && filepath.IsLocal(rel) {
			return rel, true
		}
	}
	return "", false
}

// relativeWithin reports whether the relative path rel is outer or lies in it,
// compared by path element.
func relativeWithin(outer, rel string) bool {
	inner, err := filepath.Rel(outer, rel)
	return err == nil && filepath.IsLocal(inner)
}

// addPlace adds rel unless a place already in the list contains it.
func addPlace(list []string, rel string) []string {
	if slices.ContainsFunc(list, func(have string) bool { return relativeWithin(have, rel) }) {
		return list
	}
	return append(list, rel)
}

// renderClosedFolders writes one read deny and one write deny per closed
// folder, each with its open places as exceptions of that same rule: a
// separate allow after a deny would re-open it (see renderSeatbeltProfile's
// measured precedence). It belongs to the final deny block.
//
// The open places are named, never resolved: a link in place of one must not
// turn its target into an exception.
func (rs *renderSeatbeltProfileState) renderClosedFolders() error {
	if len(rs.policy.ClosedFolders) == 0 {
		return nil
	}
	rs.b.WriteString("\n;; --- Folders closed as a whole, entries that do not exist yet included ---\n")
	for _, folder := range rs.policy.ClosedFolders {
		if !filepath.IsAbs(folder.DataFolder) || !filepath.IsLocal(filepath.FromSlash(folder.Path)) {
			return fmt.Errorf("seatbelt: closed folder %q does not lie in a data folder (%q)", folder.Path, folder.DataFolder)
		}
		for _, path := range folder.spellings() {
			if err := validateSeatbeltPath(path); err != nil {
				return fmt.Errorf("seatbelt: closed folder %q: %w", path, err)
			}
			readOpen, writeOpen, err := openPlaceFilters(path, folder)
			if err != nil {
				return err
			}
			fmt.Fprintf(&rs.b, "(deny file-read* %s)\n", closedFolderFilter(path, readOpen))
			fmt.Fprintf(&rs.b, "(deny file-write* %s)\n", closedFolderFilter(path, writeOpen))
		}
	}
	return nil
}

// openPlaceFilters returns the filters for what stays open for reads and for
// writes in the closed folder at root.
func openPlaceFilters(root string, folder ClosedFolder) (read, write []string, err error) {
	filter := func(kind, rel string) (string, error) {
		if !filepath.IsLocal(rel) {
			return "", fmt.Errorf("seatbelt: open place %q does not lie in the closed folder %q", rel, root)
		}
		path := filepath.Join(root, rel)
		if err := validateSeatbeltPath(path); err != nil {
			return "", fmt.Errorf("seatbelt: open place %q: %w", path, err)
		}
		return fmt.Sprintf("(%s %q)", kind, path), nil
	}
	for _, rel := range folder.Readable {
		place, err := filter("subpath", rel)
		if err != nil {
			return nil, nil, err
		}
		read = append(read, place)
		for dir := filepath.Clean(rel); dir != "."; {
			dir = filepath.Dir(dir)
			onTheWay, err := filter("literal", dir)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(read, onTheWay) {
				read = append(read, onTheWay)
			}
		}
	}
	for _, rel := range folder.Writable {
		place, err := filter("subpath", rel)
		if err != nil {
			return nil, nil, err
		}
		write = append(write, place)
	}
	return read, write, nil
}

// closedFolderFilter matches everything at or below root except what open
// matches.
func closedFolderFilter(root string, open []string) string {
	all := fmt.Sprintf("(subpath %q)", root)
	if len(open) == 0 {
		return all
	}
	var b strings.Builder
	b.WriteString("(require-all " + all)
	for _, filter := range open {
		b.WriteString(" (require-not " + filter + ")")
	}
	b.WriteString(")")
	return b.String()
}
