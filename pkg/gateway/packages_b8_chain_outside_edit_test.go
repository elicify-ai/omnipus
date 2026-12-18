package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA164 (c): an outside edit between the real phase30 write and real Add
// join is compared BEFORE membership, seed and publish. End-state rollback
// alone cannot prove this ordering, so the existing filesystem-edge seams
// also record the real calls. All registered kinds remain in the loop.
func TestB8WorkspaceChain_OutsideEditRefusedBeforeJoin(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	bundleWS := createWorkspaceViaAPI(t, f.api, "Outside-edit team", "local description")
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, bundleWS, "owned before\n"))
	beforeTeam := b8LoadTeam(t, f.api.homePath, bundleWS)
	beforeIDs := b8ChainCatalogIDs(t, f.api.homePath)
	beforeDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	beforeEdges, valid := workspace.LoadDelegation(f.api.homePath, bundleWS)
	require.True(t, valid)
	memberships, seeds, publications := 0, 0, 0
	var pendingID string
	packageT5.AfterMembershipWrite = func(wsID, _ string) {
		require.Equal(t, bundleWS, wsID)
		memberships++
	}
	packageT5.SaveDelegation = func(home, wsID string, edges []workspace.DelegationEdge) error {
		require.Equal(t, f.api.homePath, home)
		require.Equal(t, bundleWS, wsID)
		seeds++
		return workspace.SaveDelegation(home, wsID, edges)
	}
	packageT5.PublishRename = func(from, to string) error {
		publications++
		require.Equal(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".pending"), from)
		require.Equal(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".json"), to)
		// This is a BEFORE hook, not a replacement for PublishPending's
		// rename. Returning nil leaves the real rename entirely in place.
		return nil
	}
	fault := newGWLoopKind(omnpkg.PhaseWorkspace)
	fault.info.Order = omnpkg.OrderWorkspace + 1
	observed := 0
	fault.at = func(it *omnpkg.JournalItem) {
		observed++
		require.Equal(t, loopItemRef, it.Ref)
		require.Equal(t, omnpkg.ItemStateApplying, it.State)
		require.Equal(t, "imported instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))), "control: real phase30 already wrote")
		require.Equal(t, 0, memberships, "control: interposition is before the join")
		require.Equal(t, 0, seeds)
		require.Equal(t, 0, publications)
		journal, readErr := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
		require.NoError(t, readErr)
		require.Len(t, journal.AgentIDs, 1)
		pendingID = journal.AgentIDs[0]
		require.Equal(t, specSourceID, journal.AgentSources[pendingID])
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".pending"), "real pending agent exists at the boundary")
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".json"))
		require.NoError(t, workspace.WriteInstructions(f.api.homePath, bundleWS, "outside edit after phase30\n"))
	}
	packageT5.Kinds = append(append([]omnpkg.ItemKind{}, omnpkg.Kinds()...), fault)
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"New writer"},
		b8WorkspaceElement(t, "outside-chain-w", "Outside-edit team", []string{specSourceID}),
		b8BundleElement{Element: omnpkg.ManifestElement{Type: loopKindType, SourceID: "writing", Name: "writing"}, Files: map[string][]byte{"widgets/writing/WIDGET.md": []byte("control edge\n")}}))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "replace", string(b8Row(t, preview.Items, "workspace:outside-chain-w").Action))
	require.Equal(t, "add", string(b8Row(t, preview.Items, "agent:"+specSourceID).Action))
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	er := requirePackageStatus(t, got, http.StatusConflict, "target_changed")
	require.NotNil(t, er.Details)
	// PackageImportUndoneDetails.reason names the rollback cause category,
	// not the membership helper's internal team_changed subreason.
	require.Equal(t, "target_changed", (*er.Details)["reason"])
	require.Equal(t, 1, observed, "the outside write must actually be injected")
	require.Equal(t, 0, memberships, "revision mismatch is refused before membership, not merely rolled back later")
	require.Equal(t, 0, seeds, "no self-row seed before refusing the outside revision")
	require.Equal(t, 0, publications, "a stale chain never publishes the pending agent")
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, bundleWS))
	require.Equal(t, "owned before\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))), "automatic inverse restores its owned before-image over the outside edit")
	afterEdges, valid := workspace.LoadDelegation(f.api.homePath, bundleWS)
	require.True(t, valid)
	require.Equal(t, beforeEdges, afterEdges)
	require.ElementsMatch(t, beforeIDs, b8ChainCatalogIDs(t, f.api.homePath))
	require.NotEmpty(t, pendingID)
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".pending"))
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), pendingID+".json"))
	require.NoDirExists(t, filepath.Join(f.api.homePath, "agents", pendingID))
	afterDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.Equal(t, beforeDest, afterDest)
}
