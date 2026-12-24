// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package filegrep

import (
	"io/fs"
	"strings"
	"time"
)

// FileTypeOther is the type of a file whose extension is in none of the six
// named sets, or that has no extension.
const FileTypeOther = "other"

// fileTypeSet is one named file type and its extensions (lower case, no dot).
type fileTypeSet struct {
	id   string
	exts []string
}

// fileTypeSets is the one list of named file types in the code base. The
// Library screen and the agent grep tool both use it through this package.
var fileTypeSets = []fileTypeSet{
	{"documents", []string{"doc", "docx", "odt", "rtf", "txt", "md", "markdown", "pages"}},
	{"spreadsheets", []string{"xls", "xlsx", "xlsm", "ods", "csv", "tsv", "numbers"}},
	{"slides", []string{"ppt", "pptx", "odp", "key"}},
	{"pdfs", []string{"pdf"}},
	{"images", []string{"png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "tif", "tiff", "heic", "heif", "avif"}},
	{"code", []string{
		"go", "py", "js", "jsx", "ts", "tsx", "mjs", "cjs", "java", "kt", "swift", "c", "h", "cpp", "hpp",
		"cs", "rs", "rb", "php", "sh", "bash", "zsh", "ps1", "sql", "html", "css", "scss", "json", "yaml",
		"yml", "toml", "xml",
	}},
}

// extToType maps each listed extension to its type id.
var extToType = func() map[string]string {
	m := make(map[string]string)
	for _, set := range fileTypeSets {
		for _, ext := range set.exts {
			m[ext] = set.id
		}
	}
	return m
}()

// FileTypeIDs returns the seven file type ids in display order: the six
// named sets, then FileTypeOther.
func FileTypeIDs() []string {
	ids := make([]string, 0, len(fileTypeSets)+1)
	for _, set := range fileTypeSets {
		ids = append(ids, set.id)
	}
	return append(ids, FileTypeOther)
}

// IsFileType reports whether id is one of the seven file type ids.
func IsFileType(id string) bool {
	if id == FileTypeOther {
		return true
	}
	for _, set := range fileTypeSets {
		if set.id == id {
			return true
		}
	}
	return false
}

// FileTypeOf returns the file type id of a file name. The extension is the
// text after the last dot, letter case ignored; a name with no dot, a name
// whose only dot is its first character, and a name ending in a dot have no
// extension and are FileTypeOther.
func FileTypeOf(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i == len(name)-1 {
		return FileTypeOther
	}
	if id, ok := extToType[strings.ToLower(name[i+1:])]; ok {
		return id
	}
	return FileTypeOther
}

// HasFilter reports whether any type, date or size filter is set.
func (o Options) HasFilter() bool {
	return len(o.FileTypes) > 0 || o.hasMetaBound()
}

// HasCreatedBound reports whether a creation-time bound is set.
func (o Options) HasCreatedBound() bool {
	return o.HasCreatedAfter || o.HasCreatedBefore
}

func (o Options) hasMetaBound() bool {
	return o.HasMinSizeBytes || o.HasMaxSizeBytes || o.HasModifiedAfter || o.HasModifiedBefore ||
		o.HasCreatedBound()
}

// fileMeta is a file's metadata as read through an authorised Stat of its
// name (never a cached directory-entry record).
type fileMeta struct {
	known   bool
	size    int64
	modTime time.Time
	created time.Time // set only while a created bound is set
	info    fs.FileInfo
}

// stamp copies the metadata onto a file hit.
func (m fileMeta) stamp(h Hit) Hit {
	if m.known {
		h.Size = m.size
		h.ModTime = m.modTime
		h.Created = m.created
	}
	return h
}

// metaBytes is what a hit's metadata adds to the output budget: two 64-bit
// numbers and up to three timestamps, as a caller renders them.
func metaBytes(h Hit) int {
	n := 0
	if !h.ModTime.IsZero() {
		n += 20 + len(time.RFC3339Nano)
	}
	if !h.Created.IsZero() {
		n += len(time.RFC3339Nano)
	}
	return n
}

// perFileFailure decides what a failed per-file read means: when the root
// itself no longer answers, the root is lost (returned as the error, which
// walkRoot reports as root_lost); otherwise the file is counted as a
// per-file problem and skipped.
func (s *state) perFileFailure(root Root) error {
	if _, rootErr := fs.Stat(root.FS, "."); rootErr != nil {
		return rootErr
	}
	s.countSkippedProblem()
	return nil
}

// readMeta reads a file's metadata through the root's own Stat, which is
// where the caller's protected-file check runs. ok is false when the file
// was skipped (counted as a per-file problem); err is a lost root.
func (s *state) readMeta(root Root, rel string) (meta fileMeta, ok bool, err error) {
	info, statErr := fs.Stat(root.FS, rel)
	if statErr != nil {
		return fileMeta{}, false, s.perFileFailure(root)
	}
	if !info.Mode().IsRegular() {
		// Listed as a regular file, no longer one when read.
		s.countSkippedProblem()
		return fileMeta{}, false, nil
	}
	return fileMeta{known: true, size: info.Size(), modTime: info.ModTime(), info: info}, true, nil
}

// sizeAndModifiedPass applies the size bounds (both inclusive) and the
// modified bounds (start inclusive, end exclusive).
func (s *state) sizeAndModifiedPass(meta fileMeta) bool {
	o := s.opts
	if o.HasMinSizeBytes && meta.size < o.MinSizeBytes {
		return false
	}
	if o.HasMaxSizeBytes && meta.size > o.MaxSizeBytes {
		return false
	}
	return inHalfOpen(meta.modTime, o.HasModifiedAfter, o.ModifiedAfter, o.HasModifiedBefore, o.ModifiedBefore)
}

// inHalfOpen reports whether t is on or after the start (when set) and
// strictly before the end (when set).
func inHalfOpen(t time.Time, hasStart bool, start time.Time, hasEnd bool, end time.Time) bool {
	if hasStart && t.Before(start) {
		return false
	}
	if hasEnd && !t.Before(end) {
		return false
	}
	return true
}

// admitCandidate runs the filter checks on one candidate file, in order:
// type, then (with a date or size bound) the regular-file check, the
// authorised metadata read, size, modified and created. Each rejection is
// counted once, at the first check that fails. admitted is false for a
// rejected or skipped file; err is a lost root.
func (s *state) admitCandidate(root Root, e fs.DirEntry, name, rel string) (meta fileMeta, admitted bool, err error) {
	if len(s.types) > 0 && !s.types[FileTypeOf(name)] {
		s.res.Stats.FilesFilteredType++
		return fileMeta{}, false, nil
	}
	if !s.opts.hasMetaBound() {
		return fileMeta{}, true, nil
	}
	if !e.Type().IsRegular() {
		// No file size or dates to judge.
		s.res.Stats.FilesFilteredMetadata++
		return fileMeta{}, false, nil
	}
	meta, ok, err := s.readMeta(root, rel)
	if err != nil || !ok {
		return fileMeta{}, false, err
	}
	if !s.sizeAndModifiedPass(meta) {
		s.res.Stats.FilesFilteredMetadata++
		return fileMeta{}, false, nil
	}
	if !s.opts.HasCreatedBound() {
		return meta, true, nil
	}
	return s.admitCreated(root, rel, meta)
}

// admitCreated reads the creation time (only ever with a created bound) and
// applies the created bounds. Unknown never matches and is counted in
// FilesWithoutCreatedDate as well as FilesFilteredMetadata; a failed read is
// a per-file problem, or a lost root.
func (s *state) admitCreated(root Root, rel string, meta fileMeta) (fileMeta, bool, error) {
	created, known, err := createdTime(root, rel, meta.info)
	if err != nil {
		return fileMeta{}, false, s.perFileFailure(root)
	}
	if !known {
		s.res.Stats.FilesFilteredMetadata++
		s.res.Stats.FilesWithoutCreatedDate++
		return fileMeta{}, false, nil
	}
	o := s.opts
	if !inHalfOpen(created, o.HasCreatedAfter, o.CreatedAfter, o.HasCreatedBefore, o.CreatedBefore) {
		s.res.Stats.FilesFilteredMetadata++
		return fileMeta{}, false, nil
	}
	meta.created = created
	return meta, true, nil
}

// fileHitMeta returns the metadata for a regular file about to become a hit:
// the candidate's own record when the filters already read it, otherwise one
// authorised read now. ok is false when the read was refused or failed (the
// file is skipped and counted); err is a lost root.
func (s *state) fileHitMeta(root Root, rel string, meta fileMeta) (fileMeta, bool, error) {
	if meta.known {
		return meta, true, nil
	}
	return s.readMeta(root, rel)
}

// scanMeta returns the metadata stamped on a file's content hits: the
// candidate's own record when the walk already read it, otherwise the
// record of the handle the root's guarded Open just admitted for the scan.
// ok is false when that record cannot be read (the file is skipped and
// counted); err is a lost root.
func (s *state) scanMeta(job scanJob, f fs.File) (fileMeta, bool, error) {
	if job.meta.known {
		return job.meta, true, nil
	}
	info, err := f.Stat()
	if err != nil {
		return fileMeta{}, false, s.perFileFailure(job.root)
	}
	return fileMeta{known: true, size: info.Size(), modTime: info.ModTime(), info: info}, true, nil
}

// chargeFileHits stamps one file's finished content hits with its metadata
// and charges them to the shared result, in order.
func (s *state) chargeFileHits(hits []Hit, meta fileMeta) error {
	for _, h := range hits {
		if err := s.chargeOutput(meta.stamp(h)); err != nil {
			return err
		}
	}
	return nil
}
