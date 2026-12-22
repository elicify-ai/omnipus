// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), tests 9, 9b, 9c, 9d and 12 of the spec's
// test plan (docs/internal/specs/delegation-control-2181-spec.md §11): B4 —
// a run asks a person only when one can be reached — and the #875 rider.
//
//   - Test 9  TestAttendance_WhoStartedRoot_Table — one row per stored-fact
//     rule (Chief Architect, 19:53Z 10 Dec, on the #2181 issue): task run
//     kind scheduled → (c) refuse; task manual with no agent initiator →
//     (a) its own run chat; task manual started via run_task → (b) the
//     person-chat origin if one exists, else (c); plan InitiatedBy nil →
//     (a). Traces to §4 US-4 AS-1..4, §10 BDD outline "who is asked for
//     approval", §12 FR-011/FR-012/FR-019.
//   - Test 9b TestAttendance_OpenApprovalKeepsWaiting — an open case-(a)
//     approval keeps the helper waiting; nothing is approved or refused
//     automatically (US-4 AS-5, FR-022).
//   - Test 9c TestAttendance_ScheduledRootHandBackStaysUnattended — a
//     scheduled root keeps (c) after its helper hands back (US-4 AS-6).
//   - Test 9d TestAttendance_OrdinaryChatHelperUnchanged — a delegate
//     helper of an attended chat behaves as on release (US-4 AS-7).
//   - Test 12 TestHandBackKeepsUnattended_875 — the #875 rider: a turn
//     started by a hand-back in an unattended chain is classified
//     unattended (US-7 AS-1, FR-017). Spec §11: "red first; may pass on
//     release" — a pass on release closes #875 with this test as evidence
//     and no product change.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: at a real TaskExecutor entry point (ExecuteTask,
//     StartTaskNowAs, StartOccurrenceRun) and at a hand-back continuation,
//     an unsettled ask-policy call is raised as an approval (attended) or
//     refused at once (unattended), and the refusal names tool, command and
//     rule.
//   - Specification source (the only oracle — never the implementation):
//     the rows come from the spec's US-4 table ("who started the root
//     decides") and the Chief Architect's stored-fact rules relayed by the
//     lead; "refused ... names the tool, the exact command and the rule"
//     is FR-019; "the approval request appears in that run's own chat" is
//     US-4 AS-1; "the chat named by its OriginSessionID" is US-4 AS-3 with
//     CA-B4-1; "keeps waiting like any attended approval" is US-4 AS-5 with
//     FR-022; "classified unattended" after a hand-back is US-7 AS-1/FR-017.
//   - Unit boundary: REAL — the real AgentLoop, TaskExecutor, launch path,
//     delegate tool, completion hand-back delivery and attendance
//     classification. Scripted only at process edges: the model provider
//     (testutil.NewScenario / a parked provider), a stub tool named "bash"
//     (the spec's own example), the PolicyApprover (the gateway approval
//     registry stand-in every approval test in this package uses — its
//     call record IS the fact "an approval was raised"), and the memory
//     provider pinned healthy under ruling 235 (T-R1: non-parallel tests,
//     t.Cleanup restore) so a busy build runner cannot queue a row's
//     launch.
//   - Observables:
//     raised  = the approver recorded a request (an unattended run
//     refuses BEFORE any approver call, so approver calls == 0
//     is also the "refused at once" fact);
//     routing = PolicyApprovalReq.SessionID (FR-073 scopes the approval
//     frame to the named session's owner — the session id is
//     how an approval surfaces in a given chat);
//     refused = approver calls == 0 AND the model-facing denial payload
//     (what the model's next provider call carries) names the
//     tool, the exact command and the ask rule (FR-019).
//   - Expected on release f3b441f5: every task/plan root is unattended
//     today (#1263 R1/R5), so rows (a) and (b) fail because no approval is
//     raised; rows (c) pass the refusal itself but fail FR-019's naming —
//     today's payload carries the reason sentence only, never the exact
//     command. 9b fails because the case-(a) approval it needs to observe
//     is never raised on release.
//   - Known gaps: the exact refusal wording of (c) is not spec-fixed; the
//     rows assert presence of the tool name, the exact command
//     ("ls /data") and ask-rule naming, not a full sentence.
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// att2181 agents and fixtures. The assignee is "mia" (the harness agent);
// att2181HelperAgent is a second agent for delegate helpers; the person
// chat is a real chat session created with newTestSteeringSession.
const (
	att2181Workspace   = "ws-2181-attendance"
	att2181HelperAgent = "att2181-helper"
	att2181AskCommand  = "ls /data"
	att2181AskTool     = "bash"
)

