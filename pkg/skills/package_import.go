package skills

// Store-side helpers for importing skills from an Omnipus bundle (#1094
// slice B3; spec /workspace/logs/1094/spec-b3-skills.md D3-6, D3-7, D3-9,
// D3-10, B3S-12, B3S-21). Installing goes through ApplyChange (KindInstall)
// like every other install; these helpers add only what the import needs
// and the package did not export: the reader's content check, the name
// rewrite of a renamed copy, the taken-name set for the slug allocator, a
// pre-minted generation, and the generation-guarded removal used by the
// import's undo (live and at start-up). For an import's Replace (B3R-03,
// B3R-05, B3R-07, D3-13): the read-only restore admission CanRestore, the
// before-image capture and unpack, and the guarded restore.

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PackageSkillFile is one file of a bundled skill as the bundle reader sees
// it: its path inside the skill folder and its size.
type PackageSkillFile struct {
	Path       string
	Size       int64
	SHA256     string // used by PackageRevision only
	Executable bool   // used by PackageRevision only
}

// PackageSkillError is a bundled skill that fails the skills content check.
type PackageSkillError struct {
	Slug   string
	File   string // "" when the refusal is about the whole skill
	Reason string // the pipeline's own reason text
}

func (e *PackageSkillError) Error() string {
	if e.File == "" {
		return fmt.Sprintf("skill %q: %s", e.Slug, e.Reason)
	}
	return fmt.Sprintf("skill %q, %s: %s", e.Slug, e.File, e.Reason)
}

// ValidatePackageSkill runs the skills content check on a bundled skill
// without the secret check (B3S-12): a valid slug, paths the install's save
// check accepts, SKILL.md present with frontmatter name equal to slug, and
// the skills size limits. instruction is the bytes of SKILL.md.
func ValidatePackageSkill(slug string, instruction []byte, files []PackageSkillFile) error {
	fail := func(file, reason string) error {
		return &PackageSkillError{Slug: slug, File: file, Reason: reason}
	}
	if !ValidSlug(slug) {
		return fail("", fmt.Sprintf("%q is not a valid skill name", slug))
	}
	entries := make(map[string]treeEntry, len(files))
	folded := make(map[string]bool, len(files))
	for _, f := range files {
		if r := validateRelPath(f.Path, true); r != nil {
			return fail(f.Path, r.reason)
		}
		key := strings.ToLower(f.Path)
		if folded[key] {
			return fail(f.Path, fmt.Sprintf("'%s' differs from another file only by letter case", f.Path))
		}
		folded[key] = true
		if f.Size < 0 {
			return fail(f.Path, "negative size")
		}
		entries[f.Path] = treeEntry{Path: f.Path, Size: f.Size}
	}
	md, ok := entries["SKILL.md"]
	if !ok {
		return fail("SKILL.md", "the skill has no SKILL.md")
	}
	if md.Size != int64(len(instruction)) {
		return fail("SKILL.md", fmt.Sprintf("SKILL.md is %d bytes, but %d bytes were read", md.Size, len(instruction)))
	}
	md.content = instruction
	entries["SKILL.md"] = md
	if r := validateState(slug, entries, stagedMetadata); r != nil {
		file := ""
		if validateInstructionFor(slug, instruction, stagedMetadata) != "" || int64(len(instruction)) > MaxSkillMarkdownBytes {
			file = "SKILL.md"
		} else if big := firstOverFileLimit(entries); big != "" {
			file = big
		}
		return fail(file, r.reason)
	}
	return nil
}

func firstOverFileLimit(entries map[string]treeEntry) string {
	for _, p := range sortedPaths(entries) {
		if entries[p].Size > MaxSkillFileBytes {
			return p
		}
	}
	return ""
}

// ErrNameNotRewritable: the instruction's name cannot be changed by the copy
// rule's line rewrite (quoted key, flow mapping, "name :" and similar).
var ErrNameNotRewritable = errors.New("name_not_rewritable")

