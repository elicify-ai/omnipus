package omnpkg_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B3R-02,07 / B3-S-R9: preview never offers an inverse it cannot execute.
// Expected actions are fixed from the spec, not from CanRestore's result.
// The only replaced boundary is the process's stored-secret provider.
func TestB8SkillPlan_RestorabilityClasses(t *testing.T) {
	for _, tc := range []struct{ name, extra, secret, want string }{
		{"regular_stamped", "", "", "replace"},
		{"hidden_file", "hidden", "", "add"},
		{"symlink", "link", "", "add"},
		{"four_byte_secret", "secret", "abcd", "add"},
		{"three_byte_secret", "secret", "abc", "replace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t)
			original := newSkillBundle()
			original.add("b8-notes", map[string]string{"old.md": "original note\n"})
			written, err := writeOneSkill(t, h, original)
			require.NoError(t, err)
			require.NotEmpty(t, written.Identity)
			root := filepath.Join(skillsDir(h), "b8-notes")
			switch tc.extra {
			case "hidden":
				require.NoError(t, os.MkdirAll(filepath.Join(root, ".cache"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(root, ".cache", "x"), []byte("outside cache"), 0o600))
			case "link":
				outside := filepath.Join(h.Home(), "outside-link-target")
				require.NoError(t, os.WriteFile(outside, []byte("synthetic outside file"), 0o600))
				require.NoError(t, os.Symlink(outside, filepath.Join(root, "link.md")))
			case "secret":
				require.NoError(t, os.WriteFile(filepath.Join(root, "secret.md"), []byte("literal "+tc.secret+" here"), 0o600))
			}
			prior := skills.SecretValuesProvider
			t.Cleanup(func() { skills.SecretValuesProvider = prior })
			skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
				if tc.secret == "" {
					return nil, nil
				}
				return []credentials.NamedValue{{Name: "B8_SYNTHETIC_SECRET", Value: tc.secret}}, nil
			}
			beforeGen, err := os.ReadFile(filepath.Join(root, ".omnipus-identity"))
			require.NoError(t, err)
			beforeMD, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
			require.NoError(t, err)
			checkpoints := len(h.Checkpoints)
			h.RunCtx.Mode = "replace"
			incoming := newSkillBundle()
			incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
			plan, err := planSkills(t, h, incoming)
			require.NoError(t, err)
			require.Len(t, plan.Items, 1)
			require.Equal(t, tc.want, plan.Items[0].Action)
			wantTarget := "b8-notes"
			if tc.want == "add" {
				wantTarget = "b8-notes-imported"
			}
			require.Equal(t, wantTarget, plan.Items[0].Target)
			if tc.want == "replace" {
				require.Equal(t, written.Identity, plan.Items[0].Identity)
			}
			afterGen, err := os.ReadFile(filepath.Join(root, ".omnipus-identity"))
			require.NoError(t, err)
			afterMD, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
			require.NoError(t, err)
			require.Equal(t, beforeGen, afterGen, "Plan never restamps a live skill")
			require.Equal(t, beforeMD, afterMD)
			require.Equal(t, checkpoints, len(h.Checkpoints), "preview checkpoints no mutation")
			require.NoDirExists(t, filepath.Join(skillsDir(h), "b8-notes-imported"))
		})
	}
}

// B3-S-R3,R6,R9: the token covers both content and incarnation, and the
// restorability check runs again at the actual step. No timer or write mock.
func TestB8SkillReplace_TargetChangedBeforeStep(t *testing.T) {
	for _, change := range []string{"content", "same_bytes_reinstalled", "hidden_file"} {
		t.Run(change, func(t *testing.T) {
			h := newFakeHost(t)
			old := newSkillBundle()
			old.add("b8-notes", map[string]string{"old.md": "original note\n"})
			first, err := writeOneSkill(t, h, old)
			require.NoError(t, err)
			h.RunCtx.Mode = "replace"
			incoming := newSkillBundle()
			incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
			plan, err := planSkills(t, h, incoming)
			require.NoError(t, err)
			require.Len(t, plan.Items, 1)
			it := plan.Items[0]
			require.Equal(t, "replace", it.Action)
			root := filepath.Join(skillsDir(h), "b8-notes")
			if change == "same_bytes_reinstalled" {
				out, deleteErr := skills.ApplyChange(skillsDir(h), skills.ChangeRequest{Kind: skills.KindDelete, Slug: "b8-notes", Expect: skills.Expectation{Revision: first.WrittenFingerprint}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-synthetic-competitor"}})
				require.NoError(t, deleteErr)
				require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
				// Only the synthetic product folder is deleted by the real product API.
				// Every dispatch receipt, log, report and worktree stays untouched.
				h.RunCtx.Mode = "new"
				second, installErr := writeOneSkill(t, h, old)
				require.NoError(t, installErr)
				require.NotEqual(t, first.Identity, second.Identity)
				require.Equal(t, first.WrittenFingerprint, second.WrittenFingerprint, "same bytes, different incarnation")
				h.RunCtx.Mode = "replace"
			} else {
				path, body := "old.md", "outside edit\n"
				if change == "hidden_file" {
					path, body = ".outside", "outside hidden file\n"
				}
				require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(body), 0o600))
			}
			before, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
			require.NoError(t, err)
			err = skillKindUnderTest(t).Write(context.Background(), h, &it, incoming.p)
			var pe *omnpkg.PackageError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, "target_changed", pe.Code)
			require.Equal(t, omnpkg.ItemStatePlanned, it.State, "pre-capture refusal proves no write")
			after, err := skills.SkillParts(skillsDir(h), skills.SkillHistoryRoot(skillsDir(h)), "b8-notes")
			require.NoError(t, err)
			require.Equal(t, before, after, "every competitor part survives exact refusal")
			require.NoFileExists(t, filepath.Join(root, "new.md"))
		})
	}
}