// att2181AskBashStub is the ask-policy tool of every row: named "bash"
// (the spec's own example tool). Unattended rows must never execute it;
// the attended rows' approver may settle it.
type att2181AskBashStub struct {
	tools.BaseTool
	mu        sync.Mutex
	wasCalled bool
}

func (s *att2181AskBashStub) Name() string { return att2181AskTool }
func (s *att2181AskBashStub) Description() string {
	return "Test-only stub named bash for the #2181 attendance rows"
}
func (s *att2181AskBashStub) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"command": map[string]any{"type": "string"},
	}}
}
func (s *att2181AskBashStub) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (s *att2181AskBashStub) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	s.mu.Lock()
	s.wasCalled = true
	s.mu.Unlock()
	return &tools.ToolResult{ForLLM: "bash stub executed"}
}

func (s *att2181AskBashStub) wasCalled2181() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wasCalled
}

// att2181Approver records every approval request the loop raises.
// Scriptable per row: approve (settles the call), deny, or block (hold the
// human answer open — 9b).
type att2181Approver struct {
	mu      sync.Mutex
	reqs    []PolicyApprovalReq
	mode    string // "approve" | "deny" | "block"
	release chan struct{}
	once    sync.Once
}

func newAtt2181Approver(mode string) *att2181Approver {
	return &att2181Approver{mode: mode, release: make(chan struct{})}
}

func (a *att2181Approver) RequestApproval(_ context.Context, req PolicyApprovalReq) (bool, string, bool) {
	a.mu.Lock()
	a.reqs = append(a.reqs, req)
	mode := a.mode
	a.mu.Unlock()
	switch mode {
	case "approve":
		return true, "", false
	case "hold":
		// REAIM-b4-1 (16 Dec): the person has NOT answered yet — the request
		// stays open until release2181 (the row's "the person answers"
		// step), then approves. The bounded wait is a deadlock guard, not
		// the oracle: a released row never reaches it.
		select {
		case <-a.release:
			return true, "", false
		case <-time.After(30 * time.Second):
			return false, "timeout", false
		}
	case "block":
		select {
		case <-a.release:
			return false, "user", false
		case <-time.After(30 * time.Second):
			return false, "timeout", false
		}
	default:
		return false, "user", false
	}
}

func (a *att2181Approver) release2181() { a.once.Do(func() { close(a.release) }) }

func (a *att2181Approver) recorded() []PolicyApprovalReq {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]PolicyApprovalReq(nil), a.reqs...)
}

// att2181Fixture carries one booted loop per row: real stores and launchers,
// scripted provider, ask-policy bash stub, recording approver.
type att2181Fixture struct {
	al       *AgentLoop
	te       *TaskExecutor
	prov     *testutil.ScenarioProvider
	approver *att2181Approver
	stub     *att2181AskBashStub
	tasks    *task.Store
	plans    *plan.Store
}

func newAtt2181Fixture(t *testing.T, scenario *testutil.ScenarioProvider) *att2181Fixture {
	t.Helper()
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
	// Ruling 235 (T-R1): pin the memory provider healthy so a busy build
	// runner cannot push a row's launch over the memory floor; non-parallel
	// test, restored by t.Cleanup.
	restoreMem := config.SetMemoryProviderForTest(
		func() (bool, bool) { return false, true },
		func() (uint64, bool) { return 1 << 30, true },
	)
	t.Cleanup(restoreMem)

	home := seedWorkspaceGraph(t, att2181Workspace, true, []graphEdge{
		// The delegation-store edge vocabulary is direct/task only
		// (workspace.ModeDirect/ModeTask); "background" is the delegate
		// tool's runtime parameter, mapped down to these two. Self edges are
		// seeded too: the run_task rows start a task whose initiator and
		// assignee are both mia, and the start consults the graph for that
		// edge like any other.
		edge(testDefaultAgentID, att2181HelperAgent, []string{"task", "direct"}, nil),
		edge(testDefaultAgentID, testDefaultAgentID, []string{"task", "direct"}, nil),
		edge(att2181HelperAgent, att2181HelperAgent, []string{"task", "direct"}, nil),
	})
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: home, DefaultModel: config.DefaultModel{Model: "scripted-model"},
				MaxTokens: 4096, MaxToolIterations: 10,
			},
			List: []config.AgentConfig{
				{ID: testDefaultAgentID, Home: home},
				{ID: att2181HelperAgent, Home: home},
			},
		},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: config.DefaultConfig().Sandbox.ToolPolicies},
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), scenario)
	t.Cleanup(al.Close)
	installTestSessionLauncher(t, al)
	// The delegate tool reads the loop's steer session launcher (the task
	// executor carries its own); wire it the way gateway boot does.
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)

	stub := &att2181AskBashStub{}
	al.RegisterTool(stub)
	// StoreToolPolicy atomically REPLACES the agent's whole policy snapshot
	// (agent side AND the global ceiling) — a bash-only map would wipe the
	// shipped global ceiling and fail-closed-deny goal_claim (the pre-turn
	// task feasibility check). Keep the shipped ceiling and set bash→ask on
	// it, the same shape production writes.
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		inst, ok := al.GetRegistry().GetAgent(agentID)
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

	approver := newAtt2181Approver("approve")
	al.SetToolApprover(approver)

	plans := plan.New(filepath.Join(home, "plans"))
	al.SetPlanStore(plans)
	te := GetTaskExecutor(al)
	require.NotNil(t, te, "the loop must carry its own TaskExecutor")
	// The executor verifies a member task's parent plan through its OWN plan
	// store (gateway boot wires both alongside each other).
	te.SetPlanStore(plans)
	return &att2181Fixture{
		al: al, te: te, prov: scenario, approver: approver, stub: stub,
		tasks: GetTaskStore(al), plans: plans,
	}
}

