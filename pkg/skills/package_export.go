package skills

// Store-side export of one installed skill for an Omnipus bundle (#1094
// slice B3; spec /workspace/logs/1094/spec-b3-skills.md D3-1, D3-3, D3-5,
// D3-11, D3-12, B3S-04). The bundle code in pkg/omnpkg calls these; it never
// walks a skill folder itself.
//
// The capture runs once under the skills mutation lock and records every
// file's size, executable bit and hash. The bundle writer reads the bytes
// later through ExportCapture.Open, which re-checks them against the
// capture, so a bundle always holds the captured snapshot or the export
// fails. Nothing outside skills/<slug>/ is opened (reads go through an
// os.Root over the skills folder, so a link swapped in later cannot lead
// outside it), and the credential store is never touched: export runs no
// secret check (D3-12).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Export refusal reasons (D3-5, B3S-04; the 422 skill_not_exportable
// details.reason values).
const (
	ExportRefusalLink        = "link"
	ExportRefusalSpecialFile = "special_file"
	ExportRefusalFileName    = "file_name"
	ExportRefusalTooLarge    = "too_large"
	// ExportRefusalUnreadable: a file that cannot be read, or keeps changing
	// after the one retry of the shared capture.
	ExportRefusalUnreadable = "unreadable"
	// ExportRefusalInvalidSkill: the instruction fails the install's check
	// (for example frontmatter name not equal to the folder). Not in the
	// frozen reason list yet: requested from BE1/CA in the BE3 report.
	ExportRefusalInvalidSkill = "invalid_skill"
)

// ErrSkillNotExportable marks a built-in skill (by key or by the built-in
// stamp): built-ins exist on every install and never travel (D3-1).
var ErrSkillNotExportable = errors.New("built-in skills are not exported")

// ErrSkillChangedDuringExport is returned while reading a captured file whose
// bytes no longer equal the capture.
var ErrSkillChangedDuringExport = errors.New("skill changed during export")

// ExportRefusalError is a skill that cannot go into a bundle as it is.
type ExportRefusalError struct {
	Slug   string
	File   string // path inside the skill folder ("" when no single file)
	Reason string // one of the ExportRefusal* constants
	Detail string // the install check's own reason text (invalid_skill only)
}

func (e *ExportRefusalError) Error() string {
	return fmt.Sprintf("skill %q cannot be exported: %s (%s)", e.Slug, e.Reason, e.File)
}

// ExportFile is one regular file of a captured skill.
type ExportFile struct {
	Path       string // slash-separated, relative to the skill folder
	Size       int64
	Executable bool
	SHA256     string
}

// ExportCapture is the coherent snapshot of one skill for a bundle.
type ExportCapture struct {
	Slug        string // the installed folder's slug
	DisplayName string // the loader's label: display_name, else H1, else name
	Revision    string // the skill's content revision at capture
	Files       []ExportFile
	Bytes       int64
	Hidden      []string // dot-named paths left out (left_out not_carried)
	dir         string
}

// ExportableSkill is one row of ExportableSkills.
type ExportableSkill struct {
	Slug        string
	DisplayName string
}

// CaptureForExport captures the installed skill whose key equals slug's key,
// under root's mutation lock. It returns ErrNotFound when no such skill is
// installed (or slug is not a valid name), ErrSkillNotExportable for a
// built-in, and *ExportRefusalError for a link, a special file, a file name
// the receiving install refuses, a folder over the skills limits, or an
// instruction the install's check refuses. Hidden (dot-named) paths are left
// out and listed in Hidden (spec Q-B3-1 A).
func CaptureForExport(root, slug string) (*ExportCapture, error) {
	return CaptureForExportFn(root, slug, nil)
}