// RenameForImport returns the instruction with its frontmatter `name:` value
// set to slug through the copy rule's transform (every other byte unchanged,
// spec D3-9), and re-runs the instruction check with the new slug. When the
// result does not pass, it returns ErrNameNotRewritable.
func RenameForImport(instruction []byte, slug string) ([]byte, error) {
	out := rewriteFrontmatterName(instruction, slug)
	if reason := validateInstructionFor(slug, out, stagedMetadata); reason != "" {
		return nil, fmt.Errorf("skill %q: %w: %s", slug, ErrNameNotRewritable, reason)
	}
	return out, nil
}

// PackageRevision is the content revision (ContentRevision's definition) of
// a bundled skill's files, from their paths, hashes and executable bits.
func PackageRevision(files []PackageSkillFile) string {
	entries := make([]treeEntry, 0, len(files))
	for _, f := range files {
		entries = append(entries, treeEntry{Path: f.Path, Exec: f.Executable, Size: f.Size, SHA256: f.SHA256})
	}
	return revisionOfEntries(entries)
}

// TakenSkillKeys returns the skill keys a new skill under root cannot take
// (D3-9): every entry directly under root except dot-entries (a file there
// blocks the publishing rename too), and every current built-in key.
func TakenSkillKeys(root string) (map[string]struct{}, error) {
	taken := map[string]struct{}{}
	for _, b := range DefaultSkillNames() {
		taken[SkillKey(b)] = struct{}{}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return taken, nil
		}
		return nil, fmt.Errorf("list skills folder: %w", err)
	}
	for _, e := range entries {
		if name := e.Name(); name != "" && name[0] != '.' {
			taken[SkillKey(name)] = struct{}{}
		}
	}
	return taken, nil
}

// NewImportGeneration mints the generation an import writes into its journal
// before installing a skill (D3-7). It has the pipeline's generation format.
func NewImportGeneration() string { return newGeneration() }

// ImportedSkillRemoval is the result of RemoveImportedSkill.
type ImportedSkillRemoval struct {
	Removed bool   // false: absent, or not the import's skill (another generation)
	Warning string // a best-effort cleanup that did not complete (grant removal)
}

// RemoveImportedSkill removes skill slug under root only when its folder
// carries generation (B3S-21). Inside one mutation lock it first settles
// skills/.swap leftovers with the start-up recovery rule (recoverSwaps: an
// interrupted delete is put back), then re-reads the generation and, when
// equal, runs the pipeline's delete with the current
// revision: the deletion is a recorded version (history kept), the grants
// are removed best effort through grants, and the audit entry names actor.
// A missing folder or another generation is not the import's skill and is
// left alone (Removed false). Running it again changes nothing.
//
// guard (nil under automatic undo) is the person-undo check (base U2a, I38):
// it receives the live parts of the folder (SkillParts' keys; empty when the
// folder is missing) inside the same lock hold, after the generation check
// and before the delete; an error leaves everything as it was and is
// returned. It is not called for another generation (not the import's).
func RemoveImportedSkill(root, historyRoot, slug, generation string, actor ChangeActor, grants GrantEditor, guard func(live map[string]string) error) (ImportedSkillRemoval, error) {
	if generation == "" {
		return ImportedSkillRemoval{}, invalidInput("an imported skill is removed only by its generation; none was given for %q", slug)
	}
	if !ValidSlug(slug) {
		return ImportedSkillRemoval{}, invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var res ImportedSkillRemoval
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("remove imported skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		res, runErr = removeImportedLocked(root, slug, generation, actor, grants, guard)
		return nil
	})
	if lockErr != nil {
		return ImportedSkillRemoval{}, lockErr
	}
	return res, runErr
}

