// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

// ho3FailedAnswerWorker fakes only the model edge. The original task call
// still blocks until the redirect's own Stop cancels it. Later calls are
// recorded by the existing fixture, but fail instead of returning its claim.
// A plain sentinel, not a network/timeout/cancellation error, makes this a
// failed answering turn rather than a second Stop or a provider retry case.
type ho3FailedAnswerWorker struct {
	*ho3Worker
	failure  error
	failures atomic.Int32
}

func (w *ho3FailedAnswerWorker) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	_, err := w.ho3Worker.Chat(ctx, msgs, defs, model, options)
	if err != nil {
		return nil, err // preserve the first call's real context cancellation
	}
	w.failures.Add(1)
	return nil, w.failure
}

// Q1 A in the CA's 2026-12-06 redirect-ends-task-goal ruling owns this
// ending: after the one answering turn, "the task ends exactly as a Stop
// ends it (same status, same stop reason, no try used, no judge round, no
// restart)". US-1 acceptance 2 / FR-008 / HO-3 supply the task redirect.
// The rule does not depend on a successful answer. A real plain Stop, not
// the current implementation's output or copied constants, supplies the
// ending oracle. Cancellation of the answering turn is a separate CA gap.
func TestHO3_FailedRedirectAnswerEndsAsThePlainStopControl(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	answerFailure := errors.New("HO3 sentinel: answering instruction unsuccessful")
	require.NotEqual(t, CodeTurnCanceled, TranslateTurnError(answerFailure).Code,
		"fixture guard: the answering failure is not cancellation; no new Stop is sent")
	worker := &ho3FailedAnswerWorker{ho3Worker: newHO3Worker(), failure: answerFailure}
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused after a failed redirect answer"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // before execution or redirect can spend a goal try

	ho3StartRedirectedTask(t, al, worker.ho3Worker, tk)
	answerMessages := worker.awaitCall(t, 2, 20*time.Second) // original task call + exactly one answering call (FR-008)
	lastUser := -1
	for i, m := range answerMessages {
		// The runtime time-tail is not the person's conversation message.
		if m.Role == "user" && !strings.HasPrefix(strings.TrimSpace(m.Content), "## Current Time") {
			lastUser = i
		}
	}
	require.NotEqual(t, -1, lastUser, "fixture guard: the failed answering call has a real user message")
	require.Equal(t, ho3RedirectInstruction, strings.TrimSpace(answerMessages[lastUser].Content),
		"HO-3 / FR-008: the failed answering call is for the person's redirect instruction")

	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, int32(1), worker.failures.Load(),
		"fixture guard: exactly the one answering model call returned the sentinel failure")
	require.Equal(t, 2, worker.callCount(),
		"Q1 A / FR-008: original task call plus one failed answering call; no goal-loop restart")
}
