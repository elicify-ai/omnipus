package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func TestPackageApplyRollbackDetailsListRemovedItems(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		code        string
		failUndo    bool
		keptChanged bool
	}{
		{"rolled_back", http.StatusInternalServerError, omnpkg.CodeImportRolledBack, false, false},
		{"target_changed", http.StatusConflict, omnpkg.CodeTargetChanged, false, false},
		{"incomplete", http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete, true, false},
		{"kept_changed", http.StatusInternalServerError, omnpkg.CodeImportRolledBack, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkRollbackItemRows(t, tc.status, tc.code, tc.failUndo, tc.keptChanged)
		})
	}
}

func checkRollbackItemRows(t *testing.T, status int, code string, failUndo, keptChanged bool) {
	t.Helper()
	const wsID, wsName = "rollout-lab", "Rollout Lab"
	f := newB8GatewayFixture(t, true)
	home := f.api.homePath
	_, oldSkill := b8SeedSkill(t, home)
	skillDir := filepath.Join(home, "skills", "b8-notes")
	store := agentstore.New(home)
	before, err := store.ReadRaw(b8LiveAgentID)
	require.NoError(t, err)

	// Refuse a new extension item at the process edge, after the real kinds
	// have changed disk. The refusing item writes nothing and must not be listed.
	observed := false
	var workspaceDir string
	fault, extension := b8PostDigestControl(t, packagePhaseLast, omnpkg.OrderWorkspace+1, func() {
		observed = true
		live, readErr := store.ReadRaw(b8LiveAgentID)
		require.NoError(t, readErr)
		require.NotEqual(t, before.Revision, live.Revision, "the agent replacement happened")
		require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(skillDir, "new.md"))))
		ids, readErr := workspace.ListWorkspaceIDs(home)
		require.NoError(t, readErr)
		for _, id := range ids {
			record, recordErr := workspace.LoadRecord(home, id)
			require.NoError(t, recordErr)
			if record.Name == wsName {
				workspaceDir = workspace.WorkspaceDir(home, id)
			}
		}
		require.NotEmpty(t, workspaceDir, "the named workspace was really written")
		if keptChanged {
			live, readErr = store.ReadRaw(b8LiveAgentID)
			require.NoError(t, readErr)
			changedMD := "outside edit while automatic rollback runs\n"
			_, changeErr := store.MutateStateWithAgentMD(b8LiveAgentID, live.Revision, nil, nil, &changedMD)
			require.NoError(t, changeErr, "the written agent changes before the automatic rollback reaches it")
		}
	})
	fault.writeErr = &omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable}
	if code == omnpkg.CodeTargetChanged {
		fault.writeErr = &omnpkg.PackageError{Code: omnpkg.CodeTargetChanged, Detail: map[string]string{"target": "changed-target"}}
		observe := fault.at
		fault.at = func(it *omnpkg.JournalItem) {
			observe(it)
			it.State = omnpkg.ItemStateRefused // The real kinds also mark compare refusals before returning.
		}
	}
	inverseFailed, keptAtRestore := false, false
	if failUndo {
		packageT5.RestoreExactBeforeWrite = func(id, part string, _ agentstore.RawState) error {
			require.Equal(t, b8LiveAgentID, id)
			require.Equal(t, "entity", part)
			inverseFailed = true
			return errors.New("test: refuse the first agent restore write")
		}
	}
	if keptChanged {
		packageT5.RestoreExactBeforeWrite = func(id, part string, live agentstore.RawState) error {
			require.Equal(t, b8LiveAgentID, id)
			require.NotEmpty(t, part)
			require.Equal(t, "outside edit while automatic rollback runs\n", string(live.AgentMD.Bytes),
				"the inverse sees the item changed after it was written")
			keptAtRestore = true
			return omnpkg.ErrChangedSinceApproval
		}
	}
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"}, b8SkillElement(),
		b8WorkspaceElement(t, wsID, wsName, []string{}), extension))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.NotNil(t, preview.PlanDigest)
	wsRow := b8Row(t, preview.Items, "workspace:"+wsID)
	require.Equal(t, gen.PackageItemRowActionAdd, wsRow.Action)
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.True(t, observed, "the failure must occur after all earlier real writes")
	er := requirePackageStatus(t, got, status, code)
	require.NotNil(t, er.Details)
	details := *er.Details
	require.Equal(t, failUndo, inverseFailed)
	require.Equal(t, keptChanged, keptAtRestore)
	require.Equal(t, oldSkill, fileBytes(t, filepath.Join(skillDir, "SKILL.md")))
	require.NoFileExists(t, filepath.Join(skillDir, "new.md"))
	require.NoDirExists(t, workspaceDir)
	live, err := store.ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	if failUndo {
		require.NotEqual(t, before, live, "a refused inverse is not a restoration")
		require.Equal(t, "agent:"+specSourceID, details["failed_ref"])
	} else if keptChanged {
		require.NotEqual(t, before, live, "the kept item retains its changed bytes instead of the before-image")
		require.Equal(t, "outside edit while automatic rollback runs\n", string(live.AgentMD.Bytes))
		require.Equal(t, loopItemRef, details["failed_ref"])
	} else {
		require.Equal(t, before, live, "the agent's prior bytes were restored")
		require.Equal(t, loopItemRef, details["failed_ref"])
	}
	if code == omnpkg.CodeTargetChanged {
		require.Equal(t, "changed-target", details["target"])
	}

	// Exact list: the newer workspace and agent changes before the older skill.
	// Compare the contract's complete rows, including their names and actions.
	want := []gen.PackageItemRow{
		{Ref: "workspace:" + wsID, Kind: "workspace", KindLabel: "Workspace settings", SourceId: wsID, Name: wsName, Action: gen.PackageItemRowActionRemoved},
	}
	if !failUndo && !keptChanged {
		want = append(want, gen.PackageItemRow{Ref: "agent:" + specSourceID, Kind: "agent", KindLabel: "Agents", SourceId: specSourceID,
			Name: "writer", Action: gen.PackageItemRowActionRestore})
	}
	want = append(want, gen.PackageItemRow{Ref: "skill:B8-Notes", Kind: "skill", KindLabel: "Skills", SourceId: "B8-Notes", Name: "b8-notes", Action: gen.PackageItemRowActionRestore})
	var wire gen.PackageImportUndoneDetails
	require.NoError(t, json.Unmarshal(b8JSON(t, details), &wire))
	require.NotNil(t, wire.RemovedItems, "automatic rollback must send details.removed_items")
	require.Equal(t, want, *wire.RemovedItems, "only items actually undone, newest first")
}
