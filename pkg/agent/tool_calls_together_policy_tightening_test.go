package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

type tighteningTestApprover func(PolicyApprovalReq) (bool, string, bool)

func (a tighteningTestApprover) RequestApproval(_ context.Context, req PolicyApprovalReq) (bool, string, bool) {
	return a(req)
}

// The #2486 admission and approval-barrier rules apply to the live policy at
// dispatch, not just to the initial snapshot. Both bodies are inert probes;
// the phase boundary below makes the change deterministic without a new seam.
func TestToolCallsTogether_PolicyTightensBeforeStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		approve  bool
		wantFlow agentLoopRunTurnToolsExecuteFlow
		wantRuns int
	}{
		{"approve", true, agentLoopRunTurnToolsExecuteNext, 1},
		{"decline", false, agentLoopRunTurnToolsExecuteContinue, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			al, _ := togetherHomeLoop(t, testutil.NewScenario().WithText("unused"))
			first := newTogetherAskProbe("prefix_probe", "prefix settled")
			second := newTogetherAskProbe("tightening_probe", "second completed")
			al.RegisterTool(first)
			al.RegisterTool(second)
			togetherSetPolicies(t, al, map[string]config.ToolPolicy{
				first.Name(): config.ToolPolicyAllow, second.Name(): config.ToolPolicyAllow,
			})
			inst, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok, "fixture agent must be registered")

			calls := []providers.ToolCall{
				{ID: "prefix", Name: first.Name(), Arguments: map[string]any{}},
				{ID: "tightened", Name: second.Name(), Arguments: map[string]any{}},
			}
			ctx := context.Background()
			opts := processOptions{SessionKey: "agent:mia:webchat:policy-tightening", NoHistory: true}
			state := newTurnState(inst, opts, al.newTurnEventScope(inst.ID, opts.SessionKey))
			rt := &agentLoopRunTurn{al: al, ts: state, turnCtx: ctx}
			ri := &agentLoopRunTurnIteration{rf: &agentLoopRunTurnFallbacks{rt: rt}, cfg: al.GetConfig()}
			rq := &agentLoopRunTurnRequest{ri: ri,
				filterTimePolicyMap: map[string]string{first.Name(): "allow", second.Name(): "allow"},
				offeredTools:        offeredToolSet{first.Name(): {}, second.Name(): {}},
			}
			rx := &agentLoopRunTurnTools{ctx: ctx, rr: &agentLoopRunTurnResponse{rq: rq, normalizedToolCalls: calls}}
			prefix := &agentLoopRunTurnToolsExecute{rx: rx}
			require.Equal(t, agentLoopRunTurnToolsExecuteNext, prefix.admitToolCall(0, calls[0]))
			require.Equal(t, agentLoopRunTurnToolsExecuteNext, prefix.guardAndDispatch(calls[0]))
			require.Equal(t, 1, first.count(), "the prefix body entered but its result has not settled")
			require.Empty(t, ri.messages, "the prefix must still need settlement")

			later := &agentLoopRunTurnToolsExecute{rx: rx, replyIndex: 1, settleEarlierCalls: func() agentLoopRunTurnToolsExecuteFlow {
				return prefix.saveToolOutcome(calls[0])
			}}
			requests := 0
			al.SetToolApprover(tighteningTestApprover(func(req PolicyApprovalReq) (bool, string, bool) {
				requests++
				require.Equal(t, second.Name(), req.ToolName)
				require.Equal(t, calls[1].ID, req.ToolCallID)
				require.Len(t, ri.messages, 1, "the prefix settles before the card opens")
				require.Equal(t, calls[0].ID, ri.messages[0].ToolCallID)
				require.Zero(t, second.count(), "the second body has not entered before a decision")
				if tc.approve {
					return true, "", false
				}
				return false, "user", false
			}))

			require.Equal(t, agentLoopRunTurnToolsExecuteNext, later.admitToolCall(1, calls[1]))
			require.Equal(t, "allow", later.toctouPolicy, "fixture must tighten after initial admission")
			require.Zero(t, requests, "the initial Allow must not request approval")
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
				first.Name(): config.ToolPolicyAllow, second.Name(): config.ToolPolicyAsk,
			}})

			require.Equal(t, tc.wantFlow, later.guardAndDispatch(calls[1]), "dispatch outcome after the answer")
			require.Equal(t, 1, requests, "exactly one approval for the tightened call")
			require.Equal(t, tc.wantRuns, second.count(), "only the approved probe may enter")
			if tc.approve {
				require.Equal(t, agentLoopRunTurnToolsExecuteNext, later.saveToolOutcome(calls[1]))
			} else {
				require.Nil(t, later.started, "the declined probe must not reserve a start")
			}
			require.Len(t, ri.messages, 2)
			require.Equal(t, calls[1].ID, ri.messages[1].ToolCallID)
			if tc.approve {
				require.Equal(t, "second completed", ri.messages[1].Content)
			} else {
				require.Contains(t, ri.messages[1].Content, "permission_denied")
			}
		})
	}
}
