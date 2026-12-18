package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA162: New-mode choices are information, not permission to update a target.
// Both public entry points must refuse before any managed content changes.
func TestB8AgentRows_NewAddWithTargetIsNotACandidate(t *testing.T) {
	for _, entry := range []string{"replan", "apply"} {
		t.Run(entry, func(t *testing.T) {
			f := newB8GatewayFixture(t, true)
			target := b8LiveAgentID
			decisions := []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "add", TargetId: &target}}
			before := b2WriteImage(t, f.api.homePath)
			var got packageHTTP
			if entry == "replan" {
				got = b8Replan(t, f, f.first, "new", decisions)
			} else {
				got = b8Apply(t, f, f.first, "new", nil, decisions)
			}
			er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "target_not_allowed")
			require.NotNil(t, er.Details)
			require.Equal(t, "not_a_candidate", (*er.Details)["reason"])
			require.Equal(t, "agent:"+specSourceID, (*er.Details)["ref"])
			require.Equal(t, target, (*er.Details)["target_id"])
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "an informational candidate grants no write")
			state, err := f.api.packageRegistry().State(f.id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingReady, state, "refusal leaves the upload usable")
		})
	}
}

// CA161/162 and D8-7: the workspace chain must carry the revision returned by
// its earlier Replace into the team step, including an agent created by the
// landed Add path (not just existing agents handled by the agent kind).
func TestB8AgentKind_AddedAgentJoinsReplacedBundleWorkspace(t *testing.T) {
	for _, policy := range []string{"automatic", "person"} {
		t.Run(policy, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			bundleWS := createWorkspaceViaAPI(t, f.api, "Existing bundle team", "local description")
			require.NotEqual(t, f.ws, bundleWS, "control: bundle target is not the selected destination")
			require.NoError(t, workspace.WriteInstructions(f.api.homePath, bundleWS, "local instructions\n"))
			before, err := workspace.ReadState(f.api.homePath, bundleWS)
			require.NoError(t, err)
			beforeDest := b8LoadTeam(t, f.api.homePath, f.ws)
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"New imported writer"},
				b8WorkspaceElement(t, "chain-w", "Existing bundle team", []string{specSourceID}))
			b8UploadBundle(t, f, bundle)
			preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			owner := b8Row(t, preview.Items, "workspace:chain-w")
			require.Equal(t, "replace", string(owner.Action))
			require.NotNil(t, owner.TargetId)
			require.Equal(t, bundleWS, *owner.TargetId)
			agent := b8Row(t, preview.Items, "agent:"+specSourceID)
			require.Equal(t, "add", string(agent.Action))
			require.Nil(t, agent.TargetId, "the agent is genuinely new, not an existing target")

			applied := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
			require.Equal(t, http.StatusOK, applied.Code, "phase30 Replace must pass its returned revision into the team chain; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			require.Len(t, result.Created, 1)
			created := result.Created[0].NewId
			require.NotEmpty(t, created)
			require.NotEqual(t, specSourceID, created, "Add mints a local ID")
			require.ElementsMatch(t, []string{created}, b8LoadTeam(t, f.api.homePath, bundleWS))
			require.ElementsMatch(t, beforeDest, b8LoadTeam(t, f.api.homePath, f.ws), "listed agent joins only its bundle workspace")
			require.Equal(t, "imported instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))))
			after, err := workspace.ReadState(f.api.homePath, bundleWS)
			require.NoError(t, err)
			require.NotEqual(t, before.Revision, after.Revision, "control: an actual prior workspace mutation moved the chain revision")

			if policy == "person" {
				undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
				require.Equal(t, http.StatusOK, undone.Code, "person inverse; body=%s", undone.Body)
				var answer gen.PackageImportUndoResult
				require.NoError(t, json.Unmarshal(undone.Body, &answer))
				require.Empty(t, answer.KeptItems)
			} else {
				// Durable reverse intent is controlled recovery input after a
				// real Apply, not evidence of an observed crash window.
				dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
				journal, err := omnpkg.ReadJournal(dir)
				require.NoError(t, err)
				journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
				require.NoError(t, omnpkg.WriteJournal(dir, journal))
				require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
			}
			require.ElementsMatch(t, before.Workspace.CoreTeam, b8LoadTeam(t, f.api.homePath, bundleWS), "existing workspace team restored")
			require.Equal(t, "local instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, bundleWS), "AGENT.md"))))
			require.FileExists(t, filepath.Join(f.api.homePath, "workspaces", bundleWS+".json"), "replaced workspace is never removed")
			require.NoFileExists(t, filepath.Join(f.api.homePath, "entities", "agents", created+".json"), "only the added agent is removed")
		})
	}
}
