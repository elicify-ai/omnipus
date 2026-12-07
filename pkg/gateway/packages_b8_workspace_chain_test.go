package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA163 Q1 and CA164 (a)/(d): each real added-agent join must consume the
// previous link and hand its own revision to the next join and phase60.
// WAITING until both the loop propagation and chained membership core land.
func TestB8WorkspaceChain_NewWorkspaceListedAddedAgents(t *testing.T) {
	for _, count := range []int{1, 2} {
		name := "one_added"
		if count == 2 {
			name = "two_added"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			beforeDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
			require.NoError(t, err)
			ids := []string{specSourceID, b8SecondSource}[:count]
			names := []string{"New writer", "New reviewer"}[:count]
			b8UploadBundle(t, f, b8ExtendedBundle(t, ids, names,
				b8WorkspaceElement(t, "new-chain-w", "New bundled team", ids)))
			preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
			require.Equal(t, "add", string(b8Row(t, preview.Items, "workspace:new-chain-w").Action))
			for _, source := range ids {
				require.Equal(t, "add", string(b8Row(t, preview.Items, "agent:"+source).Action))
			}
			applied := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
			require.Equal(t, http.StatusOK, applied.Code, "Add workspace must carry every join revision into phase60; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			owner := b8Row(t, result.Items, "workspace:new-chain-w")
			require.NotNil(t, owner.NewId)
			bundleWS := *owner.NewId
			require.NotEmpty(t, bundleWS)
			require.NotEqual(t, "new-chain-w", bundleWS)
			require.NotEqual(t, f.ws, bundleWS)
			wantNames := make(map[string]string, count)
			for i, source := range ids {
				wantNames[source] = names[i]
			}
			created := b8ChainCreatedIDs(t, f, result, wantNames, bundleWS)
			wantTeam := make([]string, 0, count)
			for _, source := range ids {
				wantTeam = append(wantTeam, created[source])
			}
			require.ElementsMatch(t, wantTeam, b8LoadTeam(t, f.api.homePath, bundleWS), "exact minted team, never source IDs")
			require.Equal(t, "imported instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))))
			b8AssertWorkspaceChainComplete(t, f, "workspace:new-chain-w", bundleWS)
			afterDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
			require.NoError(t, err)
			require.Equal(t, beforeDest, afterDest, "a listed agent never joins or rewrites the selected destination")
		})
	}
}

// CA164 (b): the Add join and the existing-agent mapping share one real
// workspace; the person inverse restores the team from before either write.
func TestB8WorkspaceChain_ReplacedWorkspaceMixedAgentActions(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	bundleWS := createWorkspaceViaAPI(t, f.api, "Mixed bundle team", "local description")
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, bundleWS, "local instructions\n"))
	seedListedAgent(t, f.api, config.AgentConfig{ID: b8SecondLive, Name: "Unrelated local agent", Type: config.AgentTypeCustom})
	addTeamMember(t, f.api.homePath, bundleWS, b8SecondLive)
	beforeTeam := b8LoadTeam(t, f.api.homePath, bundleWS)
	require.ElementsMatch(t, []string{b8SecondLive}, beforeTeam, "nonempty inverse control")
	beforeDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID, b8SecondSource}, []string{"Writer", "New reviewer"},
		b8WorkspaceElement(t, "mixed-chain-w", "Mixed bundle team", []string{specSourceID, b8SecondSource})))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	owner := b8Row(t, preview.Items, "workspace:mixed-chain-w")
	require.Equal(t, "replace", string(owner.Action))
	require.NotNil(t, owner.TargetId)
	require.Equal(t, bundleWS, *owner.TargetId)
	writer := b8Row(t, preview.Items, "agent:"+specSourceID)
	require.Equal(t, "replace", string(writer.Action))
	require.NotNil(t, writer.TargetId)
	require.Equal(t, b8LiveAgentID, *writer.TargetId)
	require.Equal(t, "add", string(b8Row(t, preview.Items, "agent:"+b8SecondSource).Action))
	applied := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, applied.Code, "mixed added/existing team completes its chain; body=%s", applied.Body)
	result := decodeApplyResult(t, applied)
	created := b8ChainCreatedIDs(t, f, result, map[string]string{b8SecondSource: "New reviewer"}, bundleWS)[b8SecondSource]
	require.ElementsMatch(t, []string{b8SecondLive, b8LiveAgentID, created}, b8LoadTeam(t, f.api.homePath, bundleWS))
	b8AssertWorkspaceChainComplete(t, f, "workspace:mixed-chain-w", bundleWS)
	afterDest, err := workspace.ReadImportState(f.api.homePath, f.ws)
	require.NoError(t, err)
	require.Equal(t, beforeDest, afterDest, "neither listed agent joins the selected destination")
	b8ChainPersonUndo(t, f)
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, bundleWS), "restore the complete old team")
	require.Equal(t, "local instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), b8LiveAgentID+".json"), "Replace keeps the existing agent")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), b8SecondLive+".json"), "unrelated owner survives")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), created+".json"), "only the added agent is removed")
}