// newAtt2181Task creates the row's task record; originSessionID != "" marks
// a task an agent created from a person chat (case (b)'s origin).
func (f *att2181Fixture) newAtt2181Task(t *testing.T, title, originSessionID string) *task.Task {
	t.Helper()
	oneAttempt := 1
	tk := &task.Task{
		Title: title, Prompt: "run the ask-policy tool", Description: "att2181 row fixture",
		AgentID: testDefaultAgentID, Action: task.ActionLLM, Priority: 3,
		WorkspaceID: att2181Workspace, Status: task.StatusNext, MaxAttempts: &oneAttempt,
		OriginSessionID: originSessionID,
	}
	require.NoError(t, f.tasks.Create(tk))
	return tk
}

// att2181AwaitRun was removed with the 9b narrowing (CA 10:31Z); #2196 restores the 9b terminal check.

// att2181RunSession reads the run session a task record bound to.
func (f *att2181Fixture) att2181RunSession(t *testing.T, tkID string) string {
	t.Helper()
	got, err := f.tasks.Get(tkID)
	require.NoError(t, err)
	require.NotEmpty(t, got.SessionID, "task %s never bound a run session", tkID)
	return got.SessionID
}

// att2181ModelFacingDenial returns the tool-role denial payload the model
// received on its following provider call (FR-019's refusal surface).
func (f *att2181Fixture) att2181ModelFacingDenial(t *testing.T) string {
	t.Helper()
	requests := f.prov.AllRequests()
	require.GreaterOrEqual(t, len(requests), 2,
		"the model must have been called again after the refusal for the denial to be observable")
	for _, msg := range requests[len(requests)-1] {
		if msg.Role == "tool" && msg.Content != "" {
			return msg.Content
		}
	}
	t.Fatal("the provider's last request carries no tool result at all")
	return ""
}