// A Host checkpoint is the existing durable step signal. The competing edit
// uses the real skills pipeline before the recording Host acknowledges it.
type b8SkillStepHost struct {
	*fakeHost
	beforeCheckpoint func(*omnpkg.JournalItem)
}

func (h *b8SkillStepHost) Checkpoint(it *omnpkg.JournalItem) error {
	if h.beforeCheckpoint != nil {
		h.beforeCheckpoint(it)
	}
	return h.fakeHost.Checkpoint(it)
}

func b8SkillStepEdit(t *testing.T, h *b8SkillStepHost, slug, revision string) string {
	t.Helper()
	out, err := skills.ApplyChange(skillsDir(h.fakeHost), skills.ChangeRequest{
		Kind: skills.KindEdit, Slug: slug, Path: "SKILL.md",
		Content: []byte(b8WP6Md(slug, "person saved revision R2")),
		Expect:  skills.Expectation{Revision: revision},
		Actor:   skills.ChangeActor{Kind: "person", Tool: "b8-checkpoint-competitor"},
	})
	require.NoError(t, err)
	require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
	require.NotEqual(t, revision, out.Revision, "instrument: R2 differs from the pre-edit revision")
	return out.Revision
}

// B3-S-R7 / B3T-R2: a refused replace owns no bytes, even though its
// before-image is already durable. Automatic undo must not restore it.
func TestB8SkillReplace_CaptureToPipelineControlRequired(t *testing.T) {
	h := &b8SkillStepHost{fakeHost: newFakeHost(t)}
	private, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
	h.RunCtx.Private = private
	old := newSkillBundle()
	old.add("b8-notes", map[string]string{"old.md": "original note\n"})
	first, err := writeOneSkill(t, h.fakeHost, old)
	require.NoError(t, err)
	h.RunCtx.Mode = omnpkg.ItemActionReplace
	incoming := newSkillBundle()
	incoming.add("b8-notes", map[string]string{"new.md": "incoming note\n"})
	plan, err := planSkills(t, h, incoming)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	it := plan.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	root := filepath.Join(skillsDir(h.fakeHost), "b8-notes")
	signals := 0
	var r2 map[string]string
	h.beforeCheckpoint = func(cp *omnpkg.JournalItem) {
		if cp.Ref != it.Ref || cp.State != omnpkg.ItemStateApplying {
			return
		}
		signals++
		require.Equal(t, 1, signals, "instrument: exactly the post-capture applying signal")
		require.NotEmpty(t, cp.Before, "B3-S-R7: capture completed before the edit")
		b8SkillStepEdit(t, h, it.Target, first.WrittenFingerprint)
		r2 = oeTree(t, root)
	}
	err = skillKindUnderTest(t).Write(context.Background(), h, &it, incoming.p)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, omnpkg.CodeTargetChanged, pe.Code)
	require.Equal(t, "b8-notes", pe.Detail["target"])
	require.Equal(t, 1, signals, "instrument: real capture-to-write window was reached")
	require.Equal(t, omnpkg.ItemStateRefused, it.State)
	require.Equal(t, r2, oeTree(t, root), "B3-S-R7: refusal wrote nothing of the incoming skill")
	require.NoFileExists(t, filepath.Join(root, "new.md"))
	h.RunCtx.Op, h.RunCtx.UndoPolicy = omnpkg.RunOpUndo, omnpkg.UndoAutomatic
	start := len(h.Checkpoints)
	loop := omnpkg.NewImportLoop(h, []omnpkg.ItemKind{skillKindUnderTest(t)}, nil, []omnpkg.JournalItem{it}, func([]omnpkg.JournalItem) error { return nil })
	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
	require.Equal(t, omnpkg.ItemStateRefused, loop.Items()[0].State, "refused item never becomes undone")
	require.Equal(t, r2, oeTree(t, root), "B3-S-R7: automatic inverse restores nothing over R2")
	generation, err := skills.ReadGeneration(root)
	require.NoError(t, err)
	require.Equal(t, first.Identity, generation, "B3-S-R7: the competing edit keeps G1")
	for _, cp := range h.Checkpoints[start:] {
		require.NotEqual(t, omnpkg.ItemStateUndone, cp.State)
	}
}

