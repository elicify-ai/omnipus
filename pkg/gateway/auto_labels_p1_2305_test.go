package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2305 row 1, §§1/6, S-01/S-02. The catalog is only the input universe;
// the expected verdicts come from the spec's three literal tool names.
func TestP12305BuiltinAutoLabelsExactlyThreeAsk(t *testing.T) {
	names := catalogToolNames(t)
	destructive := []string{"delete_agent", "delete_task", "delete_workspace"}
	for _, name := range append(append([]string{}, destructive...), "write_file", "send_email", "remove_secret", "set_channel_outbound") {
		require.Contains(t, names, name, "instrument: the shipped catalog includes %s", name)
	}
	table := tools.AutoApproveClassTable()
	assert.Empty(t, checkCoverage(names, table), "shipped tools with no explicit entry")
	assert.Empty(t, checkCoverage(ceilingToolNames(), table), "ceiling tools with no explicit entry")
	var asks []string
	for _, name := range names {
		if name == "bash" { // §1/§2: shell decisions depend on the command; package 2 tests them.
			continue
		}
		class := tools.AutoApproveClassOf(name).String()
		want := "runs"
		for _, ask := range destructive {
			if name == ask {
				want = "asks"
			}
		}
		assert.Equal(t, want, class, "%s's Auto label", name)
		if class == "asks" {
			asks = append(asks, name)
		}
	}
	assert.ElementsMatch(t, destructive, asks, "complete set of non-shell builtin Ask labels")
}

// Keep-green: a tool outside the shipped catalog errs on the side of asking.
func TestP12305UnlistedAutoToolAsks(t *testing.T) {
	const name = "unlisted_2305_fixture"
	require.NotContains(t, tools.AutoApproveClassTable(), name)
	assert.Equal(t, "asks", tools.AutoApproveClassOf(name).String())
	assert.False(t, tools.ClassifyAutoApprove(context.Background(), name, nil, nil).Run,
		"an unlisted tool may not execute automatically")
}

// FR-027, keep-green: an actual delete_task on Ask prompts under Auto;
// the same approval id joins exactly one question and one answer in the audit.
func TestP12305DestructiveApprovalAuditsQuestionAndAnswer(t *testing.T) {
	const id = "s01-nonexistent-fixture"
	const callID = "s01-delete"
	worker := l11263Script(l11263Call(callID, "delete_task", map[string]any{"task_id": id}), l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
	})
	_, err := h.api.taskStore.Get(id)
	require.ErrorIs(t, err, task.ErrNotFound, "the fixture can never delete a real task")
	created := h.createTask(t, "")
	require.NotNil(t, created.AgentId, "instrument: the task names its worker agent")
	require.Equal(t, l11263Agent, *created.AgentId, "instrument: the worker provider is attached to this task's agent")
	// A task turn's tool.auto_approved row carries the turn session key
	// (pkg/agent/task_executor_run.go::taskTurnSessionKey), not the transcript id.
	taskTurnSession := "agent:" + *created.AgentId + ":task:" + created.Id
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApprovalFor2181(t, runSession, "delete_task")
	assert.Equal(t, callID, entry.ToolCallID)
	assert.Equal(t, id, entry.Args["task_id"])
	h.answerApproval(t, entry, ApprovalActionDeny)
	h.awaitTaskAnswered(t, created.Id)
	h.requireOneApprovalEntryTotal(t)
	result, observed := worker.result(callID)
	require.True(t, observed)
	assert.Contains(t, result, `"error":"permission_denied"`)
	log, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, log.Close()) })
	var rows []map[string]any
	scan := bufio.NewScanner(log)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	for scan.Scan() {
		var row map[string]any
		require.NoError(t, json.Unmarshal(scan.Bytes(), &row), "real audit rows must be readable")
		rows = append(rows, row)
		assert.False(t, row["event"] == audit.EventToolAutoApproved && row["tool"] == "delete_task" && row["session_id"] == taskTurnSession,
			"a destructive call with a card must not also be audited as automatically approved")
	}
	require.NoError(t, scan.Err())
	question := q7AuditEvent(t, rows, audit.EventToolPolicyAskRequested, entry.ApprovalID)
	answer := q7AuditEvent(t, rows, audit.EventToolPolicyAskDenied, entry.ApprovalID)
	assert.Equal(t, callID, question["tool_call_id"])
	for _, fields := range []map[string]any{question, answer} {
		assert.Equal(t, "delete_task", fields["tool_name"])
		assert.Equal(t, runSession, fields["session_id"])
	}
	assert.Equal(t, "mia", answer["approver_user_id"], "the decision is the person's No, not timer or shutdown")
}