// CaptureForExportFn is CaptureForExport with fn run on the capture while the
// mutation lock is still held, so the caller's own reads of the files (the
// shared rooted capture, spec D3-12) see the tree the walk listed, with no
// pipeline writer in between. An error from fn is returned as is.
func CaptureForExportFn(root, slug string, fn func(*ExportCapture) error) (*ExportCapture, error) {
	root = filepath.Clean(root)
	var out *ExportCapture
	var capErr error
	if err := WithMutationLock(root, func() error {
		out, capErr = captureForExportLocked(root, slug)
		if capErr == nil && fn != nil {
			capErr = fn(out)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if capErr != nil {
		return nil, capErr
	}
	return out, nil
}

func captureForExportLocked(root, slug string) (*ExportCapture, error) {
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("skill %q: %w", slug, ErrNotFound)
	}
	onDisk, present, err := resolveLiveFolder(root, slug)
	if err != nil {
		return nil, fmt.Errorf("export skill %q: %w", slug, err)
	}
	if !present {
		return nil, fmt.Errorf("skill %q: %w", slug, ErrNotFound)
	}
	dir := filepath.Join(root, onDisk)
	if IsBuiltin(onDisk) || isStampedBuiltin(dir) {
		return nil, fmt.Errorf("skill %q: %w", onDisk, ErrSkillNotExportable)
	}
	if _, err = os.Lstat(filepath.Join(dir, "SKILL.md")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("skill %q has no SKILL.md: %w", onDisk, ErrNotFound)
		}
		return nil, fmt.Errorf("export skill %q: %w", onDisk, err)
	}
	// Every read goes through a root at the skill folder: no path, link or
	// replaced parent folder can lead outside it (spec D3-12).
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("export skill %q: %w", onDisk, err)
	}
	defer r.Close()

	c := &ExportCapture{Slug: onDisk, dir: dir}
	var instruction []byte
	var entries []treeEntry
	folded := map[string]string{}
	count := 0
	refuse := func(rel, reason string) error {
		return &ExportRefusalError{Slug: onDisk, File: rel, Reason: reason}
	}
	err = walkSkillTree(dir, func(rel, abs string, _ fs.DirEntry, fi os.FileInfo) error {
		if hiddenPath(rel) {
			c.Hidden = append(c.Hidden, rel)
			return nil
		}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return refuse(rel, ExportRefusalLink)
		case !fi.Mode().IsRegular():
			return refuse(rel, ExportRefusalSpecialFile)
		}
		// The receiving install publishes through the pipeline's save check,
		// which refuses these names (captureStaged → validateRelPath); two
		// paths equal but for letter case cannot both exist on every system.
		if validateRelPath(rel, true) != nil {
			return refuse(rel, ExportRefusalFileName)
		}
		if _, dup := folded[strings.ToLower(rel)]; dup {
			return refuse(rel, ExportRefusalFileName)
		}
		folded[strings.ToLower(rel)] = rel
		count++
		size := fi.Size()
		limit := MaxSkillFileBytes
		isInstr := rel == "SKILL.md"
		if isInstr {
			limit = MaxSkillMarkdownBytes
		}
		if count > MaxSkillFiles || size > limit || c.Bytes+size > MaxSkillFolderBytes {
			return refuse(rel, ExportRefusalTooLarge)
		}
		probeOpen("export", abs)
		sum, kept, readErr := hashRootFile(r, rel, size, isInstr)
		if readErr != nil {
			return fmt.Errorf("export skill %q: read %s: %w", onDisk, rel, readErr)
		}
		if isInstr {
			instruction = kept
		}
		exec := fi.Mode().Perm()&0o111 != 0
		c.Bytes += size
		c.Files = append(c.Files, ExportFile{Path: rel, Size: size, Executable: exec, SHA256: sum})
		entries = append(entries, treeEntry{Path: rel, Exec: exec, Size: size, SHA256: sum})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(c.Files, func(i, j int) bool { return c.Files[i].Path < c.Files[j].Path })
	sort.Strings(c.Hidden)
	// The one admission check (spec D3-5): what install accepts, minus the
	// secret check.
	files := make([]PackageSkillFile, 0, len(c.Files))
	for _, f := range c.Files {
		files = append(files, PackageSkillFile{Path: f.Path, Size: f.Size})
	}
	if vErr := ValidatePackageSkill(onDisk, instruction, files); vErr != nil {
		var pe *PackageSkillError
		if errors.As(vErr, &pe) {
			return nil, &ExportRefusalError{Slug: onDisk, File: pe.File, Reason: ExportRefusalInvalidSkill, Detail: pe.Reason}
		}
		return nil, vErr
	}
	c.Revision = revisionOfEntries(entries)
	c.DisplayName = skillDisplayName(dir, onDisk, instruction)
	return c, nil
}

// hiddenPath reports a path with a dot-named component (control entries are
// already skipped by walkSkillTree).
func hiddenPath(rel string) bool {
	for _, comp := range strings.Split(rel, "/") {
		if strings.HasPrefix(comp, ".") {
			return true
		}
	}
	return false
}

// hashRootFile reads name through r, after checking the open handle is a
// regular file, expecting exactly size bytes (the size the walk recorded).
// Fewer or more bytes fail with ErrSkillChangedDuringExport; at most size+1
// bytes are read. keep returns the bytes as well (the instruction only).
func hashRootFile(r *os.Root, name string, size int64, keep bool) (sum string, kept []byte, err error) {
	f, err := r.Open(filepath.FromSlash(name))
	if err != nil {
		return "", nil, errors.Join(ErrSkillChangedDuringExport, err)
	}
	defer f.Close()
	if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is no longer a regular file: %w", name, ErrSkillChangedDuringExport)
	}
	h := sha256.New()
	var w io.Writer = h
	var buf bytes.Buffer
	if keep {
		w = io.MultiWriter(h, &buf)
	}
	n, err := io.Copy(w, io.LimitReader(f, size+1))
	if err != nil {
		return "", nil, err
	}
	if n != size {
		return "", nil, fmt.Errorf("%s has %d bytes, expected %d: %w", name, n, size, ErrSkillChangedDuringExport)
	}
	if keep {
		kept = buf.Bytes()
	}
	return hex.EncodeToString(h.Sum(nil)), kept, nil
}

