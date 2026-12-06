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
			beforeGen, err := os.ReadFile(filepath.Join(root, skills.SkillIdentityFile))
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
			afterGen, err := os.ReadFile(filepath.Join(root, skills.SkillIdentityFile))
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
				require.Equal(t, skills.PersistenceDone, out.PersistenceStatus)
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

// No production test-only control may be invented. These rows remain loud
// until the lead supplies a genuine step-signal boundary in the real path.
func TestB8SkillReplace_CaptureToPipelineControlRequired(t *testing.T) {
	t.Fatal("BLOCKED: deterministic control after CaptureForReplace checkpoint and before ApplyChange takes its own lock not implemented - required by B3-S-R7 / B3T-R2; save R2 there, assert typed target_changed/no-write and automatic inverse leaves R2; no timer and no production test-only seam")
}

func TestB8SkillReplace_ReturnToCheckpointControlRequired(t *testing.T) {
	t.Fatal("BLOCKED: deterministic control after ApplyChange returns R1 and before the kind's written checkpoint not implemented - required by B3-S-R10 / B3T-17 for BOTH Add and Replace; save R2 there, assert WrittenFingerprint remains R1, person inverse keeps R2 and automatic inverse restores/removes; no post-checkpoint substitute or production test-only seam")
}
