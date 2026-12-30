// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s023_unattended_login_test.go: S-023.6 three runs on a real task
// run through ExecuteTask. With the task box off and Auto off, the task run
// behaves as Auto on: browser_login on "ask" loads without a card; on "allow"
// it loads without a card; with Auto on it loads without a card. Nobody is
// asked in any of the three, and no ask-denied row is written.

import (
	"context"
	"encoding/json"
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

// s023_6StartTask starts one scheduled task with the specified stored box.
func s023_6StartTask(t *testing.T, al *AgentLoop, callID string, checked bool) string {
	t.Helper()
	one := 1
	tk := &task.Task{ID: callID + "-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "unattended browser_login", Prompt: "open my account page",
		Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{behaviorCriterion("the login was loaded", "browser_login")}}
	if checked {
		require.NoError(t, json.Unmarshal([]byte(`{"ask_before_approval_steps":true}`), tk))
	}
	legacy6CreateTaskWithGoal(t, al, tk, tk.Criteria)
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	return tk.ID
}

func s023_6TaskRun(t *testing.T, al *AgentLoop, callID string) {
	t.Helper()
	id := s023_6StartTask(t, al, callID, false)
	waitForUnattendedRunEnd(t, al, id)
	requireLegacy6ScheduledRun(t, al, id)
}

// s023_6LoginPolicy sets browser_login to policy and keeps goal_claim allowed
// for the real task run.
func s023_6LoginPolicy(t *testing.T, al *AgentLoop, policy config.ToolPolicy) {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"goal_claim":    config.ToolPolicyAllow,
		"browser_login": policy,
	}})
}

// TestParity_S023_6_UnattendedRun_BrowserLoginPolicies: the three runs.
func TestParity_S023_6_UnattendedRun_BrowserLoginPolicies(t *testing.T) {
	const loadArgs = `{"action":"load","name":"shop"}`

	// Runs (a) and (c) share the Auto-approve-OFF loop: ask loads with the
	// box off, allow loads too.
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6a", "browser_login", loadArgs)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6a-claim", "goal_claim",
			`{"status":"blocked","evidence":"the login load finished"}`)}).
		WithText("blocked").
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6c", "browser_login", loadArgs)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6c-claim", "goal_claim",
			`{"status":"blocked","evidence":"the login load finished"}`)}).
		WithText("done")
	al := newLegacy6ScheduledLoop(t, provider, false) // Global Auto OFF
	legacy6AllowGoalClaim(t, al)
	stubs := installAutoStubs(t, al, "mia", []string{"browser_login"})
	parityS043SetStubSchemas(stubs)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	// (a) "ask" without Auto-approve, box off: loads, no card, no refusal.
	s023_6LoginPolicy(t, al, config.ToolPolicyAsk)
	s023_6TaskRun(t, al, "s023-6a")
	text := toolResultText(t, provider, "s023-6a")
	require.Equal(t, "[UNTRUSTED_CONTENT]\nstub browser_login ran\n[/UNTRUSTED_CONTENT]", text)
	assert.NotContains(t, text, "nobody can answer an approval in this run",
		"(a) box off: the old nobody-can-answer refusal must not reach the model; got: %s", text)
	assert.NotContains(t, text, legacy6HeadlessRefusalSentence,
		"(a) box off: the old headless refusal must not reach the model; got: %s", text)
	assert.Equal(t, int32(1), stubs["browser_login"].calls.Load(),
		"(a) the box-off task run loads browser_login without a card")
	assert.Empty(t, approver.requests(), "(a) nobody is asked in a box-off task run")

	// (c) "allow": the same task run loads without Auto-approve.
	s023_6LoginPolicy(t, al, config.ToolPolicyAllow)
	approverC := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approverC)
	s023_6TaskRun(t, al, "s023-6c")
	require.Equal(t, "[UNTRUSTED_CONTENT]\nstub browser_login ran\n[/UNTRUSTED_CONTENT]", toolResultText(t, provider, "s023-6c"))
	assert.Equal(t, int32(2), stubs["browser_login"].calls.Load(),
		"(c) the allow run loads on the same stub: one from (a), one from (c)")
	assert.Empty(t, approverC.requests(), "(c) this run on allow never asks")

	rows := readAudit()
	assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, "browser_login"), 0,
		"(a) and (c) write no ask-denied audit row when the box is off")

	// Run (b) on its own loop: "ask" WITH Auto-approve goes through.
	providerB := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6b", "browser_login", loadArgs)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6b-claim", "goal_claim",
			`{"status":"blocked","evidence":"the login load finished"}`)}).
		WithText("done")
	alB := newLegacy6ScheduledLoop(t, providerB, true) // Global Auto ON
	legacy6AllowGoalClaim(t, alB)
	stubsB := installAutoStubs(t, alB, "mia", []string{"browser_login"})
	parityS043SetStubSchemas(stubsB)
	approverB := &autoRecordingApprover{approve: true}
	alB.SetToolApprover(approverB)
	s023_6LoginPolicy(t, alB, config.ToolPolicyAsk)
	s023_6TaskRun(t, alB, "s023-6b")
	require.Equal(t, "[UNTRUSTED_CONTENT]\nstub browser_login ran\n[/UNTRUSTED_CONTENT]", toolResultText(t, providerB, "s023-6b"))
	assert.Equal(t, int32(1), stubsB["browser_login"].calls.Load(),
		"(b) Auto-approve decides the ask itself in a box-off task run")
	assert.Empty(t, approverB.requests(), "(b) nobody is asked with Auto-approve on")

	t.Run("checked task waits before loading an Ask login", func(t *testing.T) {
		const loadID = "s023-6-checked"
		provider := testutil.NewScenario().
			WithToolCalls([]providers.ToolCall{autoToolCall(loadID, "browser_login", loadArgs)}).
			WithToolCalls([]providers.ToolCall{autoToolCall(loadID+"-claim", "goal_claim",
				`{"status":"blocked","evidence":"the approved login load finished"}`)}).
			WithText("blocked")
		al := newLegacy6ScheduledLoop(t, provider, true)
		legacy6AllowGoalClaim(t, al)
		stubs := installAutoStubs(t, al, "mia", []string{"browser_login"})
		parityS043SetStubSchemas(stubs)
		s023_6LoginPolicy(t, al, config.ToolPolicyAsk)
		answers := newLegacy6ApprovalAnswers(t)
		al.SetToolApprover(answers)
		id := s023_6StartTask(t, al, loadID, true)
		req := awaitLegacy6Approval(t, answers, "S-023.6 checked task")
		require.Equal(t, loadID, req.ToolCallID)
		require.Equal(t, "browser_login", req.ToolName)
		require.Equal(t, "load", req.Args["action"])
		require.Equal(t, "shop", req.Args["name"])
		require.Equal(t, requireLegacy6ScheduledRun(t, al, id), req.SessionID)
		require.Zero(t, stubs["browser_login"].calls.Load(), "no load while the approval is open")
		req.answer <- true
		waitForUnattendedRunEnd(t, al, id)
		require.EqualValues(t, 1, stubs["browser_login"].calls.Load())
		require.Equal(t, "[UNTRUSTED_CONTENT]\nstub browser_login ran\n[/UNTRUSTED_CONTENT]", toolResultText(t, provider, loadID))
		require.Empty(t, answers.requests, "exactly one approval for this load")
	})
}
