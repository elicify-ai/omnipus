package skills

// B3T-12 and B3T-17 plus the import-side store helpers (#1094 slice B3).
// Traces to: /workspace/logs/1094/spec-b3-skills.md G3 table row 1 (a new
// skill is invisible until its one rename), D3-7 (undo removes a folder only
// when its generation equals the journal's), D3-9 (taken keys: live folders,
// dot-folders ignored, built-ins), D3-10 (renamed copy: frontmatter name
// rewritten, every other byte unchanged; a name the line rewrite cannot
// change is refused), B3S-12 (reader content check without the secret
// check), B3S-21 (RemoveImportedSkill: one lock, .swap leftovers settled
// first (grill F01), generation re-read, pipeline delete with the current
// revision, version history kept, grants removed best effort, idempotent),
// B3S-23 (ImportedSkillPresent: generation equal and newest record an
// install whose revision equals the live revision, grill F03); CA ruling
// 2026-12-03 point 1 (the automatic undo removes an edited skill; the spec
// must show the edited version can be recovered from the version history).

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var importActor = ChangeActor{Kind: "person", Tool: "package-import"}

// installForTest installs slug through the one pipeline from a staged copy,
// the way the import does (D3-6), and returns the live folder.
func installForTest(t *testing.T, root, slug string) string {
	t.Helper()
	staged := writeSkillFixture(t, t.TempDir(), slug)
	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindInstall, Slug: slug, StagedDir: staged,
		Expect: Expectation{Absent: true}, Actor: importActor,
	})
	require.NoError(t, err)
	return filepath.Join(root, slug)
}

type importGrantRecorder struct {
	mu    sync.Mutex
	names []string
	err   error
}

func (g *importGrantRecorder) RemoveGrant(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.names = append(g.names, name)
	return g.err
}

// TestPackageImportSkillHiddenUntilRename: B3T-12 (G3 row 1). While the
// install is paused after staging and before the publishing rename, the
// loader and the slug resolver do not show the skill; after it, both do.
func TestPackageImportSkillHiddenUntilRename(t *testing.T) {
	root := t.TempDir()
	staged := writeSkillFixture(t, t.TempDir(), "notes")
	loader := NewSkillsLoader(t.TempDir(), root, "")
	listed := func() bool {
		for _, s := range loader.ListSkills() {
			if s.ID == "notes" {
				return true
			}
		}
		return false
	}

	prev := renamePublishedSkill
	t.Cleanup(func() { renamePublishedSkill = prev })
	paused := false
	renamePublishedSkill = func(oldpath, newpath string) error {
		paused = true
		assert.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(oldpath)), "."), "staged in a dot-folder: %s", oldpath)
		assert.False(t, listed(), "ListSkills shows the skill before its rename")
		_, present, err := ResolveInstalledSlug(root, "notes")
		assert.NoError(t, err)
		assert.False(t, present, "ResolveInstalledSlug finds the skill before its rename")
		return prev(oldpath, newpath)
	}
	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindInstall, Slug: "notes", StagedDir: staged,
		Expect: Expectation{Absent: true}, Actor: importActor,
	})
	require.NoError(t, err)
	require.True(t, paused, "the install went through the publishing rename")
	assert.True(t, listed(), "ListSkills shows the skill after its rename")
	_, present, err := ResolveInstalledSlug(root, "notes")
	require.NoError(t, err)
	assert.True(t, present)
}