func removeImportedLocked(root, slug, generation string, actor ChangeActor, grants GrantEditor, guard func(map[string]string) error) (ImportedSkillRemoval, error) {
	dir := filepath.Join(root, slug)
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if guard != nil {
				return ImportedSkillRemoval{}, guard(map[string]string{})
			}
			return ImportedSkillRemoval{}, nil
		}
		return ImportedSkillRemoval{}, fmt.Errorf("remove imported skill %q: %w", slug, err)
	}
	if !info.IsDir() {
		return ImportedSkillRemoval{}, nil
	}
	gen, err := ReadGeneration(dir)
	if err != nil {
		return ImportedSkillRemoval{}, fmt.Errorf("remove imported skill %q: %w", slug, err)
	}
	if gen != generation {
		return ImportedSkillRemoval{}, nil
	}
	if guard != nil {
		live, perr := skillPartsLocked(dir)
		if perr != nil {
			return ImportedSkillRemoval{}, fmt.Errorf("remove imported skill %q: %w", slug, perr)
		}
		if gerr := guard(live); gerr != nil {
			return ImportedSkillRemoval{}, gerr
		}
	}
	rev, err := ContentRevision(dir)
	if err != nil {
		return ImportedSkillRemoval{}, fmt.Errorf("remove imported skill %q: %w", slug, err)
	}
	req := ChangeRequest{Kind: KindDelete, Slug: slug, Expect: Expectation{Revision: rev}, Actor: actor, Grants: grants}
	if err = validateRequestShape(req); err != nil {
		return ImportedSkillRemoval{}, err
	}
	if err = RefuseBuiltinTarget(req); err != nil {
		return ImportedSkillRemoval{}, err
	}
	// ApplyChange takes the mutation lock itself and the lock is not
	// re-entrant, so the generation check and the delete run here, in the
	// one lock hold, through the same pipeline step.
	p := &pipeline{root: root, req: req, now: time.Now().UTC()}
	out, err := p.run()
	if err != nil {
		return ImportedSkillRemoval{}, err
	}
	return ImportedSkillRemoval{Removed: true, Warning: out.Warning}, nil
}

// ImportedSkillPresent reports whether the import's skill is installed and
// its install completed (B3S-23): inside one mutation lock it settles
// skills/.swap leftovers as RemoveImportedSkill does, then answers true only
// when the live folder's generation equals generation and the skill's newest
// version record is an install whose revision equals the live revision.
func ImportedSkillPresent(root, historyRoot, slug, generation string) (bool, error) {
	if generation == "" || !ValidSlug(slug) {
		return false, invalidInput("presence needs a valid skill name and a generation (%q)", slug)
	}
	root = filepath.Clean(root)
	var present bool
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("check imported skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		present, runErr = importedPresentLocked(root, historyRoot, slug, generation)
		return nil
	})
	if lockErr != nil {
		return false, lockErr
	}
	return present, runErr
}

func importedPresentLocked(root, historyRoot, slug, generation string) (bool, error) {
	dir := filepath.Join(root, slug)
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("check imported skill %q: %w", slug, err)
	}
	if !info.IsDir() {
		return false, nil
	}
	gen, err := ReadGeneration(dir)
	if err != nil {
		return false, fmt.Errorf("check imported skill %q: %w", slug, err)
	}
	if gen != generation {
		return false, nil
	}
	newest, err := historyStore{dir: filepath.Join(historyRoot, SkillKey(slug))}.newest()
	if err != nil {
		return false, fmt.Errorf("check imported skill %q: %w", slug, err)
	}
	if newest == nil || newest.Kind != manifestInstall {
		return false, nil
	}
	rev, err := ContentRevision(dir)
	if err != nil {
		return false, fmt.Errorf("check imported skill %q: %w", slug, err)
	}
	return newest.Revision == rev, nil
}

// RestoreCheckError is CanRestore's answer that a skill folder could not be
// put back by the restore path (B3R-07): Reason is the check that failed
// (never a stored secret value), File the path it is about ("" for the whole
// skill).
type RestoreCheckError struct {
	Slug   string
	File   string
	Reason string
}

func (e *RestoreCheckError) Error() string {
	if e.File == "" {
		return fmt.Sprintf("skill %q cannot be restored: %s", e.Slug, e.Reason)
	}
	return fmt.Sprintf("skill %q cannot be restored, %s: %s", e.Slug, e.File, e.Reason)
}

