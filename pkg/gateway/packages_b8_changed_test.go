package gateway

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B8T-07 / DB8-4 / B8-S-07: unchanged controls and actual filesystem edits
// after digest verification, before each real target step. At phases 40/60
// use Merge so phase30 owns no replacement of the outside instructions; a
// separate Replace-chain row pins automatic restoration of owned phase30.
func TestB8Changed_PostDigestPhaseControlsRequired(t *testing.T) {
	for _, phase := range []int{10, 20, 30, 40, 60} {
		t.Run(fmt.Sprintf("phase_%d", phase), func(t *testing.T) {
			for _, changed := range []bool{false, true} {
				name := "unchanged"
				if changed {
					name = "outside_edit"
				}
				t.Run(name, func(t *testing.T) { b8RunPostDigestPhase(t, phase, changed) })
			}
		})
	}
}

func b8RunPostDigestPhase(t *testing.T, phase int, changed bool) {
	t.Helper()
	f := newB8GatewayFixture(t, true)
	generation, oldMD := b8SeedSkill(t, f.api.homePath)
	oldSkill := filepath.Join(f.api.homePath, "skills", "b8-notes")
	const beforeInstructions = "phase workspace before\n"
	const outsideInstructions = "outside post-digest instructions\n"
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, beforeInstructions))
	store := agentstore.New(f.api.homePath)
	beforeAgent, err := store.ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	beforeTeam := b8LoadTeam(t, f.api.homePath, f.ws)
	beforeEdges, valid := workspace.LoadDelegation(f.api.homePath, f.ws)
	require.True(t, valid)
	mode := "replace"
	var decisions []gen.PackageImportDecision
	if phase >= 40 {
		mode = "merge"
		// CA181: Merge permits merge/add, not replace. Keep the person's skill
		// under a non-clashing slug so the import owns a real earlier addition.
		personSkill := filepath.Join(f.api.homePath, "skills", "b8-person-notes")
		require.NoError(t, os.Rename(oldSkill, personSkill))
		oldSkill = personSkill
	}
	order := omnpkg.OrderWorkspace - 1
	if phase == 10 {
		order = omnpkg.OrderSkill - 1
	} else if phase == 20 || phase == 40 {
		order = omnpkg.OrderAgent - 1
	}
	var importedSkill string
	var outsideAgent agentstore.RawState
	observed := 0
	_, control := b8PostDigestControl(t, phase, order, func() {
		observed++
		require.Equal(t, 1, observed, "control runs once at the requested phase")
		if phase > 10 {
			require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(importedSkill, "new.md"))), "earlier real skill write completed before this phase")
		} else {
			require.Equal(t, oldMD, fileBytes(t, filepath.Join(oldSkill, "SKILL.md")), "phase10 control precedes the real skill write")
		}
		if !changed {
			return
		}
		switch phase {
		case 10:
			require.NoError(t, os.WriteFile(filepath.Join(oldSkill, "old.md"), []byte("outside skill bytes\n"), 0o600))
		case 20:
			require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", b8LiveAgentID, "AGENT.md"), []byte(outsideInstructions), 0o600))
			outsideAgent, err = store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			require.NotEqual(t, beforeAgent.Revision, outsideAgent.Revision)
		default:
			require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, outsideInstructions))
		}
	})
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"}, b8SkillElement(),
		b8WorkspaceElement(t, "phase-studio", "B8 destination", []string{}), control))
	preview := b8Preview(t, b8Replan(t, f, f.first, mode, decisions))
	require.NotNil(t, preview.PlanDigest)
	require.Zero(t, observed, "upload and replan never run the post-digest Write control")
	skillRow := b8Row(t, preview.Items, "skill:B8-Notes")
	importedSkill = b8SkillPlannedRoot(t, f, skillRow)
	workspaceRow := b8Row(t, preview.Items, "workspace:phase-studio")
	require.Equal(t, mode, string(workspaceRow.Action))
	require.NotNil(t, workspaceRow.TargetId)
	require.Equal(t, f.ws, *workspaceRow.TargetId)
	if phase >= 40 {
		require.Equal(t, "add", string(skillRow.Action), "fixture must own a real earlier skill addition")
	} else {
		require.Equal(t, "replace", string(skillRow.Action), "fixture must own a real earlier skill replacement")
	}
	got := b8Apply(t, f, f.first, mode, preview.PlanDigest, decisions)
	require.Equal(t, 1, observed, "the row must execute past digest verification")
	if !changed {
		require.Equal(t, http.StatusOK, got.Code, "unchanged target must complete every real phase; body=%s", got.Body)
		require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(importedSkill, "new.md"))))
		require.Contains(t, b8LoadTeam(t, f.api.homePath, f.ws), b8LiveAgentID, "phase40 join actually ran")
		journal, readErr := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
		require.NoError(t, readErr)
		require.Equal(t, omnpkg.JournalDone, journal.State)
		found := false
		for _, it := range journal.Items {
			if it.Ref == "workspace:phase-studio" && it.Phase == 60 {
				found = true
				require.Contains(t, []string{omnpkg.ItemStateWritten, omnpkg.ItemStateUnchanged}, it.State)
				require.NotEmpty(t, it.WrittenFingerprint, "phase60 completed, not an earlier-phase HTTP false green")
			}
		}
		require.True(t, found)
		return
	}
	er := requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodeTargetChanged)
	require.NotNil(t, er.Details)
	require.Equal(t, "target_changed", (*er.Details)["reason"])
	// The refused step cannot consume the competing edit; only earlier OWNED
	// work is rolled back. Merge phase30 is unchanged and owns no instructions.
	if phase == 10 {
		require.Equal(t, "outside skill bytes\n", string(fileBytes(t, filepath.Join(oldSkill, "old.md"))))
	} else {
		require.Equal(t, "original private note\n", string(fileBytes(t, filepath.Join(oldSkill, "old.md"))), "earlier owned replacement restored")
	}
	require.Equal(t, oldMD, fileBytes(t, filepath.Join(oldSkill, "SKILL.md")))
	require.NoFileExists(t, filepath.Join(importedSkill, "new.md"), "earlier real skill addition was undone (or refused before it wrote)")
	afterGeneration, err := skills.ReadGeneration(oldSkill)
	require.NoError(t, err)
	require.Equal(t, generation, afterGeneration)
	afterAgent, err := store.ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	if phase == 20 {
		require.Equal(t, outsideAgent, afterAgent, "refused phase20 leaves outside AGENT.md and every other target byte untouched")
	} else {
		require.Equal(t, beforeAgent, afterAgent, "earlier owned agent Replace restored; unchanged Merge never rewrote it")
	}
	wantInstructions := beforeInstructions
	if phase >= 30 {
		wantInstructions = outsideInstructions
	}
	require.Equal(t, wantInstructions, string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws), "no refused member addition, earlier owned join rolled back")
	afterEdges, valid := workspace.LoadDelegation(f.api.homePath, f.ws)
	require.True(t, valid)
	require.Equal(t, beforeEdges, afterEdges, "no refused self-edge or team-line addition")
}