// TestPackageImportRemoveImportedSkill: B3T-17 (B3S-21).
func TestPackageImportRemoveImportedSkill(t *testing.T) {
	t.Run("own generation is removed, history kept, grant removed", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		require.NotEmpty(t, gen)
		grants := &importGrantRecorder{}

		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, grants, nil)
		require.NoError(t, err)
		assert.True(t, res.Removed)
		_, statErr := os.Lstat(dir)
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "folder removed")
		_, kind, err := NewestVersion(root, "notes")
		require.NoError(t, err)
		assert.Equal(t, manifestDeleteSkill, kind, "the deletion is a recorded version; history kept")
		assert.Equal(t, []string{"notes"}, grants.names, "grants removed with the existing editor")

		again, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, grants, nil)
		require.NoError(t, err, "running it again changes nothing")
		assert.False(t, again.Removed)
	})
	t.Run("another generation is not ours and stays", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", "00000000-0000-4000-8000-000000000000", importActor, nil, nil)
		require.NoError(t, err)
		assert.False(t, res.Removed)
		after, err := ReadGeneration(dir)
		require.NoError(t, err)
		assert.Equal(t, gen, after, "the other skill is untouched")
	})
	t.Run("missing folder counts as removed", func(t *testing.T) {
		root := t.TempDir()
		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "gone", "g", importActor, nil, nil)
		require.NoError(t, err)
		assert.False(t, res.Removed)
	})
	t.Run("an unstamped folder never matches", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "plain")
		_, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "plain", "", importActor, nil, nil)
		require.Error(t, err, "an empty generation is refused, never matched")
		_, statErr := os.Lstat(dir)
		assert.NoError(t, statErr)
	})
	t.Run("an invalid slug is refused without touching the disk", func(t *testing.T) {
		root := t.TempDir()
		_, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "../x", "g", importActor, nil, nil)
		require.Error(t, err)
	})
	t.Run("grant removal failure is reported as a warning", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, &importGrantRecorder{err: errors.New("roster down")}, nil)
		require.NoError(t, err)
		assert.True(t, res.Removed)
		assert.Contains(t, res.Warning, "roster down")
	})
	t.Run("edited during the import: removed, edited version restorable", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		rev, err := ContentRevision(dir)
		require.NoError(t, err)
		edited := "---\nname: notes\ndescription: edited while importing\n---\n\nEDITED_BODY\n"
		_, err = ApplyChange(root, ChangeRequest{
			Kind: KindEdit, Slug: "notes", Path: "SKILL.md", Content: []byte(edited),
			Expect: Expectation{Revision: rev}, Actor: ChangeActor{Kind: "person", Tool: "test"},
		})
		require.NoError(t, err)
		editVersion, _, err := NewestVersion(root, "notes")
		require.NoError(t, err)
		afterEdit, err := ReadGeneration(dir)
		require.NoError(t, err)
		require.Equal(t, gen, afterEdit, "an edit keeps the generation")

		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, nil, nil)
		require.NoError(t, err)
		assert.True(t, res.Removed, "the automatic undo removes an edited skill (CA ruling 1 A)")

		_, err = ApplyChange(root, ChangeRequest{
			Kind: KindRestore, Slug: "notes", Version: editVersion,
			Expect: Expectation{Absent: true}, Actor: ChangeActor{Kind: "person", Tool: "test"},
		})
		require.NoError(t, err, "the edited version is restorable from history")
		got, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		require.NoError(t, err)
		assert.Equal(t, edited, string(got))
	})
}

// TestPackageImportRemoveSettlesSwap: B3S-21 step (1), grill F01. A delete
// interrupted after its live→.swap rename and before its version record
// leaves the folder in skills/.swap; start-up recovery would put it back.
// The undo settles that first, so it removes the skill for good.
func TestPackageImportRemoveSettlesSwap(t *testing.T) {
	t.Run("interrupted delete is put back, then removed for good", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".swap"), 0o700))
		require.NoError(t, os.Rename(dir, filepath.Join(root, ".swap", "notes")))

		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, nil, nil)
		require.NoError(t, err)
		assert.True(t, res.Removed, "the swapped-out folder is ours and is removed")
		_, kind, err := NewestVersion(root, "notes")
		require.NoError(t, err)
		assert.Equal(t, manifestDeleteSkill, kind)

		require.NoError(t, RecoverInterrupted(root, SkillHistoryRoot(root)))
		_, statErr := os.Lstat(dir)
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "start-up recovery does not bring it back")
		_, statErr = os.Lstat(filepath.Join(root, ".swap", "notes"))
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "no .swap leftover")
	})
	t.Run("a failing delete returns an error; the next run removes it", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		fired := false
		FaultForwardRename = func(oldpath, newpath string) error {
			if filepath.Base(filepath.Dir(newpath)) == ".swap" && filepath.Base(newpath) == "notes" {
				fired = true
				return errors.New("rename failed")
			}
			return nil
		}
		_, err = RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, nil, nil)
		FaultForwardRename = nil
		require.True(t, fired)
		require.Error(t, err, "a failed delete is an error, never a silent not-removed")
		_, statErr := os.Lstat(dir)
		require.NoError(t, statErr, "the folder is still live")

		res, err := RemoveImportedSkill(root, SkillHistoryRoot(root), "notes", gen, importActor, nil, nil)
		require.NoError(t, err)
		assert.True(t, res.Removed)
	})
}

