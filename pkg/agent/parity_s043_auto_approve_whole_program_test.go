// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-043 / S-043.3 and S-043.4: whole-program runs of
// the agent loop with the four tools
// FR-043 names set to "ask".
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md —
//
//	S-043.3: "upload, login and page scripts set to 'ask', a person in the
//	         chat; Auto-approve on → call each → None asks; each is done."
//	S-043.4: "the same three on 'ask', Auto-approve off, a scheduled task →
//	         call each → 'Not run: needs approval, and nobody can be asked
//	         in this run.'; the task ends Failed."
//	FR-043:  "...in an unattended run, a call on 'ask' that nothing settles
//	         ends as today: refused at once ... (tool_denial.go::
//	         autoDenyTaskPlanReason)."
//
// The model is a script here (the spec's whole-program level); the loop,
// the policy compositor, the Auto-approve classifier and the audit path are
// real. The real-Chrome completion of each tool is the subject of the
// tools' own acceptance scenarios (S-001.11, S-024.3, S-023.x); this file
// proves the permission layer end to end.
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityS043FourNames are the four tools FR-043 names: the two this landing
// moves off the Auto-approve ask-list, plus the two new ones.
var parityS043FourNames = []string{"browser_upload_file", "browser_evaluate", "browser_login", "browser_steps"}

// parityS043BrowserOn switches the browser on for the whole-program rows: the
// fixture's config has tools.browser.enabled
// false, and loop_wire then registers none of the four browser tools, so the
// real-tools and task-run rows cannot run. The stubbed row keeps the plain
// fixture — it replaces the tools either way.
func parityS043BrowserOn(c *config.Config) { c.Tools.Browser.Enabled = true }

// parityS043Calls scripts one model response calling the four tools once.
func parityS043Calls(prefix string) []providers.ToolCall {
	return []providers.ToolCall{
		autoToolCall(prefix+"-upload", "browser_upload_file", `{"path":"cat.png"}`),
		autoToolCall(prefix+"-evaluate", "browser_evaluate", `{"js":"1+1"}`),
		autoToolCall(prefix+"-login", "browser_login", `{"action":"list"}`),
		autoToolCall(prefix+"-steps", "browser_steps", `{"steps":[]}`),
	}
}

// parityS043SetAskPolicies puts Mia's own policy on "ask" for the four tools
// (S-043.3/.4's given: "upload, login and page scripts set to 'ask'").
func parityS043SetAskPolicies(t *testing.T, al *AgentLoop) {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	policies := map[string]config.ToolPolicy{}
	for _, name := range parityS043FourNames {
		policies[name] = config.ToolPolicyAsk
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
}

// parityS043SetStubSchemas gives the stand-in tools the four tools' accepted
// final parameter objects (the accepted texts, checked
// against the spec's field table rows 10/11/17/18 — identical). The registry
// validates each call's arguments against the tool's declared schema
// (pkg/tools/registry.go → validateToolArgs): without real schemas the stubs
// reject parityS043Calls' arguments as "unexpected property …" and the test
// dies before the permission layer it exists to exercise. validateToolArgs
// reads the schema at call time, so setting these after installAutoStubs is
// enough; tests that script "{}" calls keep the nil default untouched.
func parityS043SetStubSchemas(stubs map[string]*autoStubTool) {
	// A test may install only some of the four stand-ins (S-023.6 needs
	// browser_login alone): a name that is not there is skipped, never a
	// nil-pointer crash.
	setSchema := func(name string, params map[string]any) {
		if stub, ok := stubs[name]; ok {
			stub.params = params
		}
	}
	setSchema("browser_upload_file", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"selector": map[string]any{"type": "string"},
			"text":     map[string]any{"type": "string"},
			"role":     map[string]any{"type": "string"},
			"name":     map[string]any{"type": "string"},
			"index":    map[string]any{"type": "integer"},
			"frame":    map[string]any{"type": "string"},
			"drop":     map[string]any{"type": "boolean"},
			"path":     map[string]any{"type": []any{"string", "array"}, "items": map[string]any{"type": "string"}},
		},
		"required": []string{"path"},
	})
	setSchema("browser_evaluate", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"js":    map[string]any{"type": "string"},
			"frame": map[string]any{"type": "string"},
		},
		"required": []string{"js"},
	})
	setSchema("browser_login", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"save", "load", "list", "clear", "delete"}},
			"name":   map[string]any{"type": "string"},
		},
		"required": []string{"action"},
	})
	setSchema("browser_steps", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"steps": map[string]any{
				"type":     "array",
				"maxItems": 25,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"tool":      map[string]any{"type": "string"},
						"arguments": map[string]any{"type": "object", "additionalProperties": true},
					},
				},
			},
		},
		"required": []string{"steps"},
	})
}