// CA163 Q2/CA164 (f): no bundled workspace NAMES Writer, but the selected
// destination is itself replaced by this import. The agent-kind phase40
// join must compare and record a link in exactly that workspace's chain.
func TestB8WorkspaceChain_AgentKindDestinationIsReplacedWorkspace(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, "destination before\n"))
	seedListedAgent(t, f.api, config.AgentConfig{ID: b8SecondLive, Name: "Unrelated local member", Type: config.AgentTypeCustom})
	addTeamMember(t, f.api.homePath, f.ws, b8SecondLive)
	beforeTeam := b8LoadTeam(t, f.api.homePath, f.ws)
	require.ElementsMatch(t, []string{b8SecondLive}, beforeTeam)
	b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "dest-chain-w", "B8 destination", []string{})))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	owner := b8Row(t, preview.Items, "workspace:dest-chain-w")
	require.Equal(t, "replace", string(owner.Action))
	require.NotNil(t, owner.TargetId)
	require.Equal(t, f.ws, *owner.TargetId)
	require.NotNil(t, preview.NeedsTargetWorkspace)
	require.True(t, *preview.NeedsTargetWorkspace, "unlisted Writer still uses the selected destination")
	writer := b8Row(t, preview.Items, "agent:"+specSourceID)
	require.Equal(t, "replace", string(writer.Action))
	require.NotNil(t, writer.TargetId)
	require.Equal(t, b8LiveAgentID, *writer.TargetId)
	applied := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, applied.Code, "agent-kind join advances the import-written destination chain; body=%s", applied.Body)
	require.Empty(t, decodeApplyResult(t, applied).Created, "existing agent stays on the registered-kind path")
	require.ElementsMatch(t, []string{b8SecondLive, b8LiveAgentID}, b8LoadTeam(t, f.api.homePath, f.ws))
	b8R9AssertUnchangedDestinationChainComplete(t, f, "workspace:dest-chain-w")
	b8ChainPersonUndo(t, f)
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws), "person inverse restores the complete prior team")
	require.Equal(t, "destination before\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), b8LiveAgentID+".json"))
}

// CA164 (e), unchanged-path control: a destination absent from the bundle
// needs no import chain. A pre-fix success here is not historical RED.
func TestB8WorkspaceChain_OrdinaryDestinationUnchanged(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, "ordinary destination\n"))
	beforeTeam := b8LoadTeam(t, f.api.homePath, f.ws)
	preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
	applied := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, applied.Code, "ordinary unversioned destination path; body=%s", applied.Body)
	created := b8ChainCreatedIDs(t, f, decodeApplyResult(t, applied), map[string]string{specSourceID: "Writer"}, f.ws)[specSourceID]
	require.ElementsMatch(t, append(append([]string{}, beforeTeam...), created), b8LoadTeam(t, f.api.homePath, f.ws))
	require.Equal(t, "ordinary destination\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	b8ChainPersonUndo(t, f)
	require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, f.ws))
	require.Equal(t, "ordinary destination\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "AGENT.md"))))
	require.FileExists(t, filepath.Join(f.api.homePath, "workspaces", f.ws+".json"), "existing destination is never deleted")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), created+".json"))
}
