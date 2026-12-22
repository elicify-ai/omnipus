// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1999 — a completed external-worker task's answer shows twice after a
// reload of the task chat ("two near-identical answer rows"; seen in hands-on
// UAT row OC-1899-3 on 6993c9495, which IS an ancestor of this release head).
//
// Oracle: the issue's expected — "one answer row per completed run, live and
// after a reload". What a reload serves is the task chat session's stored
// transcript, so this probe drives the REAL path (TaskExecutor.ExecuteTask →
// external-CLI worker via the fake driver → Judge → done) on the release
// head and counts the chat-visible assistant entries carrying the answer's
// substance. The issue's own hypothesis ("stored twice, once as the worker's
// row and once as the task-result row") is what this instrument detects: the
// worker's streamed row persists the answer text, so any second row that
// re-states it (a task-result row) makes the count two. If the count is one
// on this release head, the defect is not reproducible here and the issue
// says so with this run as evidence.
//
// The answer text mirrors the recorded worker shape: the substance, then the
// ADR-052 evidence line the claim is read from, then the TASK_STATUS marker.
// The evidence line lives INSIDE the answer, so both hypothesised rows
// contain it; the count therefore sees either shape of the duplication.
import (
	"context"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestTaskChat1999_CompletedRunAnswerAppearsOnce(t *testing.T) {
	provider := &countingProvider{}
	al, _ := newExternalCLITaskTestLoop(t, provider)

	fr, restore := withFakeDriver(t)
	defer restore()

	const answerSubstance = "The 1999 report is ready for review."
	const evidenceLine = "the 1999 report is ready for review"

	go func() {
		require.NoError(t, fr.InjectEvent(runner.RunEvent{
			Kind: runner.EventKindOutput,
			Output: &runner.OutputEvent{
				Text: answerSubstance + "\n[goal:evidence] " + evidenceLine + "\nTASK_STATUS: success",
			},
		}))
		require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
		fr.Cancel()
	}()

	tk := &task.Task{
		Title:       "1999 external worker answer",
		Prompt:      "produce the 1999 report",
		Action:      task.ActionLLM,
		AgentID:     "ext-agent",
		Priority:    3,
		WorkspaceID: "default",
		Status:      task.StatusNext,
	}
	require.NoError(t, al.taskStore.Create(tk))
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))

	final := waitTaskTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status, "fixture: the run completed (result: %s)", final.Result)
	require.NotEmpty(t, final.SessionID, "fixture: the run session (the task chat) is recorded on the task")

	entries, err := al.GetSessionStore().ReadTranscript(final.SessionID)
	require.NoError(t, err)
	dupes := []string{}
	for _, e := range entries {
		chatVisible := e.ViewMembership == "" || e.ViewMembership == "both" || e.ViewMembership == "chat"
		if e.Role == "assistant" && chatVisible && strings.Contains(e.Content, evidenceLine) {
			dupes = append(dupes, e.Content)
		}
	}
	require.Len(t, dupes, 1,
		"#1999: a completed run's answer must appear as ONE row per run (got %d chat-visible assistant rows restating it: %q) — after a reload the task chat shows the answer twice",
		len(dupes), dupes)
}

// TestTaskChat1999Probe_NativeTaskTurnAnswerRowCount is a FACT-FINDING probe,
// not a required-behaviour pin (team-lead 18:5xZ, CA ruling 46d467c): it shows
// whether a NATIVE task turn (processTaskDirect → runAgentLoop → the agent's
// own provider, completion through a goal_claim the Judge upholds — ADR-043
// §8) stores its answer once or twice in the task chat transcript. The
// external-CLI path is pinned above (one row per answer); this probe only
// REPORTS the native path's row count via t.Logf, so the lead knows whether
// the same duplication exists there. If the count is two, that is reported as
// a known issue for the lead, never pinned as required behaviour.
//
// The instrument sees either shape: the worker's scripted final text carries
// the answer substance, and any second row that restates the answer (a
// task-result row) contains it too. The only hard assertions are the
// fixture's: the run completed through the real dispatch, the task chat is
// recorded, and the probe saw the answer at least once (a probe that saw
// zero rows would prove nothing).
func TestTaskChat1999Probe_NativeTaskTurnAnswerRowCount(t *testing.T) {
	const answerSubstance = "The 1999 native report is ready for review."
	al := newNativeTaskCompletionTestLoop(t, newClaimingWorker(workerTurn{
		claim:    tools.GoalClaimStatusMet,
		evidence: "the 1999 native report is verified",
		content:  answerSubstance,
	}))
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "1999 native probe")

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	final := waitForCompletionContractTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status, "fixture: the native run completed (result: %s)", final.Result)
	require.NotEmpty(t, final.SessionID, "fixture: the run session (the task chat) is recorded on the task")

	entries, err := al.GetSessionStore().ReadTranscript(final.SessionID)
	require.NoError(t, err)
	rows := []string{}
	for _, e := range entries {
		chatVisible := e.ViewMembership == "" || e.ViewMembership == "both" || e.ViewMembership == "chat"
		if e.Role == "assistant" && chatVisible && strings.Contains(e.Content, answerSubstance) {
			rows = append(rows, e.Content)
		}
	}
	require.NotEmpty(t, rows, "instrument: the probe saw the native answer at least once — the count below is meaningful")
	t.Logf("#1999 native probe: %d chat-visible assistant row(s) restate the answer; contents: %q",
		len(rows), rows)
}