// skillDisplayName is the loader's label rule (loader.go, SkillInfo.Name):
// metadata.display_name, else the Markdown H1, else the frontmatter name,
// else the folder slug.
func skillDisplayName(dir, slug string, instruction []byte) string {
	md := (&SkillsLoader{}).parseSkillMetadata(filepath.Join(dir, "SKILL.md"), instruction)
	name := slug
	if md.Name != "" {
		name = md.Name
	}
	if md.DisplayName != "" {
		name = md.DisplayName
	}
	return name
}

// Open returns the captured bytes of path. Reading fails with
// ErrSkillChangedDuringExport when the file no longer matches the capture.
func (c *ExportCapture) Open(path string) (io.ReadCloser, error) {
	var file *ExportFile
	for i := range c.Files {
		if c.Files[i].Path == path {
			file = &c.Files[i]
			break
		}
	}
	if file == nil {
		return nil, fmt.Errorf("skill %q: %q is not a captured file", c.Slug, path)
	}
	if info, err := os.Lstat(c.dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("skill %q: folder replaced: %w", c.Slug, ErrSkillChangedDuringExport)
	}
	r, err := os.OpenRoot(c.dir)
	if err != nil {
		return nil, err
	}
	probeOpen("export", filepath.Join(c.dir, filepath.FromSlash(file.Path)))
	f, err := r.Open(filepath.FromSlash(file.Path))
	if err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("skill %q: open %s: %w", c.Slug, file.Path, errors.Join(ErrSkillChangedDuringExport, err))
	}
	if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		_ = r.Close()
		return nil, fmt.Errorf("skill %q: %s is no longer a regular file: %w", c.Slug, file.Path, ErrSkillChangedDuringExport)
	}
	return &verifyingReader{f: f, root: r, want: *file, slug: c.Slug, h: sha256.New()}, nil
}

// verifyingReader passes a captured file's bytes through and fails the read
// when they differ from the capture.
type verifyingReader struct {
	f    *os.File
	root *os.Root
	want ExportFile
	slug string
	h    hash.Hash
	n    int64
}

func (v *verifyingReader) changed() error {
	return fmt.Errorf("skill %q: %s: %w", v.slug, v.want.Path, ErrSkillChangedDuringExport)
}

func (v *verifyingReader) Read(p []byte) (int, error) {
	k, err := v.f.Read(p)
	if k > 0 {
		v.n += int64(k)
		if v.n > v.want.Size {
			return 0, v.changed()
		}
		_, _ = v.h.Write(p[:k])
	}
	if err == io.EOF {
		if v.n != v.want.Size || hex.EncodeToString(v.h.Sum(nil)) != v.want.SHA256 {
			return k, v.changed()
		}
	}
	return k, err
}

func (v *verifyingReader) Close() error {
	return errors.Join(v.f.Close(), v.root.Close())
}

// ExportableSkills lists the exportable skills of root (D3-1): real folders
// directly under root with a valid slug and a SKILL.md, not a built-in by key
// and not carrying the built-in stamp. Order: skill key, then slug (B3S-01).
// It takes no lock: it only reads names and instructions for display.
func ExportableSkills(root string) ([]ExportableSkill, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("list skills folder: %w", err)
	}
	var out []ExportableSkill
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name[0] == '.' || !ValidSlug(name) || IsBuiltin(name) {
			continue
		}
		dir := filepath.Join(root, name)
		if isStampedBuiltin(dir) {
			continue
		}
		md := filepath.Join(dir, "SKILL.md")
		info, err := os.Lstat(md)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("list skill %q: %w", name, err)
		}
		row := ExportableSkill{Slug: name, DisplayName: name}
		if info.Mode().IsRegular() {
			// An unreadable or oversized instruction keeps the slug as its
			// label here; CaptureForExport refuses it with its reason.
			if content, readErr := readBoundedInstruction("metadata", md, "SKILL.md"); readErr == nil {
				row.DisplayName = skillDisplayName(dir, name, content)
			}
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		ki, kj := SkillKey(out[i].Slug), SkillKey(out[j].Slug)
		if ki != kj {
			return ki < kj
		}
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}
