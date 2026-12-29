package agent

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// h3bRecordingApprover records each request before answering it.
type h3bRecordingApprover struct {
	mu   sync.Mutex
	reqs []PolicyApprovalReq
}

func (a *h3bRecordingApprover) RequestApproval(_ context.Context, req PolicyApprovalReq) (bool, string, bool) {
	a.mu.Lock()
	a.reqs = append(a.reqs, req)
	a.mu.Unlock()
	return true, "", false
}

func (a *h3bRecordingApprover) recorded() []PolicyApprovalReq {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]PolicyApprovalReq(nil), a.reqs...)
}

// A plan member asks in the chat where the plan was created and started.
func TestPlanMemberFromChat_AsksInChatOrigin_H3b_2181(t *testing.T) {
	scenario := testutil.NewScenario().
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("finished the work")
	for i := 0; i < 24; i++ {
		scenario = scenario.WithText("nothing further to add")
	}
	f := newChatOrigin2181Loop(t, scenario)
	// Start the plan engine so it can dispatch the member task.
	pe := NewPlanEngine(f.al, f.plans, f.al.taskStore, GetTaskExecutor(f.al))
	f.al.SetPlanEngine(pe)
	require.NoError(t, pe.Start(context.Background()))
	t.Cleanup(pe.Stop)
	xSession := newTestSteeringSession(t, f.al, co2181Workspace)

	// The person's web chat is the plan's chat origin: the same tool
	// context the web chat handler builds for the agent's tool calls.
	ctx := tools.WithToolContext(context.Background(), "webchat", co2181WebChatID)
	ctx = tools.WithTranscriptSessionID(ctx, xSession)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithWorkspaceID(ctx, co2181Workspace)
	ctx = tools.WithToolCallID(ctx, "h3b-2181")

	// The approver that would be the gateway registry, and the ask-policy
	// bash stub under the shipped ceiling with bash→ask (the fixture shape).
	appr := &h3bRecordingApprover{}
	f.al.SetToolApprover(appr)
	stub := &att2181AskBashStub{}
	f.al.RegisterTool(stub)
	for _, agentID := range f.al.GetRegistry().ListAgentIDs() {
		inst, ok := f.al.GetRegistry().GetAgent(agentID)
		if !ok {
			continue
		}
		global := map[string]config.ToolPolicy{}
		for name, policy := range config.DefaultConfig().Sandbox.ToolPolicies {
			global[name] = config.ToolPolicy(policy)
		}
		global[att2181AskTool] = config.ToolPolicyAsk
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{
			GlobalPolicies: global,
			Policies:       map[string]config.ToolPolicy{},
		})
	}

	// Create the plan in the chat.
	res := co2181Tool(t, f, "create_plan").Execute(ctx, co2181PlanArgs(testDefaultAgentID, "H-3b 2181 plan"))
	require.NotNil(t, res)
	require.False(t, res.IsError, "create_plan refused: %s", res.ForLLM)
	p := co2181FindPlanByTitle(t, f, "H-3b 2181 plan")

	// SETUP 2: the member task attached to the plan at creation.
	args := co2181TaskArgs(testDefaultAgentID, "H-3b 2181 member")
	args["plan_id"] = p.ID
	args["ask_before_approval_steps"] = true
	args["prompt"] = "run the ask-policy tool"
	res2 := co2181Tool(t, f, "create_task").Execute(ctx, args)
	require.NotNil(t, res2)
	require.False(t, res2.IsError, "create_task refused: %s", res2.ForLLM)
	tk := co2181FindTaskByTitle(t, f, "H-3b 2181 member")
	require.Equal(t, p.ID, tk.PlanID, "the member did not attach to the plan")

	// Start the plan through its tool.
	res3 := co2181Tool(t, f, "execute_plan").Execute(ctx, map[string]any{"plan_id": p.ID})
	require.NotNil(t, res3)
	require.False(t, res3.IsError, "execute_plan refused: %s", res3.ForLLM)

	// Wait for an approval, a refusal, or a finished member.
	require.Eventually(t, func() bool {
		if len(appr.recorded()) > 0 {
			return true
		}
		if got, err := f.tasks.Get(tk.ID); err == nil && task.IsTerminal(got.Status) {
			return true
		}
		if reqs := scenario.AllRequests(); len(reqs) > 0 {
			for _, msg := range reqs[len(reqs)-1] {
				if msg.Role == "tool" && strings.Contains(msg.Content, "permission_denied") {
					return true
				}
			}
		}
		return false
	}, 45*time.Second, 25*time.Millisecond,
		"the plan member never raised an approval, never received its refusal payload, and never finished")

	reqs := appr.recorded()
	require.Len(t, reqs, 1, "the member must ask exactly once")
	member, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, member.SessionID, "the member must have its own run chat")
	require.Equal(t, member.SessionID, reqs[0].SessionID, "the request belongs to the member run")
	require.Equal(t, xSession, shownApprovalChat(t, f.al, reqs[0].SessionID),
		"the card is shown in the plan's chat")
	require.Equal(t, att2181AskTool, reqs[0].ToolName, "the request names the member's tool")
	require.Equal(t, att2181AskCommand, reqs[0].Args["command"], "the request names the member's command")

	// The member is not a scheduled run.
	runs, err := GetTaskStore(f.al).ListRuns(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, runs, "the plan member opened no run at all")
	for _, r := range runs {
		require.NotEqual(t, task.RunKindScheduled, r.Kind,
			"a member started from a chat must not have a scheduled run kind; got %q",
			string(r.Kind))
	}
}

// shownApprovalChat reads the same placement decision the server uses.
func shownApprovalChat(t *testing.T, al *AgentLoop, sessionID string) string {
	t.Helper()
	return al.AskApprovalSessionFor(sessionID)
}
