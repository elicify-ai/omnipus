package gateway

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func b8WorkspaceRevision(t *testing.T, home, id string) string {
	t.Helper()
	unlock := workspace.LockID(id)
	defer unlock()
	state, err := workspace.ReadStateLocked(home, id)
	require.NoError(t, err)
	instructions, err := workspace.ReadInstructionsForManagement(home, id)
	require.NoError(t, err)
	return workspace.CombinedRevision(state.Revision, workspace.RevisionForInstructions(instructions))
}

// B8T-27 / W9 / D8-7: the real chain-aware join and self-edge writer must
// use the previous RETURNED combined revision. CA168 keeps WorkspaceAccess's
// obsolete JoinWorkspaceTeam stub not_built: call the chained gateway core.
func TestB8Chain_JoinUsesReturnedCombinedRevision(t *testing.T) {
	for _, point := range []string{"unchanged", "before_first_join", "between_joins"} {
		t.Run(point, func(t *testing.T) {
			api := packageAPI(t)
			const ws = "b8-chain-studio"
			const first = "84848484-8484-4484-8484-848484848484"
			const second = "85858585-8585-4585-8585-858585858585"
			seedListedAgent(t, api, config.AgentConfig{ID: first, Name: "B8 chain one", Type: config.AgentTypeCustom})
			seedListedAgent(t, api, config.AgentConfig{ID: second, Name: "B8 chain two", Type: config.AgentTypeCustom})
			require.NoError(t, workspace.SaveRecord(api.homePath, workspace.Workspace{ID: ws, Name: "Studio", Status: "active", CoreTeam: []string{}}))
			require.NoError(t, workspace.WriteInstructions(api.homePath, ws, "initial instructions\n"))
			previous := b8WorkspaceRevision(t, api.homePath, ws)
			access, ok := api.newPackageHost("alice", &omnpkg.RunContext{}).Workspaces().(*packageWorkspaceAccess)
			require.True(t, ok, "fixture: the concrete gateway workspace access exposes the real chained join")
			for i, id := range []string{first, second} {
				outside := (point == "before_first_join" && i == 0) || (point == "between_joins" && i == 1)
				if outside {
					unlock := workspace.LockID(ws)
					err := workspace.WriteInstructions(api.homePath, ws, "outside instructions only\n")
					unlock()
					require.NoError(t, err)
					require.NotEqual(t, previous, b8WorkspaceRevision(t, api.homePath, ws), "instrument: instructions-only edit changes combined authority")
				}
				before := b2WriteImage(t, api.homePath)
				added, revision, err := access.joinTeamChained(ws, id, previous)
				// Adapt the chained core's real added/revision receipt to the old
				// assertion carrier; no reread supplies authority for the next join.
				out := omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone, Revision: revision}
				if added {
					out.Persistence = omnpkg.PersistenceDone
				}
				if outside {
					var refused *omnpkg.PackageError
					require.ErrorAs(t, err, &refused)
					require.Equal(t, omnpkg.CodeTargetChanged, refused.Code)
					require.Contains(t, err.Error(), "target_changed")
					require.Equal(t, omnpkg.PersistenceNone, out.Persistence)
					require.Empty(t, out.Revision)
					require.Equal(t, before, b2WriteImage(t, api.homePath), "refused join changes neither team nor self-edge nor instructions")
					require.Equal(t, "outside instructions only\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(api.homePath, ws), "AGENT.md"))))
					return
				}
				require.NoError(t, err)
				require.Equal(t, omnpkg.PersistenceDone, out.Persistence)
				require.NotEqual(t, previous, out.Revision, "real join must advance the chain")
				require.Equal(t, b8WorkspaceRevision(t, api.homePath, ws), out.Revision, "operation returns its combined revision")
				state, err := workspace.ReadState(api.homePath, ws)
				require.NoError(t, err)
				require.Equal(t, []string{first, second}[:i+1], state.Workspace.CoreTeam)
				var self []workspace.DelegationEdge
				for _, edge := range state.Delegation {
					if edge.FromAgent == id && edge.ToAgent == id {
						self = append(self, edge)
					}
				}
				require.Len(t, self, 1, "one real self-row for the newly joined agent")
				previous = out.Revision // Never refresh expected authority from a later read.
			}
		})
	}
}