// TestAttendance_WhoStartedRoot_Table — spec §11 test 9. One row per
// stored-fact rule; the entry point under test is real in every row.
// att2181AwaitRunFor is the table rows' settle wait. The scripted-calls
// wait stays fatal — a run that never starts has no observable at all. The
// settle wait deliberately does NOT: it waits a bounded window for either
// the task going terminal or the row's decisive observable (the raised
// approval for attended rows; the model-facing denial payload for
// unattended rows), because release's StartTaskNow failure paths can leave
// the task in_progress (the goal loop drops the failed-run outcome after a
// denial — rounds 6/7) without touching what the row asserts. The row's
// own oracle asserts decide; this wait never fatal-replaces them.
func (f *att2181Fixture) att2181AwaitRunFor(t *testing.T, tkID string, wantCalls int, wantRaised bool) {
	t.Helper()
	// REAIM-b4-1 repair (green round, out-2181-ta-b4-green1): a hold-mode
	// row's run parks at the ask-policy after the FIRST provider response
	// (the tool request) — the second response is consumed only after the
	// person's answer is released, downstream of this wait. Gating on the
	// full count here deadlocked every attended row inside its own hold
	// (fatal "consumed 0/1" after 15 s, three counts). Attended rows gate on
	// the first response; the settle loop below then returns on the raise.
	// Unattended rows keep the full count: their denial path never parks.
	gateCalls := wantCalls
	if wantRaised {
		gateCalls = 1
	}
	require.Eventually(t, func() bool {
		return f.prov.CallCount() >= gateCalls
	}, 15*time.Second, 20*time.Millisecond,
		"the run never consumed its first scripted provider response (consumed %d)", f.prov.CallCount())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tk, err := f.tasks.Get(tkID); err == nil && task.IsTerminal(tk.Status) {
			return
		}
		if wantRaised && len(f.approver.recorded()) > 0 {
			return
		}
		if !wantRaised {
			// The denial observable, without att2181ModelFacingDenial's
			// fatals: the newest request's tool-role message.
			if reqs := f.prov.AllRequests(); len(reqs) > 0 {
				for _, msg := range reqs[len(reqs)-1] {
					if msg.Role == "tool" && strings.Contains(msg.Content, "permission_denied") {
						return
					}
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAttendance_WhoStartedRoot_Table(t *testing.T) {
	cases := []struct {
		name        string
		kind        string // scheduled | manual-person | run-task-origin | run-task-noorigin | occurrence | plan-person
		wantRaised  bool   // (a)/(b): an approval must be raised; (c): never
		wantDest    string // "run" | "origin": which chat the approval names
		wantRefusal bool   // (c): the refusal names tool, command and rule
	}{
		// (c) — scheduled: refused at once; FR-019 naming asserted.
		{name: "task run kind scheduled refuses and names command (c)", kind: "scheduled", wantRaised: false, wantRefusal: true},
		// (a) — manual, no agent initiator: the run's own chat.
		{name: "task manual person Run now asks in its own run chat (a)", kind: "manual-person", wantRaised: true, wantDest: "run"},
		{name: "task calendar Run now asks in its own run chat (a)", kind: "occurrence", wantRaised: true, wantDest: "run"},
		// (b) — manual via run_task with a person-chat origin.
		{name: "task manual run_task with person chat origin asks in the origin chat (b)", kind: "run-task-origin", wantRaised: true, wantDest: "origin"},
		// (b)-else-(c) — manual via run_task, no person-chat origin.
		{name: "task manual run_task without origin refuses and names command (c)", kind: "run-task-noorigin", wantRaised: false, wantRefusal: true},
		// (a) — plan approved/played by a person (InitiatedBy nil): the
		// member run's own chat.
		{name: "plan member of person-started plan asks in its run chat (a)", kind: "plan-person", wantRaised: true, wantDest: "run"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scenario := testutil.NewScenario().
				WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
				WithText("the ask-policy tool was refused; finishing without it")
			// Release's unattended denial keeps a StartTaskNow run turning
			// (rounds 5/6 measured ~20 turns for one bash denial) — each turn
			// consumes one scripted response, so a fixed tail goes dry and
			// the row dies at "LLM call failed after retries" instead of its
			// oracle. Give every row a deep text tail: each extra turn ends
			// in a short final, so the run reaches its end either way.
			for i := 0; i < 48; i++ {
				scenario = scenario.WithText("nothing further to add")
			}
			f := newAtt2181Fixture(t, scenario)
			// REAIM-b4-1 (16 Dec): (a)/(b) rows hold the approval OPEN so the
			// ordering oracle ("a person must answer before it runs") is
			// observable — mode "approve" answered instantaneously, which
			// made the old never-executed check unsatisfiable by the
			// fixture's own semantics. (c) rows never see an approval; their
			// mode is irrelevant and stays "approve".
			if tc.wantRaised {
				f.approver.mode = "hold"
				t.Cleanup(f.approver.release2181) // a failing row must not park its turn forever
			}

			var runSession, originChat string
			switch tc.kind {
			case "scheduled":
				tk := f.newAtt2181Task(t, "scheduled-root", "")
				require.NoError(t, f.te.ExecuteTask(context.Background(), tk.ID, nil))
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)
				runSession = f.att2181RunSession(t, tk.ID)

			case "manual-person":
				// StartTaskNowAs(ctx, id, nil): nil initiator = a person (the
				// REST Run now / Start Task handlers).
				tk := f.newAtt2181Task(t, "person-run-now", "")
				sess, err := f.te.StartTaskNowAs(context.Background(), tk.ID, nil)
				require.NoError(t, err)
				require.NotEmpty(t, sess)
				runSession = sess
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)

			case "occurrence":
				// Calendar "Run now": StartOccurrenceRun, run kind manual.
				tk := f.newAtt2181Task(t, "calendar-run-now", "")
				require.NoError(t, f.te.StartOccurrenceRun(context.Background(), tk.ID, nil))
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)
				runSession = f.att2181RunSession(t, tk.ID)

			case "run-task-origin":
				// run_task passes the agent initiator; the task carries the
				// person chat it was created from (OriginSessionID).
				originChat = newTestSteeringSession(t, f.al, att2181Workspace)
				tk := f.newAtt2181Task(t, "agent-run-task-from-chat", originChat)
				sess, err := f.te.StartTaskNowAs(context.Background(), tk.ID,
					&task.Initiator{AgentID: testDefaultAgentID, Depth: 0})
				require.NoError(t, err)
				require.NotEmpty(t, sess)
				runSession = sess
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)

			case "run-task-noorigin":
				tk := f.newAtt2181Task(t, "agent-run-task-no-chat", "")
				sess, err := f.te.StartTaskNowAs(context.Background(), tk.ID,
					&task.Initiator{AgentID: testDefaultAgentID, Depth: 0})
				require.NoError(t, err)
				require.NotEmpty(t, sess)
				runSession = sess
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)

			case "plan-person":
				// Plan approved by a PERSON (InitiatedBy nil — the same write
				// the REST approve handler and PlayPlan perform), member
				// dispatched through the real executor.
				p := &plan.Plan{
					WorkspaceID: att2181Workspace, Title: "person-started plan",
					OwnerAgentID: testDefaultAgentID, Owner: testDefaultAgentID, CreatedBy: testDefaultAgentID,
				}
				require.NoError(t, fixturePlanStore(f).Create(p))
				approved := plan.StateApproved
				var personStart *task.Initiator // nil = a person approved/played
				_, err := fixturePlanStore(f).Update(p.ID, plan.Patch{State: &approved, InitiatedBy: &personStart})
				require.NoError(t, err)
				tk := f.newAtt2181Task(t, "member-of-person-plan", "")
				planID := p.ID
				_, err = f.tasks.Update(tk.ID, task.Patch{PlanID: &planID})
				require.NoError(t, err)
				require.NoError(t, f.te.ExecuteTask(context.Background(), tk.ID, nil))
				f.att2181AwaitRunFor(t, tk.ID, 2, tc.wantRaised)
				runSession = f.att2181RunSession(t, tk.ID)

			default:
				t.Fatalf("unknown row kind %q", tc.kind)
			}

			reqs := f.approver.recorded()
			if tc.wantRaised {
				// (a)/(b): the ask-policy call must be RAISED, not refused.
				require.NotEmpty(t, reqs,
					"no approval was raised for the ask-policy bash call — the run was treated as "+
						"unattended; US-4/FR-011/FR-012 require a person-started root to ask a person")
				// US-4, the ORDERING form (REAIM-b4-1): while the person's
				// answer is pending, the call must not have executed.
				require.False(t, f.stub.wasCalled2181(),
					"the bash call executed while the person's answer was still pending — a person "+
						"must answer before it runs (US-4/FR-011/FR-012)")
				// The person answers (approves); the call then executes —
				// execution AFTER the answer is the expected outcome.
				f.approver.release2181()
				require.Eventually(t, func() bool {
					return f.stub.wasCalled2181()
				}, 15*time.Second, 20*time.Millisecond,
					"after the person approved, the ask-policy call still never executed — an attended "+
						"approval must let the call run (US-4)")
				// REAIM-b4-2 (green round 2, out-2181-ta-b4-green2): the tool
				// stub executes as soon as the approval is released, but the
				// TURN's next provider call — the one that carries the tool
				// result and any denial payload — is asynchronous to that.
				// att2181ModelFacingDenial asserted len(requests) >= 2 with no
				// wait and raced it; await the second request here (the (c)
				// rows already wait for it inside att2181AwaitRunFor's
				// unattended consumption gate).
				require.Eventually(t, func() bool {
					return len(f.prov.AllRequests()) >= 2
				}, 15*time.Second, 20*time.Millisecond,
					"after the ask-policy call executed, the model was never called again with its result")
				switch tc.wantDest {
				case "run":
					require.Equal(t, runSession, reqs[0].SessionID,
						"case (a): the approval must surface in the run's own chat (FR-073 scopes the "+
							"approval frame to the session named here); got %q, want the run session %q",
						reqs[0].SessionID, runSession)
				case "origin":
					require.Equal(t, originChat, reqs[0].SessionID,
						"case (b): the approval must surface in the person chat named by the task's "+
							"OriginSessionID (US-4 AS-3, CA-B4-1); got %q, want %q",
						reqs[0].SessionID, originChat)
				}
				// The call waits for the person; nothing is auto-refused.
				require.NotContains(t, f.att2181ModelFacingDenial(t), "permission_denied",
					"an attended run must not answer the ask-policy call with a refusal payload")
				return
			}

			// (c): refused at once — no approval may be raised...
			require.Empty(t, reqs,
				"an unreachable root must refuse at once (FR-019); an approval request was raised instead")
			// ...and the refusal must name the tool, the exact command and the ask rule.
			if tc.wantRefusal {
				denial := f.att2181ModelFacingDenial(t)
				require.Contains(t, denial, att2181AskTool,
					"FR-019: the refusal must name the tool %q", att2181AskTool)
				require.Contains(t, denial, att2181AskCommand,
					"FR-019: the refusal must name the exact command %q so a schedule owner can "+
						"allow it deliberately; refusal was: %s", att2181AskCommand, denial)
				require.Contains(t, strings.ToLower(denial), "ask",
					"FR-019: the refusal must name the ask rule that refused the call; refusal was: %s", denial)
			}
		})
	}
}

