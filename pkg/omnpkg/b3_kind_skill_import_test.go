package omnpkg_test

// b3_kind_skill_import_test.go — B3T-06 and the kind half of B3T-09, B3T-10,
// B3T-17, B3T-R1: Plan (allocator, rename), Write (E1/E2 outcomes, the
// generation and the executable bit), Undo (ownership by generation, the
// person-undo guard), Present, Changed, and Merge.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// execPayload adds the element executable lists to a memPayload
// (omnpkg.ElementExecutables).
type execPayload struct {
	memPayload
	exec map[string][]string
}

func (p execPayload) Executables(elementType, sourceID string) ([]string, bool) {
	if elementType != omnpkg.ElementTypeSkill {
		return nil, false
	}
	x, ok := p.exec[sourceID]
	return x, ok
}

type skillBundle struct {
	p   execPayload
	els []omnpkg.ManifestElement
}

func changeCheckerOf(t *testing.T, k omnpkg.ItemKind) omnpkg.ChangeChecker {
	t.Helper()
	cc, ok := k.(omnpkg.ChangeChecker)
	require.True(t, ok, "the kind implements ChangeChecker")
	return cc
}

func newSkillBundle() *skillBundle {
	return &skillBundle{p: execPayload{memPayload: memPayload{}, exec: map[string][]string{}}}
}

func (b *skillBundle) add(slug string, files map[string]string, exec ...string) {
	el := skillPayload(b.p.memPayload, slug, files, exec...)
	b.p.exec[slug] = el.Executable
	b.els = append(b.els, el)
}

func planSkills(t *testing.T, h omnpkg.Host, b *skillBundle) (omnpkg.KindPlan, error) {
	t.Helper()
	return skillKindUnderTest(t).Plan(context.Background(), h, b.els, b.p, true)
}

func skillsDir(h *fakeHost) string { return filepath.Join(h.HomeDir, "skills") }

func TestB3SkillPlanAllocation(t *testing.T) {
	h := newFakeHost(t)
	writeSkill(t, h.HomeDir, "Notes", map[string]string{})
	h.BuiltinSkill["research"] = true
	b := newSkillBundle()
	b.add("notes", map[string]string{})
	b.add("fresh", map[string]string{})
	b.add("research", map[string]string{})
	before, err := os.ReadDir(skillsDir(h))
	require.NoError(t, err)

	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	got := map[string]omnpkg.JournalItem{}
	for _, it := range kp.Items {
		got[it.Ref] = it
		require.Equal(t, omnpkg.ItemActionAdd, it.Action)
		require.Equal(t, omnpkg.ItemStatePlanned, it.State)
		require.NotEmpty(t, it.Identity, "a minted generation")
		require.NotEmpty(t, it.Fingerprint)
	}
	require.Equal(t, "notes-imported", got["skill:notes"].Target, "case ignored")
	require.Equal(t, "fresh", got["skill:fresh"].Target)
	require.Equal(t, "research-imported", got["skill:research"].Target, "a built-in name is taken")
	require.Equal(t, map[string]string{"notes": "notes-imported", "fresh": "fresh", "research": "research-imported"}, kp.Renames.Skills)
	require.NotEqual(t, got["skill:notes"].Identity, got["skill:fresh"].Identity)
	var renamed int
	for _, w := range kp.Warnings {
		require.Equal(t, omnpkg.WarnSkillRenamed, w.Code)
		renamed++
	}
	require.Equal(t, 2, renamed)
	for _, r := range kp.Rows {
		require.Equal(t, "skills", r.OpenTarget)
		if r.Renamed {
			require.Contains(t, r.Details, "A skill with this name exists here. It is not changed.")
		}
	}
	after, err := os.ReadDir(skillsDir(h))
	require.NoError(t, err)
	require.Equal(t, len(before), len(after), "Plan writes nothing under skills/")
	require.Empty(t, h.Checkpoints)
}

func TestB3SkillPlanLongSlug(t *testing.T) {
	h := newFakeHost(t)
	long := strings.Repeat("a", 30) + "-" + strings.Repeat("b", 33) // 64 bytes
	writeSkill(t, h.HomeDir, long, map[string]string{})
	b := newSkillBundle()
	b.add(long, map[string]string{})
	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("a", 30)+"-imported", kp.Items[0].Target, "cut at the last hyphen that fits")
}