// CanRestore is the read-only dry run of the whole restore path of skill
// slug under root (B3R-07, D-B3-3), inside one mutation lock hold: every
// non-control entry must be a regular file (a before-image holds regular
// files only, D3-13), every path passes the install's own
// validateRelPath(path, authoring=true) (a hidden file fails), the whole
// state passes validateState, and no file holds a stored secret value
// longer than three bytes. It writes nothing, audits nothing and bypasses no
// save protection. A failed check is a *RestoreCheckError; any other error
// means the folder could not be read.
func CanRestore(root, slug string) error {
	if !ValidSlug(slug) {
		return invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		runErr = canRestoreDir(filepath.Join(root, slug), slug)
		return nil
	})
	if lockErr != nil {
		return lockErr
	}
	return runErr
}

func canRestoreDir(dir, slug string) error {
	fail := func(file, reason string) error { return &RestoreCheckError{Slug: slug, File: file, Reason: reason} }
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fail("", "the skill is not installed")
		}
		return fmt.Errorf("restore check of skill %q: %w", slug, err)
	}
	if !info.IsDir() {
		return fail("", "the skill is not a folder")
	}
	res, err := captureTree(dir, captureOptions{op: "restore-check"})
	if err != nil {
		var lim *captureLimitError
		var instr *instructionLimitError
		switch {
		case errors.As(err, &lim):
			return fail("", lim.reason)
		case errors.As(err, &instr):
			return fail(instr.rel, "SKILL.md exceeds the instruction limit")
		}
		return fmt.Errorf("restore check of skill %q: %w", slug, err)
	}
	entries := res.entryMap()
	for _, e := range res.entries {
		if e.Type != entryTypeFile {
			return fail(e.Path, "not a regular file")
		}
		if r := validateRelPath(e.Path, true); r != nil {
			return fail(e.Path, r.reason)
		}
	}
	if md, ok := entries["SKILL.md"]; ok {
		b, err := readCheckedFile(dir, md)
		if err != nil {
			return err
		}
		md.content = b
		entries["SKILL.md"] = md
	}
	if r := validateState(slug, entries, stagedMetadata); r != nil {
		return fail("", r.reason)
	}
	secrets, r := loadSecrets()
	if r != nil {
		return fail("", r.reason)
	}
	if secrets == nil || len(secrets.values) == 0 {
		return nil
	}
	for _, p := range sortedPaths(entries) {
		e := entries[p]
		if e.content == nil {
			b, err := readCheckedFile(dir, e)
			if err != nil {
				return err
			}
			e.content = b
		}
		if r := secrets.scan(map[string]treeEntry{p: e}); r != nil {
			if errors.Is(r.code, ErrSecretInSkill) {
				return fail(p, "it contains the value of a stored secret")
			}
			return fail(p, r.reason)
		}
	}
	return nil
}

// readCheckedFile reads entry e of dir and verifies the bytes still have the
// hash the capture walk saw (a file changed in between fails the check).
func readCheckedFile(dir string, e treeEntry) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(e.Path)))
	if err != nil {
		return nil, fmt.Errorf("restore check: read %s: %w", e.Path, err)
	}
	if sha256Hex(b) != e.SHA256 {
		return nil, &RestoreCheckError{File: e.Path, Reason: "the file changed while it was checked"}
	}
	if b == nil {
		b = []byte{}
	}
	return b, nil
}

// BeforeImageMeta is the first entry (".meta") of a skill before-image
// (D3-13): the captured generation and content revision.
type BeforeImageMeta struct {
	Generation string `json:"generation"`
	Revision   string `json:"revision"`
}

const (
	beforeImageMetaName  = ".meta"
	beforeImageMetaLimit = 4096
)

// ErrReplaceTargetChanged: the replace target was absent, or its content
// changed while the before-image was being written (B3R-03 step 1).
var ErrReplaceTargetChanged = errors.New("replace target changed")

// ErrBeforeImageCorrupt: a before-image could not be unpacked, or its files
// do not have the content revision its .meta records (D3-13).
var ErrBeforeImageCorrupt = errors.New("before-image corrupt")

// ReplaceCapture is the result of CaptureForReplace.
type ReplaceCapture struct {
	Generation string
	Revision   string
	Captured   bool // false: decide asked for no before-image (a no-op replace)
}

