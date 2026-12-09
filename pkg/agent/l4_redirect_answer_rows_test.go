package agent

// L4 / #2043 row oracles, fixed before running the product:
// - CA 7 Dec 12:42Z Q-B: a non-cancelled failed answering turn writes the
//   existing "Task execution failed: ..." row, then the held-Stop ending.
// - CA MC A: cancellation alone keeps the original held-Stop ending, not a
//   failed-turn row (the cancelled-answer regressions cover accepted actions).
// - CA 7 Dec 13:57Z, quoted in the lead's amended r11 brief, coordination
//   e6a1cf7d: an iteration-limit answer keeps ONLY the engine system notice,
//   with no assistant copy of its text and no extra failure row; Q1 A ending.
//   ADR-066 FR-032 requires one visible terminal outcome. The exact notice
//   bytes are tool-iteration-limit-spec.md, "Tool-limit message"; the existing
//   specToolLimitMessage fixture is independently transcribed from that spec.
//
// Only the provider edge is scripted. Engine, Stop, redirect, executor,
// lifecycle, task/goal/session stores, and transcript writers stay real.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func l4RowsFailedRedirect(t *testing.T, answerFailure error) []session.TranscriptEntry {
	t.Helper()
	control := ho3PlainStopEndingControl(t)
	worker := &ho3FailedAnswerWorker{ho3Worker: newHO3Worker(), failure: answerFailure}
	al, ji := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused in X4"}
	ji.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round
	sid := ho3StartRedirectedTask(t, al, worker.ho3Worker, tk)
	answer := worker.awaitCall(t, 2, 20*time.Second)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found, "X4 arrange: the answering call carries a real instruction")
	require.Equal(t, ho3RedirectInstruction, instruction, "X4 / FR-008: the failed call answers the redirect")
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, int32(1), worker.failures.Load(), "X4 arrange: one answering failure from the model edge")
	require.Equal(t, 2, worker.callCount(), "X4 / Q1 A: original run plus one answering call, no restart")
	waitForGoalOutcomeEntry(t, al.GetSessionStore(), sid)
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "X4: read the durable chat after the held-Stop ending")
	return entries
}

func TestL4AnswerRows_NonCancelledFailureIsShownOnceBeforeTheHeldStopEnding(t *testing.T) {
	entries := l4RowsFailedRedirect(t, errors.New("L4 X4 sentinel: answering instruction unsuccessful"))
	failureIndexes, outcomeIndex := []int{}, -1
	for i, entry := range entries {
		if strings.HasPrefix(strings.TrimSpace(entry.Content), "Task execution failed: ") {
			failureIndexes = append(failureIndexes, i)
		}
		if entry.SystemSubtype == session.SystemSubtypeGoalOutcome {
			outcomeIndex = i
		}
	}
	require.Equal(t, 1, len(failureIndexes),
		"X4 / CA Q-B: a non-cancelled failed answering turn writes exactly one Task execution failed row")
	require.Greater(t, outcomeIndex, failureIndexes[0],
		"X4 / CA Q-B: the failure row is kept before the held-Stop goal ending")
}

func TestL4AnswerRows_CancelledAnswerHasNoFailureRow(t *testing.T) {
	entries := l4RowsFailedRedirect(t, context.Canceled) // no later accepted action: MC A bullet 3
	failures := 0
	for _, entry := range entries {
		if strings.HasPrefix(strings.TrimSpace(entry.Content), "Task execution failed") {
			failures++
		}
	}
	require.Equal(t, 0, failures,
		"X4 / CA MC A: a cancelled answering turn is not shown as Task execution failed")
}

// The first call is held by the existing reWorker until the redirect's real
// Stop. Each answering call requests a real, harmless tool instead of claiming
// the old goal, so the real engine reaches the configured two-step ceiling.
// Two is a small valid configured limit, not a guessed production default.
type l4RowsLimitWorker struct{ *reWorker }

func (w *l4RowsLimitWorker) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	_, err := w.reWorker.Chat(ctx, msgs, defs, model, options)
	if err != nil {
		return nil, err
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: fmt.Sprintf("l4-answer-limit-%d", w.callCount()), Type: "function",
		Name: "tool_limit_test_tool", Arguments: map[string]any{"value": "L4 limit input"},
	}}}, nil
}

func TestL4AnswerRows_IterationLimitKeepsOnlyTheOneSystemNoticeThenHeldStop(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	worker := &l4RowsLimitWorker{reWorker: newREWorker(0)}
	al, ji := newGoalLoopTestLoop(t, worker, func(cfg *config.Config) {
		cfg.Agents.Defaults.MaxToolIterations = 2
		cfg.Sandbox.ToolPolicies["tool_limit_test_tool"] = "allow"
	})
	ho3WireTaskRedirectDeps(t, al)
	al.RegisterTool(&toolLimitTestTool{})
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused at the redirect answering ceiling"}
	ji.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	sid := running.SessionID
	require.NotEmpty(t, sid)
	require.NoError(t, al.RedirectSteeredSession(context.Background(), sid,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3RedirectInstruction))
	answer := worker.awaitCall(t, 2, 20*time.Second)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found)
	require.Equal(t, ho3RedirectInstruction, instruction, "limit arrange: this is the redirect's answering turn")
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, 3, worker.callCount(), "limit arrange: original call plus two tool-step calls in the one answer")
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	notices, assistantCopies, failures := 0, 0, 0
	for _, entry := range entries {
		if entry.Content == specToolLimitMessage && entry.Type == session.EntryTypeSystem && entry.Role == "system" {
			notices++
		}
		if entry.Role == "assistant" && strings.Contains(entry.Content, specToolLimitMessage) {
			assistantCopies++
		}
		if strings.HasPrefix(strings.TrimSpace(entry.Content), "Task execution failed") {
			failures++
		}
	}
	require.Equal(t, 1, notices, "LIMIT / CA 13:57Z / ADR-066 FR-032: exactly one engine system notice")
	require.Equal(t, 0, assistantCopies,
		"LIMIT / CA 13:57Z / ADR-066 FR-032: no assistant copy of the iteration-limit system notice")
	require.Equal(t, 0, failures,
		"LIMIT / CA 13:57Z / ADR-066 FR-032: no extra Task execution failed row over the limit notice")
}
