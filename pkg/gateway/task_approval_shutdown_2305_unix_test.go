//go:build (linux || darwin) && goolm && stdjson

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func TestShutdown_WaitingTaskApprovalEndsBeforeDrainBudget(t *testing.T) {
	switch phase := os.Getenv("OMNIPUS_P62305_TEST_MODE"); phase {
	case "":
		dir := t.TempDir()
		p62305StopProcess(t, dir, "recurring_shutdown", t.Name()) // sends SIGTERM to the waiting child
		out, err := p62305Child(t, dir, "recurring_shutdown", "reboot", t.Name()).CombinedOutput()
		t.Logf("fresh boot child:\n%s", out)
		require.NoError(t, err, "fresh boot must preserve the orderly stop outcome")
		require.Contains(t, string(out), "--- PASS: "+t.Name()+" (", "the fresh boot assertions ran")
	case "run":
		runWaitingApprovalShutdown2305(t, os.Getenv("OMNIPUS_P62305_TEST_DIR"))
	case "reboot":
		checkWaitingApprovalShutdown2305(t, os.Getenv("OMNIPUS_P62305_TEST_DIR"))
	default:
		t.Fatalf("unexpected shutdown test phase %q", phase)
	}
}

func runWaitingApprovalShutdown2305(t *testing.T, dir string) {
	t.Helper()
	require.NotEmpty(t, dir)
	stopping, unregister := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer unregister()

	script := l11263Script(l11263Call(p62305CallID, "delete_task", map[string]any{"task_id": p62305Victim}), p62305PrefixStep())
	al, rs := p62305Boot(t, dir, script)
	store := agent.GetTaskStore(al)
	run := &task.Task{ID: p62305TaskID, Title: "Wait before deleting the fixture task", Prompt: "Delete the fixture target.",
		Action: task.ActionLLM, AgentID: p62305Worker, WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusInbox,
		Criteria: []task.AcceptanceCriterion{{Kind: task.KindProse, Text: "Delete only the fixture target.", Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "fixture-person"}}}}
	victim := &task.Task{ID: p62305Victim, Title: "S51 deletion target sentinel", Action: task.ActionLLM,
		AgentID: p62305Worker, WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusInbox}
	require.NoError(t, store.Create(run))
	require.NoError(t, store.Create(victim))
	require.NoError(t, rs.restAPIRef.syncTaskGoalRecord(run, true, run.Criteria, true))
	p62305Post(t, rs.restAPIRef, run.ID, "runs", http.StatusAccepted)

	h := &l11263Harness{api: rs.restAPIRef, reg: rs.restAPIRef.approvalReg}
	card := awaitRestartCard2305(t, h, script, p62305CallID)
	before, err := store.Get(run.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, before.Status)
	require.Zero(t, before.AttemptCount)
	require.Equal(t, before.SessionID, card.SessionID)
	require.Equal(t, p62305Victim, card.Args["task_id"])
	requireCrashPending2305(t, h, card.SessionID, p62305CallID, "delete_task")
	runs, err := store.ListRuns(run.ID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.True(t, runs[0].IsOpen())
	p62305AssertVictimUnchanged(t, store)
	t8WriteReplayReceipt(t, filepath.Join(dir, "ready.json"), p62305Receipt{
		PID: os.Getpid(), Attempts: before.AttemptCount, RunID: runs[0].RunID, SessionID: before.SessionID,
		TaskDir: store.Dir(), ApprovalID: card.ApprovalID,
	})

	<-stopping.Done()
	started := time.Now()
	t8StoppedServices.Store(rs, struct{}{}) // this stop is the only one; the cleanup must not repeat it
	omnipusGracefulShutdown(rs, al, script, al.GetConfig())
	// The production task drain is 30 seconds; even allowing ten seconds for
	// shutdown work, a task waiting only for approval must finish far sooner.
	require.Less(t, time.Since(started), 10*time.Second, "shutdown waited on an unanswered approval")
	require.Empty(t, h.reg.pendingApprovals(), "the stopped gateway withdrew the card")
	script.mu.Lock()
	modelSteps := script.next
	script.mu.Unlock()
	require.Equal(t, 1, modelSteps, "the worker was not asked for another step after SIGTERM")
}

func checkWaitingApprovalShutdown2305(t *testing.T, dir string) {
	t.Helper()
	before := p62305ReadReceipt(t, dir)
	require.NotEqual(t, before.PID, os.Getpid(), "the checks run in a fresh process")
	al, rs := p62305Boot(t, dir, l11263Script())
	store := agent.GetTaskStore(al)
	stored, err := store.Get(p62305TaskID)
	require.NoError(t, err)
	const reason = "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning."
	require.Equal(t, task.StatusFailed, stored.Status)
	require.Equal(t, reason, stored.Result)
	require.Equal(t, before.Attempts, stored.AttemptCount)
	require.Empty(t, stored.CancelReason, "SIGTERM was not a person's Stop")
	runs, err := store.ListRuns(stored.ID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "an ordinary Run now is not replayed")
	require.Equal(t, before.RunID, runs[0].RunID)
	require.Equal(t, before.SessionID, runs[0].SessionID)
	require.Equal(t, task.StatusFailed, runs[0].Status)
	require.Equal(t, reason, runs[0].Result)
	require.False(t, runs[0].IsOpen())
	p62305AssertVictimUnchanged(t, store)

	entries, err := al.GetSessionStore().ReadTranscript(before.SessionID)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if call.ID == p62305CallID {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "settle the original waiting row in place")
	require.Equal(t, "delete_task", calls[0].Tool)
	require.Equal(t, "denied", calls[0].Status)
	require.Equal(t, "Not run: the gateway was shutting down when the approval request was cancelled.", calls[0].Result["text"])
	require.Empty(t, rs.restAPIRef.approvalReg.pendingApprovals())
	answer := httptest.NewRecorder()
	rs.restAPIRef.HandleToolApprovals(answer, withAdminRole(httptest.NewRequest(http.MethodPost,
		"/api/v1/tool-approvals/"+before.ApprovalID, strings.NewReader(`{"action":"allow_once"}`))))
	require.Equal(t, http.StatusNotFound, answer.Code, "a Yes for the old card cannot be used after restart")
}