// CaptureForReplace is step 1 of an import's Replace (B3R-03), inside one
// mutation lock hold, released before the caller's ApplyChange: it settles
// skills/.swap leftovers as RemoveImportedSkill does, reads the live
// generation and content revision of slug and gives them to decide (an
// error from decide is returned as it is; false means no before-image).
// Then it runs the restore admission of CanRestore on the live folder and
// writes the before-image to the writer create returns: a tar stream whose
// first entry is ".meta", then every live regular file with its relative
// path, bytes and mode (0755 or 0644). Close of that writer must make the
// file durable. A missing folder, or files that changed during the copy,
// give ErrReplaceTargetChanged.
func CaptureForReplace(root, historyRoot, slug string, decide func(generation, revision string) (bool, error), create func() (io.WriteCloser, error)) (ReplaceCapture, error) {
	if !ValidSlug(slug) {
		return ReplaceCapture{}, invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var res ReplaceCapture
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("capture skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		res, runErr = captureForReplaceLocked(filepath.Join(root, slug), slug, decide, create)
		return nil
	})
	if lockErr != nil {
		return ReplaceCapture{}, lockErr
	}
	return res, runErr
}

func captureForReplaceLocked(dir, slug string, decide func(string, string) (bool, error), create func() (io.WriteCloser, error)) (ReplaceCapture, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ReplaceCapture{}, ErrReplaceTargetChanged
		}
		return ReplaceCapture{}, fmt.Errorf("capture skill %q: %w", slug, err)
	}
	if !info.IsDir() {
		return ReplaceCapture{}, ErrReplaceTargetChanged
	}
	gen, err := ReadGeneration(dir)
	if err != nil {
		return ReplaceCapture{}, fmt.Errorf("capture skill %q: %w", slug, err)
	}
	rev, err := ContentRevision(dir)
	if err != nil {
		return ReplaceCapture{}, fmt.Errorf("capture skill %q: %w", slug, err)
	}
	res := ReplaceCapture{Generation: gen, Revision: rev}
	capture, err := decide(gen, rev)
	if err != nil || !capture {
		return res, err
	}
	if rerr := canRestoreDir(dir, slug); rerr != nil {
		return res, rerr
	}
	w, err := create()
	if err != nil {
		return res, fmt.Errorf("capture skill %q: create before-image: %w", slug, err)
	}
	packed, packErr := packBeforeImage(w, dir, BeforeImageMeta{Generation: gen, Revision: rev})
	if werr := errors.Join(packErr, w.Close()); werr != nil {
		return res, fmt.Errorf("capture skill %q: write before-image: %w", slug, werr)
	}
	if packed != rev {
		return res, ErrReplaceTargetChanged
	}
	res.Captured = true
	return res, nil
}

// packBeforeImage writes the tar stream of D3-13 and returns the content
// revision of the files it wrote.
func packBeforeImage(w io.Writer, dir string, meta BeforeImageMeta) (string, error) {
	tw := tar.NewWriter(w)
	raw, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	if err = tw.WriteHeader(&tar.Header{Name: beforeImageMetaName, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(raw))}); err != nil {
		return "", err
	}
	if _, err = tw.Write(raw); err != nil {
		return "", err
	}
	var entries []treeEntry
	err = walkSkillTree(dir, func(rel, abs string, _ os.DirEntry, fi os.FileInfo) error {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", rel)
		}
		exec := fi.Mode().Perm()&0o111 != 0
		mode := int64(0o644)
		if exec {
			mode = 0o755
		}
		f, oerr := os.Open(abs)
		if oerr != nil {
			return oerr
		}
		defer f.Close()
		if herr := tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: mode, Size: fi.Size()}); herr != nil {
			return herr
		}
		h := sha256.New()
		if _, cerr := io.CopyN(io.MultiWriter(tw, h), f, fi.Size()); cerr != nil {
			return fmt.Errorf("%s: %w", rel, cerr)
		}
		entries = append(entries, treeEntry{Path: rel, Type: entryTypeFile, Exec: exec, Size: fi.Size(), SHA256: hex.EncodeToString(h.Sum(nil))})
		return nil
	})
	if err != nil {
		return "", err
	}
	if err = tw.Close(); err != nil {
		return "", err
	}
	return revisionOfEntries(entries), nil
}