// TestPackageImportPresent: B3S-23 (grill F03).
func TestPackageImportPresent(t *testing.T) {
	present := func(t *testing.T, root, slug, gen string) bool {
		t.Helper()
		ok, err := ImportedSkillPresent(root, SkillHistoryRoot(root), slug, gen)
		require.NoError(t, err)
		return ok
	}
	t.Run("installed with its generation", func(t *testing.T) {
		root := t.TempDir()
		gen, err := ReadGeneration(installForTest(t, root, "notes"))
		require.NoError(t, err)
		assert.True(t, present(t, root, "notes", gen))
		assert.False(t, present(t, root, "notes", "00000000-0000-4000-8000-000000000000"), "other generation")
		assert.False(t, present(t, root, "absent", gen), "no folder")
	})
	t.Run("edited after install: newest record is not the install", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		rev, err := ContentRevision(dir)
		require.NoError(t, err)
		_, err = ApplyChange(root, ChangeRequest{
			Kind: KindEdit, Slug: "notes", Path: "SKILL.md",
			Content: []byte("---\nname: notes\ndescription: edited\n---\n\nx\n"),
			Expect:  Expectation{Revision: rev}, Actor: importActor,
		})
		require.NoError(t, err)
		assert.False(t, present(t, root, "notes", gen))
	})
	t.Run("folder changed outside the pipeline: revision differs", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "extra.md"), []byte("x"), 0o644))
		assert.False(t, present(t, root, "notes", gen))
	})
	t.Run("generation stamped but no install record", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "notes")
		require.NoError(t, writeGeneration(dir, "11111111-1111-4111-8111-111111111111"))
		assert.False(t, present(t, root, "notes", "11111111-1111-4111-8111-111111111111"))
	})
	t.Run("interrupted delete is settled first", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		gen, err := ReadGeneration(dir)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".swap"), 0o700))
		require.NoError(t, os.Rename(dir, filepath.Join(root, ".swap", "notes")))
		assert.True(t, present(t, root, "notes", gen), "put back, then present")
	})
	t.Run("empty generation or invalid slug refused", func(t *testing.T) {
		root := t.TempDir()
		_, err := ImportedSkillPresent(root, SkillHistoryRoot(root), "notes", "")
		require.Error(t, err)
		_, err = ImportedSkillPresent(root, SkillHistoryRoot(root), "../x", "g")
		require.Error(t, err)
	})
}

