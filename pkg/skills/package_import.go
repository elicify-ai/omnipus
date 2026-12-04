package skills

// Store-side helpers for importing skills from an Omnipus bundle (#1094
// slice B3; spec /workspace/logs/1094/spec-b3-skills.md D3-6, D3-7, D3-9,
// D3-10, B3S-12, B3S-21). Installing goes through ApplyChange (KindInstall)
// like every other install; these helpers add only what the import needs
// and the package did not export: the reader's content check, the name
// rewrite of a renamed copy, the taken-name set for the slug allocator, a
// pre-minted generation, and the generation-guarded removal used by the
// import's undo (live and at start-up).

import (
	"errors"
	"fmt"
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
	if r := validateState(slug, entries); r != nil {
		file := ""
		if validateInstruction(slug, instruction) != "" || int64(len(instruction)) > MaxSkillMarkdownBytes {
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
	if reason := validateInstruction(slug, out); reason != "" {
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