// B3-S-R10 / B3T-17: after a successful Add or Replace, R1 belongs to the
// import, R2 does not. Person and automatic inverses intentionally differ.
func TestB8SkillReplace_ReturnToCheckpointControlRequired(t *testing.T) {
	for _, action := range []string{omnpkg.ItemActionAdd, omnpkg.ItemActionReplace} {
		for _, policy := range []string{omnpkg.UndoPerson, omnpkg.UndoAutomatic} {
			t.Run(action+"/"+policy, func(t *testing.T) { b8SkillReturnCheckpointCase(t, action, policy) })
		}
	}
}

func b8SkillReturnCheckpointCase(t *testing.T, action, policy string) {
	t.Helper()
	h := &b8SkillStepHost{fakeHost: newFakeHost(t)}
	private, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
	h.RunCtx.Private = private
	root := filepath.Join(skillsDir(h.fakeHost), "b8-notes")
	var original map[string]string
	if action == omnpkg.ItemActionReplace {
		old := newSkillBundle()
		old.add("b8-notes", map[string]string{"old.md": "original before-image\n"})
		_, err := writeOneSkill(t, h.fakeHost, old)
		require.NoError(t, err)
		original = oeTree(t, root)
		h.RunCtx.Mode = omnpkg.ItemActionReplace
	}
	incoming := newSkillBundle()
	incoming.add("b8-notes", map[string]string{"new.md": "import revision R1\n"})
	plan, err := planSkills(t, h, incoming)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	it := plan.Items[0]
	require.Equal(t, action, it.Action)
	r1 := it.Fingerprint // Spec relationship: the imported content's revision, not a post-write reread.
	require.NotEmpty(t, r1)
	signals := 0
	var r2 string
	var competing map[string]string
	h.beforeCheckpoint = func(cp *omnpkg.JournalItem) {
		if cp.Ref != it.Ref || cp.State != omnpkg.ItemStateWritten {
			return
		}
		signals++
		require.Equal(t, 1, signals, "instrument: before acknowledgement of the written checkpoint")
		live, revErr := skills.ContentRevision(root)
		require.NoError(t, revErr)
		require.Equal(t, r1, live, "instrument: real ApplyChange published the incoming R1")
		r2 = b8SkillStepEdit(t, h, it.Target, r1)
		competing = oeTree(t, root)
	}
	require.NoError(t, skillKindUnderTest(t).Write(context.Background(), h, &it, incoming.p))
	require.Equal(t, 1, signals, "instrument: returned-call-to-checkpoint edit occurred")
	require.Equal(t, omnpkg.ItemStateWritten, it.State)
	require.Equal(t, r1, it.WrittenFingerprint, "B3-S-R10: record the pipeline's R1, never the competing R2")
	require.NotEqual(t, r2, it.WrittenFingerprint)
	require.Equal(t, r1, h.Checkpoints[len(h.Checkpoints)-1].WrittenFingerprint)
	require.Equal(t, competing, oeTree(t, root))

	h.RunCtx.Op, h.RunCtx.UndoPolicy = omnpkg.RunOpUndo, policy
	dir := t.TempDir()
	journal := omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, State: omnpkg.JournalRollingBack, UndoPolicy: policy, Items: []omnpkg.JournalItem{it}}
	require.NoError(t, omnpkg.WriteJournal(dir, journal))
	loop := omnpkg.NewImportLoop(h, []omnpkg.ItemKind{skillKindUnderTest(t)}, nil, journal.Items, func(items []omnpkg.JournalItem) error {
		journal.Items = items
		return omnpkg.WriteJournal(dir, journal)
	})
	if policy == omnpkg.UndoPerson {
		require.Empty(t, loop.DecidePerson(context.Background()))
		journal.Items = loop.Items()
		require.NoError(t, omnpkg.WriteJournal(dir, journal), "W7: the keep decision is durable before act")
		require.Empty(t, loop.UndoPerson(context.Background()))
		require.Equal(t, omnpkg.ItemStateKept, loop.Items()[0].State)
		require.Equal(t, omnpkg.UndoKeptChangedSinceImport, loop.Items()[0].KeptReason)
		require.Equal(t, []string{"changed_since_import:" + it.Ref}, omnpkg.RecoveryLeftovers(loop.Items()))
		require.Equal(t, competing, oeTree(t, root), "B3-S-R10: person undo keeps all of R2")
	} else {
		require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
		require.Equal(t, omnpkg.ItemStateUndone, loop.Items()[0].State)
		if action == omnpkg.ItemActionReplace {
			require.Equal(t, original, oeTree(t, root), "B3-S-R10: automatic inverse restores the exact original skill")
		} else {
			require.NoDirExists(t, root, "B3-S-R10: automatic inverse removes the imported Add, including R2")
		}
	}
	saved, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, loop.Items(), saved.Items, "the real inverse/keep outcome is durable")
}
