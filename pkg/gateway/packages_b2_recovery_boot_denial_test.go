package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2-S-128): "the real delegation check (agent/loop_delegation.go::
// findDelegationEdge, called through the agent loop's delegation path) denies
// agent 1 delegating to itself". The earlier test of the scenario
// (TestPackagesB2ForwardRespectsRevocation) compared bytes only and said the
// denial "needs a seam in package agent". It does not: every agent the loop
// registers owns a delegate tool whose full-policy checker is the real one
// (loop_wire.go::registerDelegationTools), and tools.DelegateTool.Execute asks
// it before anything else that needs a stored session. The tests below call
// that tool, so the denial they observe is the product's own.

// b2DelegateToSelf asks agentID's own registered delegate tool, in workspace ws,
// to run a task on agentID itself, and returns the tool's answer.
func b2DelegateToSelf(t *testing.T, rc *runContextWithOptions, ws, agentID string) *tools.ToolResult {
	t.Helper()
	require.NotNil(t, rc.agentLoop, "b2StartLoop ran before the delegate tool is asked")
	inst, ok := rc.agentLoop.GetRegistry().GetAgent(agentID)
	require.True(t, ok, "agent %s is registered in the live agent loop", agentID)
	registered, ok := inst.Tools.Get("delegate")
	require.True(t, ok, "agent %s owns the delegate tool", agentID)
	delegate, ok := registered.(*tools.DelegateTool)
	require.True(t, ok, "the registered delegate tool is the product's tools.DelegateTool")
	ctx := tools.WithTranscriptSessionID(tools.WithAgentID(tools.WithWorkspaceID(context.Background(), ws), agentID), "b2-denial-chat-"+agentID)
	ctx = tools.WithToolCallID(ctx, "b2-denial-"+agentID)
	result := delegate.Execute(ctx, map[string]any{"action": "run", "agent_id": agentID,
		"task": "Check the workspace's records.", "label": "B2 self-delegation"})
	require.NotNil(t, result, "the delegate tool always answers")
	return result
}

// b2DelegationDenial returns the structured delegation_denied payload of a
// delegate answer (contracts/asyncapi.yaml DelegationFailure: error is the fixed
// discriminator delegation_denied), or nil for any other answer.
func b2DelegationDenial(result *tools.ToolResult) map[string]any {
	var payload map[string]any
	if err := json.Unmarshal([]byte(result.ForLLM), &payload); err != nil {
		return nil // plain error text, not a policy denial
	}
	if payload["error"] != "delegation_denied" {
		return nil
	}
	return payload
}

// b2RequireSelfDelegationDenied is the B2-S-128 oracle: the real check denies the
// agent's delegation to itself on the trust-set axis, naming the target.
func b2RequireSelfDelegationDenied(t *testing.T, rc *runContextWithOptions, ws, agentID string) {
	t.Helper()
	result := b2DelegateToSelf(t, rc, ws, agentID)
	denial := b2DelegationDenial(result)
	require.NotNil(t, denial, "agent %s has no self-row, so the real delegation check must deny it; answer=%s", agentID, result.ForLLM)
	require.True(t, result.IsError, "a denial is an error answer")
	require.Equal(t, "trust_set", denial["policy"], "the missing edge is a trust-set denial")
	require.Equal(t, "delegate", denial["tool"])
	require.Equal(t, agentID, denial["target_agent_id"])
}

// b2RequireSelfDelegationAdmitted is the control of that oracle: an agent whose
// self-row is intact passes the same check, so the denial above comes from the
// missing row and not from a delegate tool that refuses everything. Whatever the
// tool answers after authorization (a worker cannot start in these fixtures
// because no session launcher is installed) is not a policy denial.
func b2RequireSelfDelegationAdmitted(t *testing.T, rc *runContextWithOptions, ws, agentID string) {
	t.Helper()
	result := b2DelegateToSelf(t, rc, ws, agentID)
	require.Nil(t, b2DelegationDenial(result), "control: agent %s kept its self-row, so the check must admit it; answer=%s", agentID, result.ForLLM)
}

