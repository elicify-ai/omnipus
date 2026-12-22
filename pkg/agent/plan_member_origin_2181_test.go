package agent

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// Epic #2181 fix round 2, RED test for hands-on row H-3b (B4 b) — spec
// docs/internal/specs/delegation-control-2181-spec.md §16 H-3b ("In a web
// chat, ask the agent to make and start a plan whose helper needs `bash`
// under Ask" → "Approval shows in that chat"), §4 US-4 row P2 ("plan,
// InitiatedBy agent (execute_plan), person-chat origin → approval in the
// origin chat"), FR-020 (the origin is carried at creation). CA rulings
// 06:27Z/07:15Z 17 Dec: a plan member carries the plan's origin and starter
// (origin copied forward at creation; InitiatedBy nil = a person), and a
// member dispatched from a chat-originated agent-started plan is case (b)
// attended — its run is NEVER opened as a "scheduled" run.
//
// PLAN (elicify-test-writing step 1)
//   - Behaviour under test: the REAL plan start — the agent's execute_plan
//     tool (the plan engine start), never a direct TaskExecutor call — with
//     the member task attached at creation, whose run calls an ask-policy
//     bash tool.
//   - Specification source: the rows above. Never the code's current output.
//   - Unit boundary: real loop, real plan engine, real task executor and
//     launcher, real stores; the model is scripted and the approver is a
//     recording stand-in for the gateway registry (the same stand-in every
//     approval test in this package uses).
//   - Expected values: ONE approval whose SessionID is the plan's chat
//     origin session (P2), and no member run with run kind "scheduled"
//     (CA ruling; live today the member runs are labelled "Scheduled" and
//     the ask is refused).
//   - Red reason quoted live today: "auto-denied: ask-policy tool not
//     allowed in a task or plan run" (three member runs, hands-on 4.2).
//   - Mutations (deferred to CHECK per RED scope): dropping the origin
//     copy at member creation; stamping member runs scheduled.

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

// h3bRecordingApprover records every approval request the loop raises.
// Approving keeps the post-fix path short; the red path never reaches it.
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

