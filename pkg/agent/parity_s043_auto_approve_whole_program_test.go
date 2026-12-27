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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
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
// final parameter objects (build/texts/TEXTS-DRAFT-2-accepted.md, checked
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
// the tool body), and the pin proves the decision travelled the Auto path.
//
// Fails today because the classifier sends all four to the approver:
// browser_upload_file and browser_evaluate are class AutoAsks, and
// browser_login/browser_steps have no entry at all (the zero value asks).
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
		assert.True(t, stub.pinned.Load(), "%s carries the pinned Auto decision", name)
	}
}

// The browser tools are discovery tools (ADR-090), offered only after
// ToolSearch loads them: the scripted agent's FIRST step in these tests is
// the ToolSearch call that loads the four names, as a real agent takes —
// without it the calls die as "not among the tools offered" and never reach
// the permission layer these tests exist to exercise (found in the
// developer's 08-joined-1.log run).

// TestParity_S043_3_AutoApproveOn_RealToolsRegisteredAndNobodyAsked: the
// same run against the REAL catalog — no stubs. The script loads the four
// names with ToolSearch first (as a real agent does), then calls them. The
// four tools must be registered on the agent (callable at all), reach the
// tool layer (never refused as not offered), and never be permission-refused
// or shown to the person. A tool's own execution failure (no page open,
// unknown file) is the tool layer's business and is not asserted here.
//
// Fails today: browser_upload_file is implemented but held back from
// registration, and browser_login/browser_steps do not exist yet.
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
			t.Errorf("the real %q is not registered on the agent; FR-043 needs it callable (upload is held back today, browser_login/browser_steps do not exist yet)", name)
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

// TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody: the same
// three (plus page scripts) on "ask", Auto-approve OFF, a task run — the run
// a schedule starts. Every call is refused at once with the existing
// permission refusal, the approver is never consulted, and each refusal
// writes its tool.policy.ask.denied audit row. The task-store Failed
// disposition that follows the blocked report is the existing #1263 R4
// mechanism (FR-043: "ends as today") and is scenario S-051.2's subject.
//
// The sentence: the existing text counts,
// not the spec row's wording. This run classifies as a headless scheduled
// run (turn_attendance.go keeps autoDenyHeadlessReason for scheduled runs),
// so the expected refusal is tool_denial.go's headless sentence — "This is a
// headless scheduled run …" — with the per-call Rule sentence naming the ask
// policy and nobody-can-answer. Refused, nothing done, task ends Failed:
// unchanged.
func TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["browser_upload_file","browser_evaluate","browser_login","browser_steps"]}`).
		WithToolCalls(parityS043Calls("s043-4")).
		WithText("blocked: the browser calls need an approval nobody can give here")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn) // Auto-approve OFF
	parityS043SetAskPolicies(t, al)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	// A REAL task run, exactly as production dispatch mints it
	// (task_executor.go::createTaskSessionSync): the task record first, then
	// the session WITH its durable lifecycle record — the attendance
	// classification reads that record, so a bare session.NewSession task
	// session (no record) classified as a plain headless run and produced
	// the headless refusal text instead of the task-run one. "test-harness-default"
	// is the workspace the
	// fixture seeds mia's membership in (test_helpers_test.go).
	taskStore := GetTaskStore(al)
	require.NotNil(t, taskStore, "test setup: the loop must expose its task store")
	tk := &task.Task{ID: "s043-4-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "unattended browser calls", Status: task.StatusNext}
	require.NoError(t, taskStore.Create(tk), "fixture: create the task record")
	taskSessionID, err := al.taskExecutor.createTaskSessionSync(tk)
	require.NoError(t, err, "fixture: mint the task session as production dispatch does")
	require.NotEmpty(t, taskSessionID)

	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	_, err = al.processTaskDirect(ctx, "mia", "run the scheduled job", "s043-4-task", taskSessionID)
	require.NoError(t, err)

	assert.Empty(t, approver.requests(), "an unattended run never reaches the approver")

	// The fixed refusal for each call: the
	// existing sentence counts — this run classifies as a headless scheduled
	// run, so the model gets tool_denial.go's autoDenyHeadlessReason
	// ModelMessage ("This is a headless scheduled run with no operator
	// available to approve ask-policy tools. Do not retry; stop and report
	// the blocker."), followed by the per-call detail whose Rule sentence
	// names the ask policy and nobody-can-answer. The negative guards make
	// the distinction load-bearing: a "not offered" or "not registered"
	// refusal must NEVER count as the permission refusal.
	for _, id := range []string{"s043-4-upload", "s043-4-evaluate", "s043-4-login", "s043-4-steps"} {
		text := toolResultText(t, provider, id)
		assert.Contains(t, text,
			"This is a headless scheduled run with no operator available to approve ask-policy tools. "+
				"Do not retry; stop and report the blocker.",
			"%s: the existing headless refusal sentence, word for word, got: %s", id, text)
		assert.Contains(t, text, "nobody can answer an approval in this run",
			"%s: the Rule sentence names the ask policy and nobody-can-answer — the permission part of the refusal", id)
		assert.NotContains(t, text, "is not available in this request",
			"%s: a not-offered refusal is not the S-043.4 refusal (ToolSearch loaded the names first)", id)
		assert.NotContains(t, text, "not registered",
			"%s: a not-registered refusal is not the S-043.4 refusal", id)
	}

	// Each refusal writes exactly one tool.policy.ask.denied row, whichever
	// refusal-reason variant the attendance classification chose
	// (emitTaskRunAutoDenyAudit's machinery).
	rows := readAudit()
	for _, name := range parityS043FourNames {
		assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, name), 1,
			"%s writes exactly one ask-denied audit row in the task run (S-043.4)", name)
	}
}
