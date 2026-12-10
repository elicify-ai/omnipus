package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B8T-10b / B8-S-07/07b: a direct outside write and an identical-byte
// reinstall are separate authorities. Both interleave after Apply's digest
// check, before the real skill CaptureForReplace, with unchanged controls.
func TestB8SkillOutside_PostDigestWriteControlRequired(t *testing.T) {
	for _, change := range []string{"content", "generation"} {
		t.Run(change, func(t *testing.T) {
			for _, changed := range []bool{false, true} {
				name := "unchanged"
				if changed {
					name = "outside_edit"
				}
				t.Run(name, func(t *testing.T) { b8RunOutsideSkill(t, change, changed) })
			}
		})
	}
}

func b8RunOutsideSkill(t *testing.T, change string, changed bool) {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	generation, oldMD := b8SeedSkill(t, f.api.homePath)
	root := filepath.Join(f.api.homePath, "skills", "b8-notes")
	beforeRevision, err := skills.ContentRevision(root)
	require.NoError(t, err)
	expectedGeneration := generation
	observed := 0
	_, control := b8PostDigestControl(t, 10, omnpkg.OrderSkill-1, func() {
		observed++
		require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")), "hook precedes the real skill replacement")
		require.NoFileExists(t, filepath.Join(root, "new.md"))
		if !changed {
			return
		}
		if change == "content" {
			require.NoError(t, os.WriteFile(filepath.Join(root, "old.md"), []byte("outside direct skill edit\n"), 0o600))
			revision, readErr := skills.ContentRevision(root)
			require.NoError(t, readErr)
			require.NotEqual(t, beforeRevision, revision, "instrument: filesystem edit changes the real content token")
			return
		}
		b8ReinstallIdenticalSkill(t, f.api.homePath, beforeRevision, oldMD)
		var readErr error
		expectedGeneration, readErr = skills.ReadGeneration(root)
		require.NoError(t, readErr)
		require.NotEqual(t, generation, expectedGeneration, "instrument: reinstall makes a new incarnation")
		revision, readErr := skills.ContentRevision(root)
		require.NoError(t, readErr)
		require.Equal(t, beforeRevision, revision, "the generation row cannot accidentally be a content-change test")
	})
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"}, b8SkillElement(), control))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	row := b8Row(t, preview.Items, "skill:B8-Notes")
	require.Equal(t, "replace", string(row.Action))
	require.NotNil(t, row.TargetId)
	require.Equal(t, "b8-notes", *row.TargetId)
	require.Zero(t, observed, "the fault must not run at upload/replan or before the digest check")
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, 1, observed)
	if changed {
		requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodeTargetChanged)
		require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")), "refused replacement did not publish imported instructions")
		wantNote := "original private note\n"
		if change == "content" {
			wantNote = "outside direct skill edit\n"
		}
		require.Equal(t, wantNote, string(fileBytes(t, filepath.Join(root, "old.md"))))
		require.NoFileExists(t, filepath.Join(root, "new.md"))
	} else {
		require.Equal(t, http.StatusOK, got.Code, "unchanged real skill must replace successfully; body=%s", got.Body)
		require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
		require.NoFileExists(t, filepath.Join(root, "old.md"))
	}
	afterGeneration, err := skills.ReadGeneration(root)
	require.NoError(t, err)
	require.Equal(t, expectedGeneration, afterGeneration, "neither a refused replace nor an unchanged replace may replace the target incarnation")
}

func b8ReinstallIdenticalSkill(t *testing.T, home, revision string, oldMD []byte) {
	t.Helper()
	skillsRoot := filepath.Join(home, "skills")
	out, err := skills.ApplyChange(skillsRoot, skills.ChangeRequest{Kind: skills.KindDelete, Slug: "b8-notes", Expect: skills.Expectation{Revision: revision}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-post-digest-reinstall"}})
	require.NoError(t, err)
	require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
	stage := t.TempDir()
	b6Write(t, filepath.Join(stage, "SKILL.md"), oldMD)
	b6Write(t, filepath.Join(stage, "old.md"), []byte("original private note\n"))
	out, err = skills.ApplyChange(skillsRoot, skills.ChangeRequest{Kind: skills.KindInstall, Slug: "b8-notes", StagedDir: stage, Expect: skills.Expectation{Absent: true}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-post-digest-reinstall"}})
	require.NoError(t, err)
	require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
}