// TestPlanMemberFromChat_AsksInChatOrigin_H3b_2181 — spec §16 H-3b / §4 P2.
func TestPlanMemberFromChat_AsksInChatOrigin_H3b_2181(t *testing.T) {
	scenario := testutil.NewScenario().
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("the ask-policy tool was refused; finishing without it")
	for i := 0; i < 24; i++ {
		scenario = scenario.WithText("nothing further to add")
	}
	f := newChatOrigin2181Loop(t, scenario)
	// The component production starts on this path: the plan engine. The
	// chat-origin fixture ships without one (no boot wiring in
	// newChatOrigin2181Loop), so an execute_plan approval would sit
	// undispatched for ever — the real gateway wires the engine at boot
	// (goal_reminder_r6_independent_work_test.go::grStartRelatedPlan is the
	// same wiring shape). Without it the member never runs at all.
	pe := NewPlanEngine(f.al, f.plans, f.al.taskStore, GetTaskExecutor(f.al))
	f.al.SetPlanEngine(pe)
	// And started, exactly as gateway boot starts it
	// (gateway_boot.go::planEngine.Start(context.Background())) — without
	// Start the promotion tick loop never runs and an approved plan's
	// members sit undispatched (the goal_reminder rows only wake the engine
	// through real turns' events; this row's start is the tool call itself).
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

	// SETUP 1: the agent creates the plan from the person's chat (row 13.1's
	// proven shape — the origin is carried at creation).
	res := co2181Tool(t, f, "create_plan").Execute(ctx, co2181PlanArgs(testDefaultAgentID, "H-3b 2181 plan"))
	require.NotNil(t, res)
	require.False(t, res.IsError, "SETUP: create_plan refused: %s", res.ForLLM)
	p := co2181FindPlanByTitle(t, f, "H-3b 2181 plan")

	// SETUP 2: the member task attached to the plan at creation.
	args := co2181TaskArgs(testDefaultAgentID, "H-3b 2181 member")
	args["plan_id"] = p.ID
	args["prompt"] = "run the ask-policy tool"
	res2 := co2181Tool(t, f, "create_task").Execute(ctx, args)
	require.NotNil(t, res2)
	require.False(t, res2.IsError, "SETUP: create_task refused: %s", res2.ForLLM)
	tk := co2181FindTaskByTitle(t, f, "H-3b 2181 member")
	require.Equal(t, p.ID, tk.PlanID, "SETUP: the member did not attach to the plan")

	// THE REAL START: execute_plan — the plan engine start, never a direct
	// TaskExecutor call (CA, fix-round-2 brief).
	res3 := co2181Tool(t, f, "execute_plan").Execute(ctx, map[string]any{"plan_id": p.ID})
	require.NotNil(t, res3)
	require.False(t, res3.IsError, "SETUP: execute_plan refused: %s", res3.ForLLM)

	// Settle: the row's decisive observable — the approval raised, the
	// member's refusal reaching its model (the tool-role permission_denied
	// payload, live today), or the member's run ending. The member is NOT
	// required to go terminal: the release/failure shape leaves an
	// unattended-refused member in_progress (goal loop drops the outcome).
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

	if got, err := f.tasks.Get(tk.ID); err == nil {
		t.Logf("H3b member end state: status=%q", string(got.Status))
	}

	// ORACLE 1 (spec §16 H-3b, §4 P2): exactly ONE approval, raised for the
	// plan's chat origin. Live today the ask is auto-denied instead:
	// "auto-denied: ask-policy tool not allowed in a task or plan run".
	reqs := appr.recorded()
	require.Len(t, reqs, 1,
		"spec §16 H-3b (P2): the member's ask-policy bash call must raise exactly ONE approval "+
			"for the plan's chat origin %q; got %d — live today the run is treated as unattended and "+
			"the call is refused with \"auto-denied: ask-policy tool not allowed in a task or plan run\"",
		xSession, len(reqs))
	require.Equal(t, xSession, reqs[0].SessionID,
		"the approval must target the plan's chat origin session %q (AS-3: the approval request "+
			"appears in that person chat); got %q", xSession, reqs[0].SessionID)
	// STRENGTHENED (Grok CHECK round, lead 09:33Z): the ONE approval must be
	// FOR the member helper's ask-policy bash call with the exact command the
	// test scripts — as production stores them (PolicyApprovalReq.ToolName and
	// .Args) — so a decoy approval for the chat origin cannot pass while the
	// bash ask itself stays auto-denied.
	require.Equal(t, att2181AskTool, reqs[0].ToolName,
		"the ONE approval must be raised FOR the member helper's ask-policy tool %q "+
			"(the bash call the member run scripts); got tool %q — a decoy approval for the chat "+
			"origin must not satisfy this while the bash ask stays auto-denied",
		att2181AskTool, reqs[0].ToolName)
	require.Equal(t, att2181AskCommand, reqs[0].Args["command"],
		"the approval must carry the exact scripted command %q as production stores it "+
			"(PolicyApprovalReq.Args[\"command\"]); got %v", att2181AskCommand, reqs[0].Args["command"])

	// ORACLE 2 (CA 07:15Z): the member run is never opened as a scheduled run.
	runs, err := GetTaskStore(f.al).ListRuns(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, runs, "the plan member opened no run at all")
	for _, r := range runs {
		require.NotEqual(t, task.RunKindScheduled, r.Kind,
			"spec §16 H-3b: a plan member dispatched from a person-chat-originated agent-started "+
				"plan is case (b) attended — its run must never be opened as a \"scheduled\" run "+
				"(live today the member runs are labelled \"Scheduled\", hands-on 4.2); got kind %q",
			string(r.Kind))
	}
}
