package omnpkg_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B3R-03 / DB3-5(g): an identical replacement is complete but owns nothing.
// Real pipeline/parts/private scratch; no test-side content-revision oracle.
func TestB8SkillReplace_NoOpOwnsNothing(t *testing.T) {
	h := newFakeHost(t)
	bundle := newSkillBundle()
	bundle.add("b8-notes", map[string]string{"old.md": "original note\n"})
	first, err := writeOneSkill(t, h, bundle)
	require.NoError(t, err)
	before, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
	require.NoError(t, err)
	h.RunCtx.Mode = "replace"
	plan, err := planSkills(t, h, bundle)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	item := plan.Items[0]
	require.Equal(t, "replace", item.Action)
	checkpoints := len(h.Checkpoints)
	kind := skillKindUnderTest(t)
	require.NoError(t, kind.Write(context.Background(), h, &item, bundle.p))
	require.Equal(t, omnpkg.ItemStateUnchanged, item.State)
	require.Empty(t, item.Before, "no-op Replace captures no before-image")
	require.Equal(t, first.Identity, item.Identity)
	require.Len(t, h.Checkpoints, checkpoints+1)
	require.Equal(t, omnpkg.ItemStateUnchanged, h.Checkpoints[checkpoints].State, "never checkpoint applying for a no-op")
	names, err := h.RunCtx.Private.List("")
	require.NoError(t, err)
	require.Empty(t, names, "no private image for an unchanged item")
	present, err := kind.Present(context.Background(), h, item)
	require.NoError(t, err)
	require.True(t, present, "D8-18: unchanged no-op is complete")
	h.RunCtx.UndoPolicy = omnpkg.UndoAutomatic
	require.NoError(t, kind.Undo(context.Background(), h, item))
	after, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
	require.NoError(t, err)
	require.Equal(t, before, after, "no inverse may change a no-op's existing target")
}

// D3-13 / B3R-03 / DB3-5(j): private storage failure is before publication,
// not an invitation to proceed without a restorable before-image.
func TestB8SkillReplace_BeforeImageFailureWritesNothing(t *testing.T) {
	h := newFakeHost(t)
	original := newSkillBundle()
	original.add("b8-notes", map[string]string{"old.md": "original note\n"})
	_, err := writeOneSkill(t, h, original)
	require.NoError(t, err)
	before, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
	require.NoError(t, err)
	h.RunCtx.Mode = "replace"
	incoming := newSkillBundle()
	incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
	plan, err := planSkills(t, h, incoming)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	item := plan.Items[0]
	require.Equal(t, "replace", item.Action)
	storageFailure := errors.New("b8: before-image storage unavailable")
	private, ok := h.RunCtx.Private.(*fakePrivate)
	require.True(t, ok, "fixture: fail only the private-storage edge")
	private.CreateErr = storageFailure
	checkpoints := len(h.Checkpoints)
	err = skillKindUnderTest(t).Write(context.Background(), h, &item, incoming.p)
	require.ErrorIs(t, err, storageFailure)
	require.Equal(t, omnpkg.ItemStatePlanned, item.State, "capture failed before applying or publication")
	require.Empty(t, item.Before)
	require.Len(t, h.Checkpoints, checkpoints, "never checkpoint a write for failed private capture")
	after, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
	require.NoError(t, err)
	require.Equal(t, before, after, "all original files, generation and history survive")
	require.NoFileExists(t, filepath.Join(skillsDir(h), "b8-notes", "new.md"))
	scratch, err := os.ReadDir(private.scratchRoot)
	require.NoError(t, err)
	require.Empty(t, scratch, "CA154: failed capture also releases staged private scratch")
}

// B3R-05 / B3-S-R8: after deletion and same-byte reinstall, the folder is
// another person's incarnation. Automatic and person inverses both keep it.
func TestB8SkillReplace_IncarnationBeforeUndoKept(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			h := newFakeHost(t)
			original := newSkillBundle()
			original.add("b8-notes", map[string]string{"old.md": "original note\n"})
			_, err := writeOneSkill(t, h, original)
			require.NoError(t, err)
			h.RunCtx.Mode = "replace"
			incoming := newSkillBundle()
			incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
			plan, err := planSkills(t, h, incoming)
			require.NoError(t, err)
			require.Len(t, plan.Items, 1)
			item := plan.Items[0]
			kind := skillKindUnderTest(t)
			require.NoError(t, kind.Write(context.Background(), h, &item, incoming.p))
			require.Equal(t, omnpkg.ItemStateWritten, item.State)
			out, err := skills.ApplyChange(skillsDir(h), skills.ChangeRequest{Kind: skills.KindDelete, Slug: "b8-notes", Expect: skills.Expectation{Revision: item.WrittenFingerprint}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-new-incarnation"}})
			require.NoError(t, err)
			require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
			h.RunCtx.Mode = "new"
			second, err := writeOneSkill(t, h, incoming)
			require.NoError(t, err)
			require.NotEqual(t, item.Identity, second.Identity, "instrument: real creation minted another identity")
			require.Equal(t, item.WrittenFingerprint, second.WrittenFingerprint, "instrument: content equality cannot prove ownership")
			before, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
			require.NoError(t, err)
			h.RunCtx.UndoPolicy = policy
			require.NoError(t, kind.Undo(context.Background(), h, item))
			after, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
			require.NoError(t, err)
			require.Equal(t, before, after, "never restore over another incarnation, even with identical bytes")
			require.NoFileExists(t, filepath.Join(skillsDir(h), "b8-notes", "old.md"))
		})
	}
}

// B3R-05: automatic inverse restores an owned Replace even if its folder
// was later deleted; person Undo of absence is covered by the real HTTP row.
func TestB8SkillReplace_AutomaticRestoresDeletedTarget(t *testing.T) {
	h := newFakeHost(t)
	original := newSkillBundle()
	original.add("b8-notes", map[string]string{"old.md": "original note\n"})
	first, err := writeOneSkill(t, h, original)
	require.NoError(t, err)
	root := filepath.Join(skillsDir(h), "b8-notes")
	instructions, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	require.NoError(t, err)
	h.RunCtx.Mode = "replace"
	incoming := newSkillBundle()
	incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
	plan, err := planSkills(t, h, incoming)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	item := plan.Items[0]
	kind := skillKindUnderTest(t)
	require.NoError(t, kind.Write(context.Background(), h, &item, incoming.p))
	require.Equal(t, omnpkg.ItemStateWritten, item.State)
	out, err := skills.ApplyChange(skillsDir(h), skills.ChangeRequest{Kind: skills.KindDelete, Slug: "b8-notes", Expect: skills.Expectation{Revision: item.WrittenFingerprint}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-delete-owned-replace"}})
	require.NoError(t, err)
	require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
	require.NoDirExists(t, root, "instrument: product Delete really removed the synthetic skill")
	h.RunCtx.UndoPolicy = omnpkg.UndoAutomatic
	require.NoError(t, kind.Undo(context.Background(), h, item))
	body, err := os.ReadFile(filepath.Join(root, "old.md"))
	require.NoError(t, err)
	require.Equal(t, "original note\n", string(body))
	body, err = os.ReadFile(filepath.Join(root, "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, instructions, body)
	generation, err := skills.ReadGeneration(root)
	require.NoError(t, err)
	require.Equal(t, first.Identity, generation, "automatic restoration recovers the original identity, not a fresh install")
	require.NoFileExists(t, filepath.Join(root, "new.md"))
}
