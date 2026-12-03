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