// fixturePlanStore returns the plan store the fixture installed on the loop.
func fixturePlanStore(f *att2181Fixture) *plan.Store { return f.plans }

// TestAttendance_OpenApprovalKeepsWaiting — spec §11 test 9b (US-4 AS-5,
// FR-022): with the approval open, the helper keeps waiting; nothing is
// approved or refused automatically.
func TestAttendance_OpenApprovalKeepsWaiting(t *testing.T) {
	scenario := testutil.NewScenario().
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("finished after the answer").
		WithText("nothing further to add").
		WithText("done")
	f := newAtt2181Fixture(t, scenario)
	f.approver.mode = "block"

	tk := f.newAtt2181Task(t, "open-approval-waits", "")
	sess, err := f.te.StartTaskNowAs(context.Background(), tk.ID, nil)
	require.NoError(t, err)
	require.NotEmpty(t, sess)

	// The approval must be raised (case (a)) — on release this fails,
	// because the run is auto-denied instead of asking.
	require.Eventually(t, func() bool { return len(f.approver.recorded()) >= 1 },
		15*time.Second, 20*time.Millisecond,
		"SETUP: no approval was raised (case (a) missing on release) — there is no open "+
			"approval to keep waiting; US-4 AS-5's Given cannot be constructed")

	// A bounded observation window (never an elapsed-time oracle): still
	// waiting, nothing settled, nothing refused.
	time.Sleep(1500 * time.Millisecond)
	got, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.False(t, task.IsTerminal(got.Status),
		"the run ended while its approval was open — US-4 AS-5 requires the helper to keep "+
			"waiting like any attended approval (FR-022: B4 adds no timeout or auto-approval)")
	require.Len(t, f.approver.recorded(), 1,
		"exactly one approval is open; an automatic second raise or a refusal would have changed it")
	for _, msg := range f.prov.AllRequests()[len(f.prov.AllRequests())-1] {
		if msg.Role == "tool" {
			require.NotContains(t, msg.Content, "permission_denied",
				"nothing may be refused automatically while the approval is open (FR-022)")
		}
	}

	// Release: the person answers (block = a denial). The run continues:
	// the turn consumes its next scripted response. The task's terminal
	// status is deliberately NOT asserted here (REAIM-b4-2): after a
	// denial, release's goal loop drops the failed-run outcome and leaves
	// the task in_progress — the documented release shape the table rows'
	// att2181AwaitRunFor already tolerates (rounds 6/7). That lifecycle
	// fact is not US-4 AS-5's oracle; the row owns "kept waiting, nothing
	// auto-settled", asserted above.
	f.approver.release2181()
	require.Eventually(t, func() bool {
		return f.prov.CallCount() >= 2
	}, 15*time.Second, 20*time.Millisecond,
		"the run never consumed a provider response after the person's answer (consumed %d of 2) — "+
			"the answered approval must let the run continue (US-4 AS-5)", f.prov.CallCount())
	require.Len(t, f.approver.recorded(), 1,
		"the person's answer must settle the open approval — no second raise and no refusal may appear")
}

