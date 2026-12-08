package omnpkg

import (
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Values of details.reason on an unsafe_path refusal for names that only
// clash with another entry (LJ-16).
const (
	ReasonCaseOrUnicodeClash    = "case_or_unicode_clash"
	ReasonFileDirectoryConflict = "file_directory_conflict"
)

// CanonicalKey is the name two entries share when a case-insensitive or
// Unicode-normalising file system (macOS APFS, Windows NTFS) would store
// them as one: Unicode NFC, then full case folding (LJ-16). NFC is applied
// once more after folding, because folding can leave a sequence that is not
// in NFC.
func CanonicalKey(p string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(p)))
}

// ClashSet holds the canonical keys of every entry seen so far in one
// archive, listed or not (LJ-14, LJ-16). It is not safe for concurrent use.
type ClashSet struct {
	raw   map[string]bool   // exact entry names seen
	files map[string]string // canonical key -> spelling of a file
	dirs  map[string]string // canonical key -> spelling of a folder (explicit or implied by a path)
}

// NewClashSet returns an empty set.
func NewClashSet() *ClashSet {
	return &ClashSet{raw: map[string]bool{}, files: map[string]string{}, dirs: map[string]string{}}
}

// Add records one entry (a folder entry's name may end in "/") and refuses
// it when it clashes with an entry added before: the exact same name again
// is unsafe_entry_type "duplicate path" (the landed reader's rule); the same
// canonical key spelled differently is unsafe_path case_or_unicode_clash; a
// file whose key is also a folder (or the reverse) is unsafe_path
// file_directory_conflict. The refusal names this (the second) entry.
func (c *ClashSet) Add(name string, isDir bool) error {
	if c.raw[name] {
		return newErr(CodeUnsafeEntryType, "file", name, "reason", "duplicate path")
	}
	c.raw[name] = true
	trimmed := strings.TrimSuffix(name, "/")
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == '/' {
			if err := c.addDir(name, trimmed[:i]); err != nil {
				return err
			}
		}
	}
	if isDir {
		return c.addDir(name, trimmed)
	}
	key := CanonicalKey(trimmed)
	if _, ok := c.dirs[key]; ok {
		return unsafePath(name, ReasonFileDirectoryConflict)
	}
	if _, ok := c.files[key]; ok {
		return unsafePath(name, ReasonCaseOrUnicodeClash)
	}
	c.files[key] = trimmed
	return nil
}

// addDir records folder dir (implied by entry, or entry itself).
func (c *ClashSet) addDir(entry, dir string) error {
	key := CanonicalKey(dir)
	if _, ok := c.files[key]; ok {
		return unsafePath(entry, ReasonFileDirectoryConflict)
	}
	if prev, ok := c.dirs[key]; ok {
		if prev != dir {
			return unsafePath(entry, ReasonCaseOrUnicodeClash)
		}
		return nil
	}
	c.dirs[key] = dir
	return nil
}

// unsafePath builds an unsafe_path refusal naming file and reason.
func unsafePath(file, reason string) *PackageError {
	return newErr(CodeUnsafePath, "file", file, "reason", reason)
}
