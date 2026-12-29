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

// s023_6TaskRun starts one real task through ExecuteTask (box off), with the
// behavior goal pair, and waits for its terminal status.
func s023_6TaskRun(t *testing.T, al *AgentLoop, callID string) {
	t.Helper()
	one := 1
	tk := &task.Task{ID: callID + "-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "unattended browser_login", Prompt: "open my account page",
		Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{behaviorCriterion("the login was loaded", "browser_login")}}
	legacy6CreateTaskWithGoal(t, al, tk, tk.Criteria)
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	_ = waitForUnattendedRunEnd(t, al, tk.ID)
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
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn) // Auto-approve OFF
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
	assert.NotContains(t, text, "nobody can answer an approval in this run",
		"(a) box off: the old nobody-can-answer refusal must not reach the model; got: %s", text)
	assert.NotContains(t, text, legacy6HeadlessRefusalSentence,
		"(a) box off: the old headless refusal must not reach the model; got: %s", text)
	assert.Equal(t, int32(1), stubs["browser_login"].calls.Load(),
		"(a) the box-off task run loads browser_login without a card")
	assert.Empty(t, approver.requests(), "(a) nobody is asked in a box-off task run")

	// (c) "allow": the same task run loads without Auto-approve.
	s023_6LoginPolicy(t, al, config.ToolPolicyAllow)
	s023_6TaskRun(t, al, "s023-6c")
	assert.Equal(t, int32(2), stubs["browser_login"].calls.Load(),
		"(c) the allow run loads on the same stub: one from (a), one from (c)")
	assert.Empty(t, approver.requests(), "(c) an allow never asks")

	rows := readAudit()
	assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, "browser_login"), 0,
		"(a) and (c) write no ask-denied audit row when the box is off")

	// Run (b) on its own loop: "ask" WITH Auto-approve goes through.
	providerB := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6b", "browser_login", loadArgs)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6b-claim", "goal_claim",
			`{"status":"blocked","evidence":"the login load finished"}`)}).
		WithText("done")
	alB := newAutoTestLoop(t, providerB, true, parityS043BrowserOn) // Auto-approve ON
	legacy6AllowGoalClaim(t, alB)
	stubsB := installAutoStubs(t, alB, "mia", []string{"browser_login"})
	parityS043SetStubSchemas(stubsB)
	approverB := &autoRecordingApprover{approve: true}
	alB.SetToolApprover(approverB)
	s023_6LoginPolicy(t, alB, config.ToolPolicyAsk)
	s023_6TaskRun(t, alB, "s023-6b")
	assert.Equal(t, int32(1), stubsB["browser_login"].calls.Load(),
		"(b) Auto-approve decides the ask itself in a box-off task run")
	assert.Empty(t, approverB.requests(), "(b) nobody is asked with Auto-approve on")
}