// TestAttendance_ScheduledRootHandBackStaysUnattended — spec §11 test 9c
// (US-4 AS-6): a scheduled root whose helper hands back stays unattended.
func TestAttendance_ScheduledRootHandBackStaysUnattended(t *testing.T) {
	f, tk, _ := newAtt2181HandBackTree(t, "scheduled-handback")

	// Hand the helper back: the parent's continuation turn runs from the
	// hand-back and calls the ask-policy tool.
	f.att2181HandBack(t)

	// Still unattended: refused at once, no approval raised.
	require.Empty(t, f.approver.recorded(),
		"a scheduled root must stay unattended after a hand-back (US-4 AS-6); an approval was raised")
	require.False(t, f.stub.wasCalled2181(), "bash must never execute on a scheduled chain")
	require.NotEmpty(t, f.att2181RunSession(t, tk.ID), "sanity: the run session survived")
}

// TestHandBackKeepsUnattended_875 — spec §11 test 12, the #875 rider
// (US-7 AS-1, FR-017): the turn started by a hand-back in an unattended
// chain is classified unattended. May pass on release; a pass closes #875
// with this test as evidence and no product change (US-7 AS-2).
func TestHandBackKeepsUnattended_875(t *testing.T) {
	f, _, _ := newAtt2181HandBackTree(t, "handback-875")

	f.att2181HandBack(t)

	require.Empty(t, f.approver.recorded(),
		"FR-017: the post-hand-back turn must be classified unattended — the ask-policy call "+
			"must be refused at once, never raised")
	require.False(t, f.stub.wasCalled2181(), "bash must never execute in an unattended chain")

	// The refusal reached the MODEL: a tool-role denial naming the bash call
	// and its refusal appears in the run session's provider requests (the
	// hand-back continuation is the run session's turn; a skipped tool call
	// writes no transcript entry, so the provider request is the observable).
	found := false
	for _, req := range f.prov.AllRequests() {
		for _, msg := range req {
			if msg.Role == "tool" && strings.Contains(msg.Content, att2181AskTool) {
				found = true
				break
			}
		}
	}
	require.True(t, found,
		"the post-hand-back turn's refusal of the bash call never reached the model as a tool "+
			"result — the run session consumed %d provider requests", f.prov.CallCount())
}