// TestParity_S043_3_AutoApproveOn_NoneOfTheFourAsks: Auto-approve ON, a
// person reachable in the chat (the recording approver), the four tools on
// "ask" — calling each asks nobody and runs each. The stubbed Execute is the
// fixture's documented subject split (the approval path is under test, not
// the tool body), and the no-requests assertion plus one call per browser
// tool show the four browser tools each run exactly once under Auto.
//
// #2306 FR-043 + #2305 §1: all four browser tools classify as runs, so
// under Auto-approve none of the four asks.
func TestParity_S043_3_AutoApproveOn_NoneOfTheFourAsks(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls(parityS043Calls("s043-3")).
		WithText("done")
	al := newAutoTestLoop(t, provider, true, nil) // Auto-approve ON
	stubs := installAutoStubs(t, al, "mia", parityS043FourNames)
	parityS043SetStubSchemas(stubs)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	_, err := al.processDirectPrimaryForTest(context.Background(), "use the browser", "s043-3")
	require.NoError(t, err)

	assert.Empty(t, approver.requests(),
		"with Auto-approve on none of the four asks (FR-043); requests were: %v", approver.requests())
	for _, name := range parityS043FourNames {
		stub := stubs[name]
		assert.Equal(t, int32(1), stub.calls.Load(), "%s runs under Auto-approve (S-043.3: each is done)", name)
	}
}

// The browser tools are discovery tools (ADR-090), offered only after
// ToolSearch loads them: the scripted agent's FIRST step in these tests is
// the ToolSearch call that loads the four names, as a real agent takes —
// without it the calls die as "not among the tools offered" and never reach
// the permission layer these tests exist to exercise.

