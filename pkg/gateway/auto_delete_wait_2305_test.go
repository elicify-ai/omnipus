package gateway

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// FR-001: an Ask tool on this list is never cleared by Auto. Hold the real
// card open, then inspect the same persisted victim after each answer.
func TestAutoDeleteAgentAndWorkspaceWaitForYes2305(t *testing.T) {
	for _, toolName := range []string{"delete_agent", "delete_workspace"} {
		t.Run(toolName, func(t *testing.T) {
			for _, decision := range []struct {
				name   string
				action ApprovalAction
			}{
				{"no", ApprovalActionDeny},
				{"yes", ApprovalActionApprove},
			} {
				t.Run(decision.name, func(t *testing.T) {
					requireAutoDeleteAfterAnswer2305(t, toolName, decision.action)
				})
			}
		})
	}
}

func requireAutoDeleteAfterAnswer2305(t *testing.T, toolName string, decision ApprovalAction) {
	t.Helper()
	const victim = "qa-2305-delete-victim"
	const completed = "Deletion probe finished."
	provider := testutil.NewScenario()
	api, reg, tab, msgBus, chat := train1WorkspacePolicyHarness(t, provider, func(cfg *config.Config) {
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.GodMode = false
		cfg.Sandbox.ToolPolicies[toolName] = string(config.ToolPolicyAsk)
		offerToolLevels(cfg, toolName)
		for i := range cfg.Agents.List {
			if a := &cfg.Agents.List[i]; a.ID == "omnipus" {
				// Use the operator-configurable Ask posture in this fixture;
				// the fresh-install Deny control is unchanged.
				a.Tools.Builtin.Policies[toolName] = config.ToolPolicyAsk
			}
		}
	})
	policy, registered := api.agentLoop.ResolveRegisteredToolPolicy("omnipus", toolName)
	require.True(t, registered, "fixture: use the real registered system tool")
	require.Equal(t, "ask", policy)
	require.True(t, api.agentLoop.GetConfig().Sandbox.AutoApprove)

	read, missing := seedAutoDeleteVictim2305(t, api.homePath, toolName, victim)
	before, err := read()
	require.NoError(t, err, "the scoped test victim exists on disk before the request")
	require.NotEmpty(t, before)
	args, err := json.Marshal(map[string]any{"id": victim, "revision": before, "confirm": true})
	require.NoError(t, err)
	search, err := json.Marshal(map[string][]string{"names": {toolName}})
	require.NoError(t, err)
	provider.WithToolCall("ToolSearch", string(search)).WithToolCall(toolName, string(args)).WithText(completed)
	ctx := train1StartMainTurn(t, api, msgBus, chat, "Delete the fixture record.")

	frame := placementFrame(t, tab, "tool_approval_required")
	require.Equal(t, toolName, frame["tool_name"])
	pending := reg.pendingApprovals()
	require.Len(t, pending, 1, "Auto must leave this card open for the person")
	entry := pending[0]
	t.Cleanup(func() { reg.resolve(entry.ApprovalID, ApprovalActionCancel, false) })
	require.Equal(t, entry.ApprovalID, frame["approval_id"])
	require.Equal(t, toolName+"-0", entry.ToolCallID)
	require.Equal(t, victim, entry.Args["id"])
	require.Equal(t, before, entry.Args["revision"])
	stillPresent, err := read()
	require.NoError(t, err, "the victim must still be readable while the card is open")
	require.Equal(t, before, stillPresent, "the pending call must not change the stored record")

	ok, gone := reg.resolveBy(entry.ApprovalID, decision, false, "tab")
	require.True(t, ok, "the person's answer must settle the held card")
	require.False(t, gone)
	select {
	case reply := <-msgBus.OutboundChan():
		require.Equal(t, chat, reply.SessionID)
		require.Equal(t, completed, reply.Content, "the turn reached its final model response after the answer")
	case <-ctx.Done():
		t.Fatal("the delete turn did not settle after the card was answered")
	}
	require.Empty(t, reg.pendingApprovals())
	after, err := read()
	if decision == ApprovalActionApprove {
		require.ErrorIs(t, err, missing, "Yes must remove the actual stored victim")
	} else {
		require.NoError(t, err, "No must leave the victim readable")
		require.Equal(t, before, after, "No must preserve the same stored revision")
	}
}

func seedAutoDeleteVictim2305(t *testing.T, home, toolName, id string) (func() (string, error), error) {
	t.Helper()
	if toolName == "delete_agent" {
		store := agentstore.New(home)
		require.NoError(t, store.Create(id, &config.AgentConfig{ID: id, Name: id, Type: config.AgentTypeCustom}))
		return func() (string, error) {
			state, err := store.ReadState(id)
			if err != nil {
				return "", err
			}
			return state.Revision, nil
		}, entity.ErrNotFound
	}
	require.Equal(t, "delete_workspace", toolName)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: id, Name: id, Status: "active"}))
	return func() (string, error) {
		state, err := workspace.ReadState(home, id)
		return state.Revision, err
	}, os.ErrNotExist
}