// UnpackBeforeImage writes the before-image r into dir, a new folder (mode
// 0700) whose parent exists (D3-13): ".meta" first, then only regular files,
// every path re-checked with the install's validateRelPath(path,
// authoring=true), within the skills file-count and size limits, each
// written 0755 or 0644. The unpacked files must have the content revision
// .meta records. Any failure wraps ErrBeforeImageCorrupt (a folder already
// at dir is refused before anything is written).
func UnpackBeforeImage(r io.Reader, dir string) (BeforeImageMeta, error) {
	corrupt := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBeforeImageCorrupt, fmt.Sprintf(format, args...))
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return BeforeImageMeta{}, fmt.Errorf("unpack before-image: %w", err)
	}
	tr := tar.NewReader(r)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != beforeImageMetaName || hdr.Typeflag != tar.TypeReg || hdr.Size > beforeImageMetaLimit {
		return BeforeImageMeta{}, corrupt("no %s entry first", beforeImageMetaName)
	}
	var meta BeforeImageMeta
	raw, err := io.ReadAll(io.LimitReader(tr, beforeImageMetaLimit))
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Revision == "" {
		return BeforeImageMeta{}, corrupt("unreadable %s", beforeImageMetaName)
	}
	seen := map[string]bool{}
	var total int64
	for {
		hdr, nerr := tr.Next()
		if errors.Is(nerr, io.EOF) {
			break
		}
		if nerr != nil {
			return meta, corrupt("%v", nerr)
		}
		name := hdr.Name
		if hdr.Typeflag != tar.TypeReg {
			return meta, corrupt("%q is not a regular file", name)
		}
		// A backslash separates components on Windows; refuse it on every
		// platform so the name stays Windows-safe (§7.2).
		if strings.Contains(name, `\`) {
			return meta, corrupt("'%s' is not a portable file name (contains a backslash)", name)
		}
		if r := validateRelPath(name, true); r != nil {
			return meta, corrupt("%s", r.reason)
		}
		key := strings.ToLower(name)
		if seen[key] {
			return meta, corrupt("%q appears twice", name)
		}
		seen[key] = true
		total += hdr.Size
		if len(seen) > MaxSkillFiles || hdr.Size < 0 || hdr.Size > MaxSkillFileBytes || total > MaxSkillFolderBytes {
			return meta, corrupt("over the skills limits at %q", name)
		}
		if uerr := unpackFile(tr, dir, name, hdr); uerr != nil {
			return meta, corrupt("%q: %v", name, uerr)
		}
	}
	rev, err := ContentRevision(dir)
	if err != nil {
		return meta, corrupt("%v", err)
	}
	if rev != meta.Revision {
		return meta, corrupt("the files do not match the recorded revision")
	}
	return meta, nil
}

func unpackFile(tr *tar.Reader, dir, name string, hdr *tar.Header) error {
	dst := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if hdr.Mode&0o111 != 0 {
		mode = 0o755
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(f, tr, hdr.Size)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}

// ReplacedSkillRestore is the result of RestoreReplacedSkill.
type ReplacedSkillRestore struct {
	Restored bool   // this call installed the before-image
	Already  bool   // the live folder already holds the before-image (U2d)
	Skipped  bool   // another generation lives there: not the import's (U3)
	Revision string // the content revision the restore wrote, when Restored
	Warning  string // a finishing warning of the pipeline call
}

// RestoreReplacedSkill is the inverse of an import's Replace of slug
// (B3R-05), inside one mutation lock hold after settling skills/.swap
// leftovers. image is the unpacked before-image (UnpackBeforeImage),
// generation the import's Identity.
//   - A live generation other than generation: not the import's, left alone
//     and audited (Skipped, U3).
//   - Live content equal to the before-image's: the restore already took
//     effect (Already, U2d); nothing is written.
//   - Otherwise guard (nil under automatic undo) receives the live parts and
//     the before-image's parts (SkillParts' keys; live is empty when the
//     folder is missing) and may refuse; then the before-image is installed
//     with KindInstallReplace, the live revision read in this hold and
//     ExpectGeneration = generation, keeping identity and history.
//   - A missing folder under automatic undo (guard nil) is installed with
//     KindInstall, absent expected and Generation = generation.
//
// Assignments a delete removed from agents are not recreated.
func RestoreReplacedSkill(root, historyRoot, slug, generation, image string, actor ChangeActor, guard func(live, image map[string]string) error) (ReplacedSkillRestore, error) {
	if generation == "" {
		return ReplacedSkillRestore{}, invalidInput("a replaced skill is restored only under its generation; none was given for %q", slug)
	}
	if !ValidSlug(slug) {
		return ReplacedSkillRestore{}, invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var res ReplacedSkillRestore
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("restore skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		res, runErr = restoreReplacedLocked(root, slug, generation, image, actor, guard)
		return nil
	})
	if lockErr != nil {
		return ReplacedSkillRestore{}, lockErr
	}
	return res, runErr
}

func restoreReplacedLocked(root, slug, generation, image string, actor ChangeActor, guard func(map[string]string, map[string]string) error) (ReplacedSkillRestore, error) {
	imageParts, err := skillPartsLocked(image)
	if err != nil {
		return ReplacedSkillRestore{}, fmt.Errorf("restore skill %q: read before-image: %w", slug, err)
	}
	delete(imageParts, SkillPartGeneration) // the scratch folder carries no stamp
	dir := filepath.Join(root, slug)
	info, err := os.Lstat(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ReplacedSkillRestore{}, fmt.Errorf("restore skill %q: %w", slug, err)
	}
	req := ChangeRequest{Slug: slug, StagedDir: image, Actor: actor}
	if err != nil { // the folder is missing
		if guard != nil {
			return ReplacedSkillRestore{}, guard(map[string]string{}, imageParts)
		}
		req.Kind, req.Expect, req.Generation = KindInstall, Expectation{Absent: true}, generation
		return runRestore(root, req)
	}
	if !info.IsDir() {
		return ReplacedSkillRestore{}, fmt.Errorf("restore skill %q: %s is not a folder", slug, dir)
	}
	gen, err := ReadGeneration(dir)
	if err != nil {
		return ReplacedSkillRestore{}, fmt.Errorf("restore skill %q: %w", slug, err)
	}
	if gen != generation {
		req.Kind = KindInstallReplace
		auditRefusal(req, slug, "import undo skipped: the skill was deleted and made again after the import, so it is not the import's")
		return ReplacedSkillRestore{Skipped: true}, nil
	}
	live, err := skillPartsLocked(dir)
	if err != nil {
		return ReplacedSkillRestore{}, fmt.Errorf("restore skill %q: %w", slug, err)
	}
	if live[SkillPartRevision] == imageParts[SkillPartRevision] {
		return ReplacedSkillRestore{Already: true}, nil
	}
	if guard != nil {
		if gerr := guard(live, imageParts); gerr != nil {
			return ReplacedSkillRestore{}, gerr
		}
	}
	req.Kind, req.Expect, req.ExpectGeneration, req.ReplaceLocalChanges = KindInstallReplace, Expectation{Revision: live[SkillPartRevision]}, generation, true
	return runRestore(root, req)
}

// runRestore runs one pipeline step in the caller's lock hold (ApplyChange's
// lock is not re-entrant), as removeImportedLocked does.
func runRestore(root string, req ChangeRequest) (ReplacedSkillRestore, error) {
	if err := validateRequestShape(req); err != nil {
		return ReplacedSkillRestore{}, err
	}
	if err := RefuseBuiltinTarget(req); err != nil {
		return ReplacedSkillRestore{}, err
	}
	p := &pipeline{root: root, req: req, now: time.Now().UTC()}
	out, err := p.run()
	if err != nil && !errors.Is(err, ErrSkillPartiallySaved) {
		return ReplacedSkillRestore{}, err
	}
	return ReplacedSkillRestore{Restored: true, Revision: out.Revision, Warning: out.Warning}, err
}