// b2RevocationHome is the state of B2-S-128 up to the operator's changes: a
// committed 3-agent import whose T7 failed twice (agent 1 is a Main agent whose
// main chat P3 created and a person used), after which the operator deleted
// agent 1's self-row, added agent 1 to the self-edge exclusions and removed
// agent 2 from W's core_team. The operation record is NOT written; withRecord
// does that, because the Finish clean-up variant needs the gateway running first.
func b2RevocationHome(t *testing.T) (home string, f *b2RecoveryFixture, chatDir string) {
	t.Helper()
	id1 := b2BootAgentID(0)
	home = b2BootHome(t, func(cfg *config.Config) {
		cfg.WorkspaceSeedDefaults = &config.WorkspaceSeedDefaultsConfig{SelfEdge: config.SelfEdgeSeedDefaults{
			ExcludeAgentIDs: append(append([]string{}, config.DefaultSelfEdgeExcludeAgentIDs()...), id1),
		}}
	})
	f = b2BootSeedState(t, home, []string{"main", "worker", "worker"}, 3, 3)
	chat := b2SeedMainChat(t, home, f.ws, id1)
	chatDir = filepath.Join(home, "sessions", chat)
	f.dropSelfRow(t, 0)                          // the operator deletes agent 1's self-row
	removeTeamMember(t, home, f.ws, f.itemID(1)) // and removes agent 2 from W's core_team
	return home, f, chatDir
}

// B2-S-128: "Given a 3-agent import that passed the commit point and whose T7
// failed twice (the record stays applying on disk), then the operator deletes
// agent 1's self-row, adds agent 1 to the self-edge exclusions, and removes
// agent 2 from W's core_team; agent 1 is a Main agent whose main chat P3 created
// and a person used. / When the gateway restarts, and separately when Finish
// clean-up runs instead of a restart. / Then the record reads done (all three
// added); agent 1 has no self-row in W and the real delegation check ... denies
// agent 1 delegating to itself; agent 2 is still not on W's core_team; agent 1's
// chat is unchanged; W's workspace and delegation records are byte-identical to
// their state after the operator's changes."
//
// Both variants go through the real start-up (restart: the recovery runs inside
// loadConfigAndProvider; Finish clean-up: the gateway is already running and the
// route is called), then ask the real delegate tool.
func TestPackagesB2BootRecoveryRespectsRevocation(t *testing.T) {
	for _, how := range []string{"restart", "finish_cleanup"} {
		t.Run(how, func(t *testing.T) {
			home, f, chatDir := b2RevocationHome(t)
			id1, id2, id3 := f.itemID(0), f.itemID(1), f.itemID(2)
			wsPath := filepath.Join(home, "workspaces", f.ws+".json")
			dPath, err := workspace.DelegationStorePath(home, f.ws)
			require.NoError(t, err)
			beforeW, beforeD, beforeChat := fileBytes(t, wsPath), fileBytes(t, dPath), b2ChatImage(t, chatDir)
			var rc *runContextWithOptions
			if how == "restart" {
				f.commit(t) // T7 failed twice: the committed record is still applying on disk
				rc = b2Boot(t, home)
				b2StartLoop(t, rc)
			} else {
				rc = b2Boot(t, home) // the gateway runs; the record appears afterwards
				b2StartLoop(t, rc)
				api := b2StartAPI(t, rc)
				f.commit(t)
				answer := b2FinishCleanup(t, api, f.id)
				require.Equal(t, http.StatusOK, answer.Code, "Finish clean-up of a committed import; body=%s", answer.Body)
			}

			got := f.read(t)
			require.Equal(t, "done", got["state"], "a committed import is finished forward, never undone")
			require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, got))
			require.Equal(t, beforeW, fileBytes(t, wsPath), "the workspace record is byte-identical to the operator result")
			require.Equal(t, beforeD, fileBytes(t, dPath), "the delegation record is byte-identical to the operator result")
			b2RequireNoEdges(t, home, f.ws, id1)
			require.NotContains(t, workspaceTeam(t, home, f.ws), id2, "agent 2 is still not on the team")
			require.Equal(t, beforeChat, b2ChatImage(t, chatDir), "the chat of agent 1 is unchanged")
			b2RequireSelfDelegationDenied(t, rc, f.ws, id1)
			b2RequireSelfDelegationAdmitted(t, rc, f.ws, id3)
		})
	}
}

// Instrument control of B2-S-128 (passes on every revision, no operation record
// involved): the real delegation check, asked through the registered delegate
// tool of a real start-up, denies the agent whose self-row the operator deleted
// and admits the agent whose self-row is intact. A failure of this test is a
// harness failure, not a recovery failure.
func TestPackagesB2BootInstrumentSeesDelegationDenial(t *testing.T) {
	home, f, _ := b2RevocationHome(t)
	rc := b2Boot(t, home)
	b2StartLoop(t, rc)

	b2RequireSelfDelegationDenied(t, rc, f.ws, f.itemID(0))
	b2RequireSelfDelegationAdmitted(t, rc, f.ws, f.itemID(2))
	require.True(t, rc.cfg.SelfEdgeExcludeAgentIDSet()[f.itemID(0)], "control: the saved exclusion list reached the start-up's config")
}