// newAtt2181HandBackTree builds a scheduled task chain whose parent run
// delegates a parked helper: root started by ExecuteTask (run kind
// scheduled), the parent's first turn calls the real delegate tool, the
// helper parks inside its first provider call.
func newAtt2181HandBackTree(t *testing.T, title string) (*att2181Fixture, *task.Task, string) {
	t.Helper()
	scenario := testutil.NewScenario().
		// Parent turn 1: delegate the helper, then wait for it.
		WithToolCall("delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"do the helper part"}`).
		WithText("waiting for my helper").
		// Parent turn 2 (from the hand-back): the ask-policy call, then finish.
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("finished after the hand-back")
	f := newAtt2181Fixture(t, scenario)

	// The helper parks: its turn stays running until the test releases it.
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	park := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = park
	t.Cleanup(func() { park.release2181() })

	tk := f.newAtt2181Task(t, title, "")
	require.NoError(t, f.te.ExecuteTask(context.Background(), tk.ID, nil))

	// Parent turn 1: the delegate launch lands; the helper parks.
	require.Eventually(t, func() bool { return park.enteredCount() >= 1 },
		15*time.Second, 20*time.Millisecond, "the delegated helper never reached its provider")
	return f, tk, f.att2181RunSession(t, tk.ID)
}

// newAtt2181HandBackTreeAudited is newAtt2181HandBackTree for the #875 audit
// oracle: it installs the loop's audit logger BEFORE ExecuteTask starts the
// task goroutines, so the whole chain's audit trail — including the
// post-hand-back refusal — is captured. Assigning after the fixture returns
// races with task goroutines reading al.auditLogger in assembleInitialContext
// (RecoverOrphanedToolCalls); the go statement that starts ExecuteTask orders
// this pre-start write before every reader.
func newAtt2181HandBackTreeAudited(t *testing.T, title, auditDir string) (*att2181Fixture, *task.Task, string) {
	t.Helper()
	scenario := testutil.NewScenario().
		// Parent turn 1: delegate the helper, then wait for it.
		WithToolCall("delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"do the helper part"}`).
		WithText("waiting for my helper").
		// Parent turn 2 (from the hand-back): the ask-policy call, then finish.
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("finished after the hand-back")
	f := newAtt2181Fixture(t, scenario)

	// The helper parks: its turn stays running until the test releases it.
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	park := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = park
	t.Cleanup(func() { park.release2181() })

	// Audit logger BEFORE ExecuteTask: no task goroutine exists yet, so the
	// write is ordered before every read.
	f.al.auditLogger = newAuditLoggerForCancelTest(t, auditDir)

	tk := f.newAtt2181Task(t, title, "")
	require.NoError(t, f.te.ExecuteTask(context.Background(), tk.ID, nil))

	// Parent turn 1: the delegate launch lands; the helper parks.
	require.Eventually(t, func() bool { return park.enteredCount() >= 1 },
		15*time.Second, 20*time.Millisecond, "the delegated helper never reached its provider")
	return f, tk, f.att2181RunSession(t, tk.ID)
}

// att2181ParkedHelper parks the helper's turn at the process edge (model
// provider) until released.
type att2181ParkedHelper struct {
	mu      sync.Mutex
	entered int
	release chan struct{}
	once    sync.Once
}

func (p *att2181ParkedHelper) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.entered++
	p.mu.Unlock()
	select {
	case <-p.release:
		return &providers.LLMResponse{Content: "helper part done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (*att2181ParkedHelper) GetDefaultModel() string { return "att2181-parked-helper" }

func (p *att2181ParkedHelper) enteredCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entered
}

func (p *att2181ParkedHelper) release2181() { p.once.Do(func() { close(p.release) }) }

// att2181HandBack releases the helper and drives its real completion
// hand-back wake into the parent: exactly the delivery the bus publishes.
func (f *att2181Fixture) att2181HandBack(t *testing.T) {
	t.Helper()
	// Release the parked helper and wait for the real bus wake the
	// completion publishes to the parent.
	select {
	case wake := <-f.al.bus.InboundChan():
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := f.al.processSystemMessage(ctx, wake)
		require.NoError(t, err, "the parent's post-hand-back turn failed: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the released helper never published its completion hand-back wake")
	}
	// The parent consumed its post-hand-back scripted responses (two turns
	// before the hand-back + the ask call and the final after it).
	require.Eventually(t, func() bool { return f.prov.CallCount() >= 4 },
		15*time.Second, 20*time.Millisecond,
		"the parent's post-hand-back turn never consumed the ask-policy + final scripted responses")
}

// TestAttendance_OrdinaryChatHelperUnchanged — spec §11 test 9d (US-4 AS-7):
// a delegate helper of an ordinary attended chat behaves as on release.
func TestAttendance_OrdinaryChatHelperUnchanged(t *testing.T) {
	scenario := testutil.NewScenario().
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("helper done")
	f := newAtt2181Fixture(t, scenario)

	// An ordinary chat session (a person's conversation, no task or plan
	// root) delegates a helper through the real delegate tool.
	personChat := newTestSteeringSession(t, f.al, att2181Workspace)
	ctx := tools.WithTranscriptSessionID(context.Background(), personChat)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, "att2181-chat-delegate")
	res := delegateToolFor(t, f.al).Execute(ctx, map[string]any{
		"action": "run", "agent_id": att2181HelperAgent, "task": "use bash under ask like a chat helper would",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "SETUP: the chat's delegate run refused: %s", res.ForLLM)

	// The helper's own run session comes back in the delegate result JSON —
	// release routes the helper's approval to that run's own chat (the card
	// the person reaches from the chat's side panel).
	var launched struct {
		SessionID string `json:"session_id"`
	}
	firstLine := strings.SplitN(res.ForLLM, "\n", 2)[0]
	require.NoError(t, json.Unmarshal([]byte(firstLine), &launched),
		"SETUP: decode delegate run JSON %q", firstLine)
	require.NotEmpty(t, launched.SessionID, "SETUP: delegate run returned no session id")

	// The helper runs its ask-policy call. On release, an ordinary chat
	// helper's chain classifies ATTENDED (chat root), so the approval is
	// raised — US-4 AS-7 pins that B4 must not change it.
	require.Eventually(t, func() bool { return len(f.approver.recorded()) >= 1 },
		15*time.Second, 20*time.Millisecond,
		"an ordinary chat helper's ask-policy call was not raised as an approval — the release "+
			"behaviour US-4 AS-7 pins (unchanged by B4) is broken")
	reqs := f.approver.recorded()
	require.Equal(t, launched.SessionID, reqs[0].SessionID,
		"the chat helper's approval must surface in the helper run's own chat (release behaviour, "+
			"unchanged by B4); got %q, want %q", reqs[0].SessionID, launched.SessionID)
}