func TestB3SkillPlanNameNotRewritable(t *testing.T) {
	h := newFakeHost(t)
	writeSkill(t, h.HomeDir, "notes", map[string]string{})
	b := newSkillBundle()
	b.add("notes", map[string]string{"SKILL.md": "---\n\"name\": notes\ndescription: d\n---\n"})
	_, err := planSkills(t, h, b)
	// Brief8 item11 / B3 D3-9: the quoted-key rename refusal has its own
	// specified code. A different product result must fail, never skip.
	require.Error(t, err)
	require.Equal(t, omnpkg.CodeElementNotCreatable, omnpkg.CodeOf(err))
	require.Contains(t, err.Error(), "reason=name_not_rewritable")
}

func writeOneSkill(t *testing.T, h *fakeHost, b *skillBundle) (*omnpkg.JournalItem, error) {
	t.Helper()
	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	it := &kp.Items[0]
	return it, skillKindUnderTest(t).Write(context.Background(), h, it, b.p)
}

func TestB3SkillWriteAdd(t *testing.T) {
	h := newFakeHost(t)
	writeSkill(t, h.HomeDir, "notes", map[string]string{})
	b := newSkillBundle()
	b.add("notes", map[string]string{"scripts/run.sh": "#!/bin/sh\n"}, "scripts/run.sh")
	it, err := writeOneSkill(t, h, b)
	require.NoError(t, err)
	require.Equal(t, "notes-imported", it.Target)
	dir := filepath.Join(skillsDir(h), "notes-imported")
	gen, err := skills.ReadGeneration(dir)
	require.NoError(t, err)
	require.Equal(t, it.Identity, gen, "the install carries the pre-minted generation")
	rev, err := skills.ContentRevision(dir)
	require.NoError(t, err)
	require.Equal(t, rev, it.WrittenFingerprint, "the revision the call returned")
	require.Equal(t, it.Fingerprint, it.WrittenFingerprint, "planned content equals written content")
	info, err := os.Stat(filepath.Join(dir, "scripts", "run.sh"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm())
	md, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	require.NoError(t, err)
	require.Contains(t, string(md), "name: notes-imported")
	states := make([]string, 0, len(h.Checkpoints))
	for _, c := range h.Checkpoints {
		states = append(states, c.State)
	}
	require.Equal(t, []string{omnpkg.ItemStateApplying, omnpkg.ItemStateWritten}, states)
	staging, _ := os.ReadDir(filepath.Join(h.HomeDir, "backups", ".staging"))
	require.Empty(t, staging, "no unregistered staging scratch is left")
	private, ok := h.RunCtx.Private.(*fakePrivate)
	require.True(t, ok, "fixture: the real-filesystem recording store is in use")
	scratch, err := os.ReadDir(private.scratchRoot)
	require.NoError(t, err)
	require.Empty(t, scratch, "CA154: the staged copy is removed from the actual private scratch root")
}

func TestB3SkillWriteRefused(t *testing.T) {
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add("notes", map[string]string{})
	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	writeSkill(t, h.HomeDir, "notes", map[string]string{"mine.md": "someone else's"}) // created after the plan
	it := &kp.Items[0]
	err = skillKindUnderTest(t).Write(context.Background(), h, it, b.p)
	require.Equal(t, omnpkg.CodeElementNotCreatable, omnpkg.CodeOf(err))
	require.Equal(t, omnpkg.ItemStateRefused, it.State)
	_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes", "mine.md"))
	require.NoError(t, statErr, "the other skill is unchanged")
	// a refused item is never owned
	require.NoError(t, skillKindUnderTest(t).Undo(context.Background(), h, *it))
	_, statErr = os.Stat(filepath.Join(skillsDir(h), "notes", "mine.md"))
	require.NoError(t, statErr)
}

func TestB3SkillWriteNeedsExecutableList(t *testing.T) {
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add("tools", map[string]string{"run.sh": "x"}, "run.sh")
	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	it := &kp.Items[0]
	err = skillKindUnderTest(t).Write(context.Background(), h, it, b.p.memPayload) // a payload without the list
	require.Error(t, err)
	require.Equal(t, omnpkg.ItemStatePlanned, it.State, "refused before anything was written")
	_, statErr := os.Stat(filepath.Join(skillsDir(h), "tools"))
	require.True(t, errors.Is(statErr, fs.ErrNotExist))
}

func TestB3SkillUndoAdd(t *testing.T) {
	k := skillKindUnderTest(t)
	t.Run("owned: removed even when edited", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "notes", "extra.md"), []byte("edit"), 0o644))
		require.NoError(t, k.Undo(context.Background(), h, *it))
		_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
		require.True(t, errors.Is(statErr, fs.ErrNotExist))
		require.Equal(t, []string{"notes"}, h.RemovedGrants, "grants removed as the REST delete does")
		require.Equal(t, omnpkg.ItemStateUndone, lastCheckpoint(t, h, it.Ref).State)
		require.NoError(t, k.Undo(context.Background(), h, *it), "idempotent")
	})
	t.Run("another generation is left alone", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		other := *it
		other.Identity = skills.NewImportGeneration()
		require.NoError(t, k.Undo(context.Background(), h, other))
		_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
		require.NoError(t, statErr)
	})
	t.Run("person undo: edit after the decision keeps it", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		changed, _, parts, err := changeCheckerOf(t, k).Changed(context.Background(), h, *it)
		require.NoError(t, err)
		require.False(t, changed)
		require.Contains(t, parts, "skill:notes/SKILL.md")
		require.Contains(t, parts, "skill:notes/#revision")
		require.Contains(t, parts, "skill:notes/#generation")
		var marked map[string]string
		h.RunCtx.Guard = &omnpkg.UndoGuard{Approved: parts, Mark: func(e map[string]string) error { marked = e; return nil }}
		require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "notes", "SKILL.md"), []byte("---\nname: notes\ndescription: edited\n---\n"), 0o644))
		err = k.Undo(context.Background(), h, *it)
		require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
		require.Nil(t, marked, "no mark before a refused removal")
		_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
		require.NoError(t, statErr)
	})
	t.Run("refused: nothing undone, nothing checkpointed", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		refused := *it
		refused.State = omnpkg.ItemStateRefused
		before := len(h.Checkpoints)
		require.NoError(t, k.Undo(context.Background(), h, refused))
		require.Len(t, h.Checkpoints, before, "a refused item owns nothing")
		_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
		require.NoError(t, statErr)
	})
	t.Run("person undo: a same-size edit of one file changes that file's part", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{"a.txt": "aaaa"})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		_, _, before, err := changeCheckerOf(t, k).Changed(context.Background(), h, *it)
		require.NoError(t, err)
		require.Contains(t, before, "skill:notes/a.txt")
		require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "notes", "a.txt"), []byte("bbbb"), 0o644))
		_, _, after, err := changeCheckerOf(t, k).Changed(context.Background(), h, *it)
		require.NoError(t, err)
		require.NotEqual(t, before["skill:notes/a.txt"], after["skill:notes/a.txt"], "the part covers the bytes, not only the size")
		require.Equal(t, before["skill:notes/SKILL.md"], after["skill:notes/SKILL.md"])
	})
	t.Run("person undo: unchanged is marked then removed", func(t *testing.T) {
		h := newFakeHost(t)
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		it, err := writeOneSkill(t, h, b)
		require.NoError(t, err)
		_, _, parts, err := changeCheckerOf(t, k).Changed(context.Background(), h, *it)
		require.NoError(t, err)
		var marked map[string]string
		h.RunCtx.Guard = &omnpkg.UndoGuard{Approved: parts, Mark: func(e map[string]string) error { marked = e; return nil }}
		require.NoError(t, k.Undo(context.Background(), h, *it))
		require.Len(t, marked, len(parts))
		for _, v := range marked {
			require.Equal(t, omnpkg.UndoEndAbsent, v)
		}
		_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
		require.True(t, errors.Is(statErr, fs.ErrNotExist))
	})
}