// TestPackageImportValidatePackageSkill: B3S-12 reader content check.
func TestPackageImportValidatePackageSkill(t *testing.T) {
	good := []byte("---\nname: notes\ndescription: a note skill\n---\n\nbody\n")
	files := func(extra ...PackageSkillFile) []PackageSkillFile {
		return append([]PackageSkillFile{{Path: "SKILL.md", Size: int64(len(good))}}, extra...)
	}
	require.NoError(t, ValidatePackageSkill("notes", good, files(PackageSkillFile{Path: "scripts/run.sh", Size: 10})))

	cases := []struct {
		name  string
		slug  string
		instr []byte
		files []PackageSkillFile
		file  string
	}{
		{"invalid slug", "bad--name", good, files(), ""},
		{"name differs from slug", "other", good, []PackageSkillFile{{Path: "SKILL.md", Size: int64(len(good))}}, "SKILL.md"},
		{"no SKILL.md", "notes", good, []PackageSkillFile{{Path: "a.md", Size: 1}}, "SKILL.md"},
		{"instruction size differs from its listed size", "notes", good, []PackageSkillFile{{Path: "SKILL.md", Size: 3}}, "SKILL.md"},
		{"path leaves the skill", "notes", good, files(PackageSkillFile{Path: "../x", Size: 1}), "../x"},
		{"colon in name", "notes", good, files(PackageSkillFile{Path: "a:b.txt", Size: 1}), "a:b.txt"},
		{"dot component", "notes", good, files(PackageSkillFile{Path: ".hidden/x", Size: 1}), ".hidden/x"},
		{"control entry", "notes", good, files(PackageSkillFile{Path: ".omnipus-identity", Size: 1}), ".omnipus-identity"},
		{"names differ only by case", "notes", good, files(PackageSkillFile{Path: "A.md", Size: 1}, PackageSkillFile{Path: "a.md", Size: 1}), "a.md"},
		{"file over 10 MiB", "notes", good, files(PackageSkillFile{Path: "big.bin", Size: 10*1024*1024 + 1}), "big.bin"},
		{"skill over 50 MiB", "notes", good, files(
			PackageSkillFile{Path: "a", Size: 10 * 1024 * 1024}, PackageSkillFile{Path: "b", Size: 10 * 1024 * 1024},
			PackageSkillFile{Path: "c", Size: 10 * 1024 * 1024}, PackageSkillFile{Path: "d", Size: 10 * 1024 * 1024},
			PackageSkillFile{Path: "e", Size: 10 * 1024 * 1024}), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePackageSkill(tc.slug, tc.instr, tc.files)
			require.Error(t, err)
			var pe *PackageSkillError
			require.True(t, errors.As(err, &pe), "want *PackageSkillError, got %T: %v", err, err)
			assert.Equal(t, tc.slug, pe.Slug)
			assert.Equal(t, tc.file, pe.File)
			assert.NotEmpty(t, pe.Reason)
		})
	}
	t.Run("more than 1,000 files", func(t *testing.T) {
		fs := files()
		for i := 0; i < 1000; i++ {
			fs = append(fs, PackageSkillFile{Path: "f/" + itoa(i), Size: 1})
		}
		err := ValidatePackageSkill("notes", good, fs)
		var pe *PackageSkillError
		require.True(t, errors.As(err, &pe), "got %v", err)
	})
}

// TestPackageImportRenameForImport: D3-10 copy rule, grill (name the line
// rewrite cannot change is refused, never published under the old name).
func TestPackageImportRenameForImport(t *testing.T) {
	ok := []struct{ name, in, want string }{
		{"bare", "---\nname: notes\ndescription: \"uses name: notes inline\"\n---\n\nname: notes stays in the body\n",
			"---\nname: notes-imported\ndescription: \"uses name: notes inline\"\n---\n\nname: notes stays in the body\n"},
		{"CRLF line ends kept", "---\r\nname: notes\r\ndescription: d\r\n---\r\n\r\nbody\r\n",
			"---\r\nname: notes-imported\r\ndescription: d\r\n---\r\n\r\nbody\r\n"},
		{"quoted value", "---\nname: \"notes\"\ndescription: d\n---\n\nbody\n",
			"---\nname: notes-imported\ndescription: d\n---\n\nbody\n"},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RenameForImport([]byte(tc.in), "notes-imported")
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
	refused := []struct{ name, in string }{
		{"quoted key", "---\n\"name\": notes\ndescription: d\n---\n\nbody\n"},
		{"space before colon", "---\nname : notes\ndescription: d\n---\n\nbody\n"},
		{"flow mapping", "---\n{name: notes, description: d}\n---\n\nbody\n"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RenameForImport([]byte(tc.in), "notes-imported")
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrNameNotRewritable), "got %v", err)
		})
	}
}

