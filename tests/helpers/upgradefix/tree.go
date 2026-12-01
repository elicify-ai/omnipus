package upgradefix

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Entry is one path of a fingerprint: its own FileInfo (to detect same-bytes
// atomic replacements by inode) and its bytes (a symlink's target text).
type Entry struct {
	Info fs.FileInfo
	Body []byte
}

// Tree is the whole-folder fingerprint: every file, folder and link by its
// slash-free relative name. There is no hand-maintained list of files.
type Tree map[string]Entry

// ReadTree fingerprints every path under home. A symlink is recorded as
// itself and never followed: the fixture's real workspace mount is a symlink
// inside the folder to a host directory outside it, so the entry carries the
// link's own lstat metadata and its target text (CHECK round 4 N22). A
// retargeted, retyped or replaced link still changes the fingerprint.
func ReadTree(t testing.TB, home string) Tree {
	t.Helper()
	out := Tree{}
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		var body []byte
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, linkErr := os.Readlink(path)
			if linkErr != nil {
				return linkErr
			}
			body = []byte(target)
		case !entry.IsDir():
			if body, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		out[rel] = Entry{Info: info, Body: body}
		return nil
	})
	if err != nil {
		t.Fatalf("read the data folder fingerprint: %v", err)
	}
	return out
}

// IgnoreLocksAndTemps is the filter of "no write" comparisons: a sidecar lock
// file and a stray atomic-write temp are not conversion or repair writes.
func IgnoreLocksAndTemps(rel string) bool {
	base := filepath.Base(rel)
	return strings.HasSuffix(base, ".lock") || strings.HasPrefix(base, ".tmp-")
}

// Digest hashes names, modes and bytes of every entry the filter keeps
// (a nil filter keeps all).
func (tr Tree) Digest(ignore func(rel string) bool) [32]byte {
	keys := make([]string, 0, len(tr))
	for key := range tr {
		if ignore != nil && ignore(key) {
			continue
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	hash := sha256.New()
	for _, key := range keys {
		entry := tr[key]
		fmt.Fprintf(hash, "%q:%o:%d:", key, entry.Info.Mode(), len(entry.Body))
		hash.Write(entry.Body)
	}
	return [32]byte(hash.Sum(nil))
}

// Links lists the symlink entries of a fingerprint, sorted.
func (tr Tree) Links() []string {
	var links []string
	for name, entry := range tr {
		if entry.Info.Mode()&os.ModeSymlink != 0 {
			links = append(links, name)
		}
	}
	slices.Sort(links)
	return links
}

// FilesUnchangedProblems lists every difference between two fingerprints that
// a start with no write must not cause: a name, mode or byte that differs, a
// same-bytes atomic replacement (a different inode) or a changed modification
// time of a file or link. Folders are compared by name and mode only: a
// sidecar lock appearing in a folder changes the folder's own time and is not
// a write of a file. The filter drops sidecar locks and temp files.
func FilesUnchangedProblems(before, after Tree, ignore func(rel string) bool) []string {
	var problems []string
	if before.Digest(ignore) != after.Digest(ignore) {
		problems = append(problems, "names, modes or bytes differ")
	}
	for name, old := range before {
		if ignore != nil && ignore(name) {
			continue
		}
		current, ok := after[name]
		if !ok {
			problems = append(problems, "missing afterwards: "+name)
			continue
		}
		if old.Info.IsDir() {
			continue
		}
		if !os.SameFile(old.Info, current.Info) {
			problems = append(problems, "same-bytes atomic rewrite (new inode): "+name)
		}
		if !old.Info.ModTime().Equal(current.Info.ModTime()) {
			problems = append(problems, "modification time changed: "+name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok && (ignore == nil || !ignore(name)) {
			problems = append(problems, "new path: "+name)
		}
	}
	slices.Sort(problems)
	return problems
}
