// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s023_unattended_login_test.go — S-023.6's three runs on a real task
// run (the S-043.4 fixture): browser_login on "ask" without Auto-approve is
// refused with the fixed unattended text and nothing runs; on "ask" WITH
// Auto-approve and on "allow" the call goes through, and nobody is asked in
// any of the three.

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

// s023_6TaskRun mints a real task session and runs one browser_login load in
// it, the way production dispatch does (task_executor.createTaskSessionSync).
func s023_6TaskRun(t *testing.T, al *AgentLoop, callID string) {
	t.Helper()
	taskStore := GetTaskStore(al)
	require.NotNil(t, taskStore, "test setup: the loop must expose its task store")
	tk := &task.Task{ID: callID + "-task", AgentID: "mia", WorkspaceID: "test-harness-default",
		Title: "unattended browser_login", Status: task.StatusNext}
	require.NoError(t, taskStore.Create(tk), "fixture: create the task record")
	sessionID, err := al.taskExecutor.createTaskSessionSync(tk)
	require.NoError(t, err, "fixture: mint the task session")
	require.NotEmpty(t, sessionID)
	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	_, err = al.processTaskDirect(ctx, "mia", "open my account page", callID+"-task", sessionID)
	require.NoError(t, err)
}

// s023_6LoginPolicy sets only browser_login's policy for mia.
func s023_6LoginPolicy(t *testing.T, al *AgentLoop, policy config.ToolPolicy) {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"browser_login": policy,
	}})
}

// TestParity_S023_6_UnattendedRun_BrowserLoginPolicies — the three runs.
func TestParity_S023_6_UnattendedRun_BrowserLoginPolicies(t *testing.T) {
	const loadArgs = `{"action":"load","name":"shop"}`

	// Runs (a) and (c) share the Auto-approve-OFF loop: ask refuses, allow
	// goes through anyway.
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6a", "browser_login", loadArgs)}).
		WithText("blocked").
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6c", "browser_login", loadArgs)}).
		WithText("done")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn) // Auto-approve OFF
	stubs := installAutoStubs(t, al, "mia", []string{"browser_login"})
	parityS043SetStubSchemas(stubs)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	// (a) "ask" without Auto-approve: the fixed unattended refusal, nothing
	// runs, nobody is asked, one ask-denied audit row.
	s023_6LoginPolicy(t, al, config.ToolPolicyAsk)
	s023_6TaskRun(t, al, "s023-6a")
	text := toolResultText(t, provider, "s023-6a")
	// The unattended ask refusal reaches the model. Which existing sentence
	// the classification renders (the task-plan or the headless row of
	// tool_denial.go) is S-043.4's ruled subject — "the existing text
	// counts"; this fixture IS the S-043.4 fixture, and both
	// rows carry the same per-call Rule sentence, so that is the pinned part
	// here.
	assert.Contains(t, text, "nobody can answer an approval in this run",
		"(a) the unattended ask refusal reaches the model — the Rule sentence both denial rows carry")
	assert.NotContains(t, text, "not registered", "(a) a not-registered refusal is not the permission refusal")
	assert.Equal(t, int32(0), stubs["browser_login"].calls.Load(), "(a) nothing was loaded")
	assert.Empty(t, approver.requests(), "(a) nobody is asked in an unattended run")
	rows := readAudit()
	assert.Len(t, auditRowsFor(rows, audit.EventToolPolicyAskDenied, "browser_login"), 1,
		"(a) exactly one ask-denied audit row (S-043.4's machinery, S-023.6's row)")

	// (c) "allow": the same unattended run goes through without Auto-approve.
	s023_6LoginPolicy(t, al, config.ToolPolicyAllow)
	s023_6TaskRun(t, al, "s023-6c")
	assert.Equal(t, int32(1), stubs["browser_login"].calls.Load(), "(c) the allow run loads")
	assert.Empty(t, approver.requests(), "(c) an allow never asks")

	// Run (b) on its own loop: "ask" WITH Auto-approve goes through.
	providerB := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s023-6b", "browser_login", loadArgs)}).
		WithText("done")
	alB := newAutoTestLoop(t, providerB, true, parityS043BrowserOn) // Auto-approve ON
	stubsB := installAutoStubs(t, alB, "mia", []string{"browser_login"})
	parityS043SetStubSchemas(stubsB)
	approverB := &autoRecordingApprover{approve: true}
	alB.SetToolApprover(approverB)
	s023_6LoginPolicy(t, alB, config.ToolPolicyAsk)
	s023_6TaskRun(t, alB, "s023-6b")
	assert.Equal(t, int32(1), stubsB["browser_login"].calls.Load(),
		"(b) Auto-approve decides the ask itself in an unattended run")
	assert.Empty(t, approverB.requests(), "(b) nobody is asked with Auto-approve on")
}