func TestB3SkillPresentAndChanged(t *testing.T) {
	k := skillKindUnderTest(t)
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add("notes", map[string]string{})
	it, err := writeOneSkill(t, h, b)
	require.NoError(t, err)
	ok, err := k.Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	for _, st := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateApplying, omnpkg.ItemStateRefused, omnpkg.ItemStateUndone} {
		c := *it
		c.State = st
		ok, err = k.Present(context.Background(), h, c)
		require.NoError(t, err)
		require.False(t, ok, st)
	}
	other := *it
	other.Identity = skills.NewImportGeneration()
	ok, err = k.Present(context.Background(), h, other)
	require.NoError(t, err)
	require.False(t, ok, "a folder of another generation is not this import's step")
	require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "notes", "x.md"), []byte("x"), 0o644))
	ok, err = k.Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok, "a later edit does not change completeness (B3S-23)")
	changed, reason, _, err := changeCheckerOf(t, k).Changed(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, changed)
	require.NotEmpty(t, reason)
}

func TestB3SkillMerge(t *testing.T) {
	k := skillKindUnderTest(t)
	h := newFakeHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionMerge
	b := newSkillBundle()
	b.add("notes", map[string]string{"other.md": "bundle"})
	stage := t.TempDir()
	writeSkill(t, stage, "notes", map[string]string{})
	_, err := skills.ApplyChange(skillsDir(h), skills.ChangeRequest{Kind: skills.KindInstall, Slug: "notes",
		StagedDir: filepath.Join(stage, "skills", "notes"), Expect: skills.Expectation{Absent: true},
		Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
	before, err := skills.ContentRevision(filepath.Join(skillsDir(h), "notes"))
	require.NoError(t, err)

	kp, err := planSkills(t, h, b)
	require.NoError(t, err)
	it := &kp.Items[0]
	require.Equal(t, omnpkg.ItemActionMerge, it.Action)
	require.Equal(t, "notes", it.Target)
	require.NotEmpty(t, it.Identity)
	require.Equal(t, "notes", kp.Renames.Skills["notes"])
	require.NoError(t, omnpkg.CheckRowTargetName(kp.Rows[0]))
	require.Len(t, kp.Warnings, 1, "content differs: skill_kept_yours")

	require.NoError(t, k.Write(context.Background(), h, it, b.p))
	require.Equal(t, omnpkg.ItemStateUnchanged, it.State)
	after, err := skills.ContentRevision(filepath.Join(skillsDir(h), "notes"))
	require.NoError(t, err)
	require.Equal(t, before, after, "nothing about the existing skill changes")
	ok, err := k.Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, k.Undo(context.Background(), h, *it))
	_, statErr := os.Stat(filepath.Join(skillsDir(h), "notes"))
	require.NoError(t, statErr, "undo of a merge does nothing")

	t.Run("target changed since the plan", func(t *testing.T) {
		kp, err := planSkills(t, h, b)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "notes", "new.md"), []byte("x"), 0o644))
		err = k.Write(context.Background(), h, &kp.Items[0], b.p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStateRefused, kp.Items[0].State)
	})
}

func TestB3SkillReplaceRules(t *testing.T) {
	t.Run("unstamped target: added as a copy", func(t *testing.T) {
		h := newFakeHost(t)
		h.RunCtx.Mode = omnpkg.ItemActionReplace
		writeSkill(t, h.HomeDir, "notes", map[string]string{}) // made outside Omnipus: no generation
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		kp, err := planSkills(t, h, b)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Equal(t, "notes-imported", kp.Items[0].Target)
		require.Contains(t, kp.Rows[0].Details, "This skill has no identity record here yet, so it can't be replaced. It is added as a copy.")
	})
	t.Run("case twins need a pick", func(t *testing.T) {
		h := newFakeHost(t)
		h.RunCtx.Mode = omnpkg.ItemActionMerge
		writeSkill(t, h.HomeDir, "notes", map[string]string{})
		writeSkill(t, h.HomeDir, "Notes", map[string]string{})
		b := newSkillBundle()
		b.add("notes", map[string]string{})
		_, err := planSkills(t, h, b)
		require.Equal(t, omnpkg.CodeTargetAmbiguous, omnpkg.CodeOf(err))
	})
}
