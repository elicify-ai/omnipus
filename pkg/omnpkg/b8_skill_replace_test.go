package omnpkg_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B8T-32 / S-07b / D-B3-3,4: REAL skill install, Replace pipeline and
// person reverse loop. The late edit happens AFTER approval, at the actual
// filesystem edge, with the same generation. It must not be overwritten by
// a restore that refreshes its expected revision from the current file.
func TestB8SkillReplace_RealPipelineThenPersonUndo(t *testing.T) {
	for _, outside := range []bool{false, true} {
		name := "untouched_restores"
		if outside {
			name = "same_generation_late_edit_kept"
		}
		t.Run(name, func(t *testing.T) {
			h := newFakeHost(t)
			private, err := omnpkg.OpenDirStore(filepath.Join(h.Home(), "b8-skill-private"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, private.Close()) })
			h.RunCtx.Private = private
			original := newSkillBundle()
			original.add("b8-notes", map[string]string{"old_only.md": "old private note\n"})
			first, err := writeOneSkill(t, h, original)
			require.NoError(t, err)
			root := filepath.Join(skillsDir(h), "b8-notes")
			beforeInstructions, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
			require.NoError(t, err)
			require.NotEmpty(t, first.Identity)
			h.RunCtx.Mode = "replace"
			incoming := newSkillBundle()
			incoming.add("b8-notes", map[string]string{"new_only.md": "new imported note\n"})
			plan, err := planSkills(t, h, incoming)
			if omnpkg.CodeOf(err) == omnpkg.CodeNotBuilt {
				t.Fatal("BLOCKED: skill Replace pipeline not implemented - required by B8T-32 / S-07b / D-B3-3,4; actual stamped replace target fixture exists")
			}
			require.NoError(t, err)
			require.Len(t, plan.Items, 1)
			it := plan.Items[0]
			require.Equal(t, "replace", it.Action)
			require.Equal(t, "b8-notes", it.Target)
			require.Equal(t, first.Identity, it.Identity, "Replace keeps the generation")
			kind := skillKindUnderTest(t)
			require.NoError(t, kind.Write(context.Background(), h, &it, incoming.p))
			require.Equal(t, omnpkg.ItemStateWritten, it.State)
			live, err := os.ReadFile(filepath.Join(root, "new_only.md"))
			require.NoError(t, err)
			require.Equal(t, "new imported note\n", string(live), "instrument: the new folder really published")
			require.NoFileExists(t, filepath.Join(root, "old_only.md"), "whole-folder replacement, not just add")
			changed, reason, approved, err := changeCheckerOf(t, kind).Changed(context.Background(), h, it)
			require.NoError(t, err)
			require.False(t, changed, "instrument: the unedited actual Replace is eligible for person Undo")
			require.Empty(t, reason)
			require.NotEmpty(t, approved, "real skill footprint for the person approval")
			it.Approved = approved
			if outside {
				require.NoError(t, os.WriteFile(filepath.Join(root, "new_only.md"), []byte("late same-generation edit\n"), 0o600))
			}
			gen, err := skills.ReadGeneration(root)
			require.NoError(t, err)
			require.Equal(t, first.Identity, gen, "control: the competitor is an edit, not recreation")
			h.RunCtx.UndoPolicy = "person"
			dir := filepath.Join(h.Home(), "b8-skill-reverse-journal")
			require.NoError(t, os.MkdirAll(dir, 0o700))
			journal := omnpkg.JournalFile{Version: 2, StagingID: "b8-skill-reverse", State: omnpkg.JournalRollingBack, UndoPolicy: "person", Items: []omnpkg.JournalItem{it}}
			require.NoError(t, omnpkg.WriteJournal(dir, journal), "approval is durable before the inverse")
			loop := omnpkg.NewImportLoop(h, []omnpkg.ItemKind{kind}, nil, journal.Items, func(items []omnpkg.JournalItem) error {
				journal.Items = items
				return omnpkg.WriteJournal(dir, journal)
			})
			loop.SetUndoMarks(nil, func(marks omnpkg.UndoMarks) error {
				journal.UndoMarks = marks
				return omnpkg.WriteJournal(dir, journal)
			})
			require.Empty(t, loop.UndoPerson(context.Background()))
			saved, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			require.Equal(t, loop.Items()[0].State, saved.Items[0].State, "real inverse outcome persisted")
			if outside {
				live, err = os.ReadFile(filepath.Join(root, "new_only.md"))
				require.NoError(t, err)
				require.Equal(t, "late same-generation edit\n", string(live))
				require.NoFileExists(t, filepath.Join(root, "old_only.md"), "late-edit refusal must precede restoration")
				require.Equal(t, omnpkg.ItemStateKept, loop.Items()[0].State)
				require.Equal(t, "changed_during_undo", loop.Items()[0].KeptReason)
			} else {
				live, err = os.ReadFile(filepath.Join(root, "old_only.md"))
				require.NoError(t, err)
				require.Equal(t, "old private note\n", string(live))
				instructions, instructionErr := os.ReadFile(filepath.Join(root, "SKILL.md"))
				require.NoError(t, instructionErr)
				require.Equal(t, beforeInstructions, instructions, "exact original instructions restored")
				require.NoFileExists(t, filepath.Join(root, "new_only.md"))
				require.Equal(t, omnpkg.ItemStateUndone, loop.Items()[0].State)
			}
			gen, err = skills.ReadGeneration(root)
			require.NoError(t, err)
			require.Equal(t, first.Identity, gen, "inverse keeps the same skill identity")
		})
	}
}