// TestParity_S043_3_AutoApproveOn_RealToolsRegisteredAndNobodyAsked: the
// same run against the REAL catalog — no stubs. The script loads the four
// names with ToolSearch first (as a real agent does), then calls them. The
// four tools must be registered on the agent (callable at all), reach the
// tool layer (never refused as not offered), and never be permission-refused
// or shown to the person. A tool's own execution failure (no page open,
// unknown file) is the tool layer's business and is not asserted here.
//
// The real catalog must register all four browser tools so each is callable
// (FR-043).
func TestParity_S043_3_AutoApproveOn_RealToolsRegisteredAndNobodyAsked(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["browser_upload_file","browser_evaluate","browser_login","browser_steps"]}`).
		WithToolCalls(parityS043Calls("s043-3r")).
		WithText("done")
	al := newAutoTestLoop(t, provider, true, parityS043BrowserOn) // Auto-approve ON
	parityS043SetAskPolicies(t, al)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	for _, name := range parityS043FourNames {
		if _, registered := inst.Tools.Get(name); !registered {
			t.Errorf("the real %q is not registered on the agent; FR-043 needs it callable", name)
		}
	}

	_, err := al.processDirectPrimaryForTest(context.Background(), "use the browser", "s043-3r")
	require.NoError(t, err)

	assert.Empty(t, approver.requests(),
		"with Auto-approve on none of the four asks (FR-043); requests were: %v", approver.requests())
	for _, id := range []string{"s043-3r-upload", "s043-3r-evaluate", "s043-3r-login", "s043-3r-steps"} {
		text := toolResultText(t, provider, id)
		assert.NotContains(t, text, "is not available in this request",
			"%s: the call must reach the tool layer, not die as not offered (S-043.3)", id)
		assert.NotContains(t, text, "auto-denied", "%s: not refused as an ask nobody settled (S-043.3)", id)
		assert.NotContains(t, text, "permission_denied", "%s: not permission-refused (S-043.3)", id)
	}
}

// legacy6HeadlessRefusalSentence is the existing refusal sentence for a run
// nobody can answer, word for word (tool_denial.go::autoDenyHeadlessReason's
// ModelMessage). The heartbeat case carries it unchanged.
const legacy6HeadlessRefusalSentence = "This is a headless scheduled run with no operator available to approve ask-policy tools. " +
	"Do not retry; stop and report the blocker."

// newLegacy6ScheduledLoop wires the same lifecycle stores as the gateway.
// ExecuteTask must mint a real task origin before the run can use its own box.
func newLegacy6ScheduledLoop(t *testing.T, provider providers.LLMProvider, auto bool) *AgentLoop {
	t.Helper()
	al := newAutoTestLoop(t, provider, auto, parityS043BrowserOn)
	home := t.TempDir()
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), lifecycle)
	al.taskExecutor.SetLifecycleStore(lifecycle)
	mintGenuineBootEpochForLoop(t, al)
	return al
}

func requireLegacy6ScheduledRun(t *testing.T, al *AgentLoop, id string) string {
	t.Helper()
	runs, err := GetTaskStore(al).ListRuns(id)
	require.NoError(t, err)
	require.Len(t, runs, 1, "the fixture must run one real task occurrence")
	require.Equal(t, task.RunKindScheduled, runs[0].Kind)
	sid := runs[0].SessionID
	require.NotEmpty(t, sid)
	rec, err := al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	require.NotNil(t, rec.Origin)
	require.Equal(t, session.OriginKindTask, rec.Origin.Kind)
	require.Equal(t, id, rec.Origin.TaskID)
	return sid
}

// legacy6AllowGoalClaim makes goal_claim runnable in the plain auto-test
// fixture, whose ceiling is otherwise empty, and limits the goal loop to one
// try. Call it before storing agent policies: a config reload replaces the
// loop's copies.
func legacy6AllowGoalClaim(t *testing.T, al *AgentLoop) {
	t.Helper()
	require.NoError(t, al.MutateConfig(func(cfg *config.Config) error {
		cfg.Planning.GoalMaxRounds = 1
		if cfg.Sandbox.ToolPolicies == nil {
			cfg.Sandbox.ToolPolicies = map[string]string{}
		}
		cfg.Sandbox.ToolPolicies["goal_claim"] = "allow"
		return nil
	}))
}

// legacy6CreateTaskWithGoal creates tk and its paired goal record with the
// given criteria (already on tk) and DoD. Both are behavior criteria in the
// callers, so the judge decides deterministically without a model.
func legacy6CreateTaskWithGoal(t *testing.T, al *AgentLoop, tk *task.Task, dod []task.AcceptanceCriterion) *task.Task {
	t.Helper()
	store := GetTaskStore(al)
	require.NotNil(t, store, "test setup: the loop must expose its task store")
	require.NotNil(t, tk)
	require.NotEmpty(t, tk.Criteria, "test setup: a behavior criterion is required")
	require.NotEmpty(t, dod, "test setup: a behavior DoD criterion is required")
	require.NoError(t, store.Create(tk), "fixture: create the task record")
	stored, err := store.Get(tk.ID)
	require.NoError(t, err, "fixture: read the task back")
	require.NoError(t, tools.SyncTaskGoalRecord(tools.GoalStoreForTasks(store), stored, true, dod, true, nil),
		"fixture: pair the goal record the way the task's creation does")
	return stored
}

// legacy6SetS043Policies sets goal_claim to allow and the four browser tools
// to ask on mia.
func legacy6SetS043Policies(t *testing.T, al *AgentLoop) {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	policies := map[string]config.ToolPolicy{"goal_claim": config.ToolPolicyAllow}
	for _, name := range parityS043FourNames {
		policies[name] = config.ToolPolicyAsk
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
}

// legacy6ApprovalRequest is one open approval card held until the test answers.
type legacy6ApprovalRequest struct {
	PolicyApprovalReq
	answer chan bool
}

// legacy6ApprovalAnswers is a blocking approver: RequestApproval returns only
// after the test answers, so the run genuinely waits with a card open.
type legacy6ApprovalAnswers struct {
	requests chan legacy6ApprovalRequest
	end      chan struct{}
	stop     sync.Once
}

func newLegacy6ApprovalAnswers(t *testing.T) *legacy6ApprovalAnswers {
	t.Helper()
	a := &legacy6ApprovalAnswers{requests: make(chan legacy6ApprovalRequest, 8), end: make(chan struct{})}
	t.Cleanup(func() { a.stop.Do(func() { close(a.end) }) })
	return a
}

func (a *legacy6ApprovalAnswers) RequestApproval(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
	pending := legacy6ApprovalRequest{PolicyApprovalReq: req, answer: make(chan bool, 1)}
	select {
	case a.requests <- pending:
	case <-ctx.Done():
		return false, "cancel", false
	case <-a.end:
		return false, "cancel", false
	}
	select {
	case yes := <-pending.answer:
		if yes {
			return true, "", false
		}
		return false, "user", false
	case <-ctx.Done():
		return false, "cancel", false
	case <-a.end:
		return false, "cancel", false
	}
}

func awaitLegacy6Approval(t *testing.T, a *legacy6ApprovalAnswers, what string) legacy6ApprovalRequest {
	t.Helper()
	select {
	case req := <-a.requests:
		return req
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: no approval card was raised within 15 seconds", what)
		return legacy6ApprovalRequest{}
	}
}

// TestParity_S043_4_BoxOff_RunsTheFourWithoutACard — S-043.4's box-off case:
// the task's "Ask me before steps that need approval" box is off and Auto is
// off globally. A task run then runs as under Auto: each of the four browser
// tools on "ask" runs exactly once without a card, each writes its
// tool.auto_approved audit row (FR-027), no ask-denied row is written, and
// neither old refusal sentence reaches the model. browser_login with "list"
// types nothing, so all four run without a card.
//
// Old test: TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody.
func TestParity_S043_4_BoxOff_RunsTheFourWithoutACard(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls(parityS043Calls("s043-4w")).
		WithToolCalls([]providers.ToolCall{autoToolCall("s043-4w-claim", "goal_claim",
			`{"status":"blocked","evidence":"the four browser calls have run"}`)}).
		WithText("blocked: the browser calls ran without a card")
	al := newLegacy6ScheduledLoop(t, provider, false) // Global Auto is off; the run uses its own box.
	legacy6AllowGoalClaim(t, al)
	stubs := installAutoStubs(t, al, "mia", parityS043FourNames)
	parityS043SetStubSchemas(stubs)
	legacy6SetS043Policies(t, al)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	one := 1
	tk := &task.Task{ID: "s043-4-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "unattended browser calls", Prompt: "run the scheduled job",
		Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{behaviorCriterion("the page was evaluated", "browser_evaluate")}}
	legacy6CreateTaskWithGoal(t, al, tk, tk.Criteria)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	final := waitForUnattendedRunEnd(t, al, tk.ID)
	requireLegacy6ScheduledRun(t, al, tk.ID)
	require.NotEmpty(t, final.Status, "fixture: the task reached a terminal status")

	assert.Empty(t, approver.requests(), "box off, Auto off: a task run asks nobody")
	for _, name := range parityS043FourNames {
		stub := stubs[name]
		assert.Equal(t, int32(1), stub.calls.Load(),
			"%s runs exactly once with the box off (S-043.4 box off)", name)
	}
	for _, id := range []string{"s043-4w-upload", "s043-4w-evaluate", "s043-4w-login", "s043-4w-steps"} {
		text := toolResultText(t, provider, id)
		assert.NotContains(t, text, legacy6HeadlessRefusalSentence,
			"%s: the old headless refusal sentence must not reach the model (S-043.4 box off); got: %s", id, text)
		assert.NotContains(t, text, "nobody can answer an approval in this run",
			"%s: the old nobody-can-answer sentence must not reach the model (S-043.4 box off); got: %s", id, text)
	}
	rows := readAudit()
	for _, name := range parityS043FourNames {
		assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, name), 0,
			"%s writes no ask-denied row with the box off (S-043.4 box off)", name)
		assert.Len(t, auditRowsFor(rows, audit.EventToolAutoApproved, name), 1,
			"%s writes exactly one tool.auto_approved row with the box off (FR-027)", name)
	}
}

// TestParity_S043_4_BoxOn_EachCallAsksAndWaitsForYes — S-043.4's box-on case:
// the task's box is on. Auto is off globally; the run starts through
// ExecuteTask with ask_before_approval_steps true, so the chat of the run gets
// its stored Auto-off choice at run start. Each of the four calls raises one
// approval card, the run waits with that stub still at 0 calls while the card
// is open, and after a yes the call runs exactly once.
//
// New test replacing the old refusal expectations of
// TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody.
func TestParity_S043_4_BoxOn_EachCallAsksAndWaitsForYes(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls(parityS043Calls("s043-4b")).
		WithToolCalls([]providers.ToolCall{autoToolCall("s043-4b-claim", "goal_claim",
			`{"status":"blocked","evidence":"the four browser calls were approved by the person"}`)}).
		WithText("blocked: the four calls were approved")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn)
	legacy6AllowGoalClaim(t, al)
	stubs := installAutoStubs(t, al, "mia", parityS043FourNames)
	parityS043SetStubSchemas(stubs)
	legacy6SetS043Policies(t, al)
	answers := newLegacy6ApprovalAnswers(t)
	al.SetToolApprover(answers)

	one := 1
	tk := &task.Task{ID: "s043-4-box-on-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "checked browser calls", Prompt: "run the scheduled job",
		Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{behaviorCriterion("the page was evaluated", "browser_evaluate")}}
	require.NoError(t, json.Unmarshal([]byte(`{"ask_before_approval_steps":true}`), tk),
		"fixture: the task's Ask me before steps that need approval box is on")
	legacy6CreateTaskWithGoal(t, al, tk, tk.Criteria)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	seen := map[string]int{}
	for i := 0; i < len(parityS043FourNames); i++ {
		req := awaitLegacy6Approval(t, answers, "S-043.4 box on")
		require.Contains(t, parityS043FourNames, req.ToolName, "only one of the four browser tools asks here")
		seen[req.ToolName]++
		require.Equal(t, 1, seen[req.ToolName], "each tool raises one card, never two: %s", req.ToolName)
		require.Equal(t, int32(0), stubs[req.ToolName].calls.Load(),
			"%s has not run while its card is open (S-043.4 box on)", req.ToolName)
		<-time.After(75 * time.Millisecond)
		require.Equal(t, int32(0), stubs[req.ToolName].calls.Load(),
			"%s still has not run 75ms after its card opened: the run waits for the yes", req.ToolName)
		req.answer <- true
		require.Eventually(t, func() bool { return stubs[req.ToolName].calls.Load() == 1 },
			10*time.Second, 20*time.Millisecond,
			"%s runs exactly once after the yes (S-043.4 box on)", req.ToolName)
	}
	require.Len(t, seen, len(parityS043FourNames), "all four browser tools asked once each")
	final := waitForUnattendedRunEnd(t, al, tk.ID)
	require.NotEmpty(t, final.Status, "fixture: the task reached a terminal status")
	for _, name := range parityS043FourNames {
		assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s ran once after its yes", name)
		assert.NotContains(t, toolResultText(t, provider, "s043-4b-"+nameSuffixS043(name)),
			"nobody can answer an approval in this run",
			"%s: a task-run card is answered; the old nobody-can-answer refusal must not appear", name)
	}
}

func nameSuffixS043(name string) string {
	switch name {
	case "browser_upload_file":
		return "upload"
	case "browser_evaluate":
		return "evaluate"
	case "browser_login":
		return "login"
	case "browser_steps":
		return "steps"
	}
	return name
}

// TestParity_S043_4_ProcessScheduledAutoOff_RefusesTheFourAndAsksNobody — a
// scheduled-session turn with nobody there and Auto off, entered through
// AgentLoop.ProcessScheduled. This row is honestly NOT a real heartbeat turn:
// the product starts a workspace heartbeat only in pkg/gateway
// (ReconcileHeartbeatSchedules -> cron -> scheduledRunner -> ProcessScheduled
// on the member's main session), and pkg/agent cannot import pkg/gateway
// (import cycle). Neither pkg/agent nor pkg/heartbeat has a heartbeat-turn
// starter (pkg/heartbeat holds only TaskDrainService for queued tasks), so a
// real heartbeat cannot be started in this package's test. The four old
// expectations are unchanged, word for word: every call is refused with the
// existing headless sentence and the nobody-can-answer sentence, each writes
// one tool.policy.ask.denied row, no stub runs, and the approver is never
// consulted.
//
// New test; the old refusal expectations of
// TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody moved here.
func TestParity_S043_4_ProcessScheduledAutoOff_RefusesTheFourAndAsksNobody(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls(parityS043Calls("s043-4h")).
		WithText("blocked: nobody can approve the browser calls in this scheduled turn")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn) // Auto-approve OFF
	legacy6AllowGoalClaim(t, al)
	stubs := installAutoStubs(t, al, "mia", parityS043FourNames)
	parityS043SetStubSchemas(stubs)
	legacy6SetS043Policies(t, al)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	meta, err := al.GetSessionStore().NewScheduledSession("mia")
	require.NoError(t, err, "fixture: create the scheduled session")
	_, err = al.ProcessScheduled(context.Background(), "mia", meta.ID,
		"check the shop", "scheduled", meta.ID)
	require.NoError(t, err, "the scheduled turn completes")

	assert.Empty(t, approver.requests(), "a scheduled turn with Auto off never reaches the approver")
	for _, name := range parityS043FourNames {
		assert.Equal(t, int32(0), stubs[name].calls.Load(),
			"%s does not run in a turn nobody can answer (S-043.4 ProcessScheduled)", name)
	}
	for _, id := range []string{"s043-4h-upload", "s043-4h-evaluate", "s043-4h-login", "s043-4h-steps"} {
		text := toolResultText(t, provider, id)
		assert.Contains(t, text, legacy6HeadlessRefusalSentence,
			"%s: the existing headless refusal sentence, word for word; got: %s", id, text)
		assert.Contains(t, text, "nobody can answer an approval in this run",
			"%s: the Rule sentence names the ask policy and nobody-can-answer; got: %s", id, text)
		assert.NotContains(t, text, "is not available in this request",
			"%s: a not-offered refusal is not the S-043.4 refusal", id)
		assert.NotContains(t, text, "not registered",
			"%s: a not-registered refusal is not the S-043.4 refusal", id)
	}
	rows := readAudit()
	for _, name := range parityS043FourNames {
		assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, name), 1,
			"%s writes exactly one ask-denied audit row in the scheduled turn (S-043.4)", name)
	}
}