// TestPackageImportPackageRevision: B3R-03 compare-and-write needs the
// bundle's revision in the same definition as the live folder's.
func TestPackageImportPackageRevision(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "notes")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), []byte("#!/bin/sh\necho hi\n"), 0o755))
	files := make([]PackageSkillFile, 0, 2)
	for _, rel := range []string{"SKILL.md", "scripts/run.sh"} {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		require.NoError(t, err)
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		require.NoError(t, err)
		files = append(files, PackageSkillFile{Path: rel, Size: int64(len(b)), SHA256: sha256Hex(b), Executable: fi.Mode()&0o111 != 0})
	}
	want, err := ContentRevision(dir)
	require.NoError(t, err)
	assert.Equal(t, want, PackageRevision(files))
	files[1].Executable = !files[1].Executable
	assert.NotEqual(t, want, PackageRevision(files), "the executable bit counts")
}

// TestPackageImportTakenSkillKeys: D3-9 taken set from the install.
func TestPackageImportTakenSkillKeys(t *testing.T) {
	root := t.TempDir()
	writeSkillFixture(t, root, "Notes")
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".staging", "x"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stray"), []byte("x"), 0o644))

	taken, err := TakenSkillKeys(root)
	require.NoError(t, err)
	assert.Contains(t, taken, "notes", "live folder by key")
	assert.Contains(t, taken, "stray", "any non-dot entry blocks the rename target")
	assert.NotContains(t, taken, ".staging")
	for _, b := range DefaultSkillNames() {
		assert.Contains(t, taken, strings.ToLower(b), "built-in %s", b)
	}

	empty, err := TakenSkillKeys(filepath.Join(root, "absent"))
	require.NoError(t, err)
	assert.Len(t, empty, len(DefaultSkillNames()))
}

// TestPackageImportNewGeneration: D3-7 pre-minted identities are fresh.
func TestPackageImportNewGeneration(t *testing.T) {
	a, b := NewImportGeneration(), NewImportGeneration()
	assert.NotEmpty(t, a)
	assert.NotEqual(t, a, b)
}

// TestPackageImportInstallWithGeneration: B3R-05 — an undo that re-installs
// a deleted replace target uses the recorded generation, so agents' grants
// bind again; only an install may carry one.
func TestPackageImportInstallWithGeneration(t *testing.T) {
	const recorded = "22222222-2222-4222-8222-222222222222"
	t.Run("install carries the recorded generation", func(t *testing.T) {
		root := t.TempDir()
		staged := writeSkillFixture(t, t.TempDir(), "notes")
		_, err := ApplyChange(root, ChangeRequest{
			Kind: KindInstall, Slug: "notes", StagedDir: staged, Generation: recorded,
			Expect: Expectation{Absent: true}, Actor: importActor,
		})
		require.NoError(t, err)
		gen, err := ReadGeneration(filepath.Join(root, "notes"))
		require.NoError(t, err)
		assert.Equal(t, recorded, gen)
	})
	t.Run("install without one gets a fresh generation", func(t *testing.T) {
		root := t.TempDir()
		gen, err := ReadGeneration(installForTest(t, root, "notes"))
		require.NoError(t, err)
		assert.NotEmpty(t, gen)
		assert.NotEqual(t, recorded, gen)
	})
	t.Run("only an install may carry one", func(t *testing.T) {
		root := t.TempDir()
		dir := installForTest(t, root, "notes")
		before, err := ReadGeneration(dir)
		require.NoError(t, err)
		rev, err := ContentRevision(dir)
		require.NoError(t, err)
		staged := writeSkillFixture(t, t.TempDir(), "notes")
		_, err = ApplyChange(root, ChangeRequest{
			Kind: KindInstallReplace, Slug: "notes", StagedDir: staged, Generation: recorded,
			ReplaceLocalChanges: true, Expect: Expectation{Revision: rev}, Actor: importActor,
		})
		require.Error(t, err, "a replace keeps the live generation; carrying one is refused")
		after, err := ReadGeneration(dir)
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})
}
