// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R2-T5 (be-report.md Round 2, R2-T5; the observation seam is BE commit
// 12f3461b4's taskExternalTurnStarted): an external-CLI task invocation that
// a steer continuation superseded NEVER reaches the done call — the first
// invocation's capture ends with zero Finalize calls — and exactly ONE done
// is sent, by the resumed invocation's capture.
//
// Oracle: the be-report R2-T5 row ("no done between the first and the
// resumed invocation, exactly one at the end"), never this code.
//
// Arrange: the BE's own U10b fixture (u10bTaskFixture + taskSteerDriver —
// Run blocks until its context ends and emits no text, so no bus streamer
// can replace the captures; Resume answers), the seam binding a fresh
// r2DoneCapture to EVERY invocation's turn (resume=false first, true after
// the steer), the steer delivered while the run holds, and the run observed
// to its end.
//
// Red proof: structurally impossible below 12f3461b4 — the test must
// reference the seam variable to arrange at all, and that variable exists
// only from 12f3461b4 (its parent 9fc9e8118 lacks it, as does every earlier
// proof parent). The red-family evidence for the done call this test pins is
// the R2 batch's run at 3a056d1ed^ (ta/r2-red-parent2.log: every done-
// emission test red, got 0). Recorded here per the lead's BLOCKED rule
// instead of a fake red.
import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

// r2t5Seam records every external-CLI invocation the production loop starts
// and binds each one its own done capture (the observation the U10b flow
// could not do before the seam).
type r2t5Seam struct {
	mu       sync.Mutex
	captures []*r2DoneCapture
	resumes  []bool
}

func (s *r2t5Seam) record(ts *turnState, resume bool) {
	c := &r2DoneCapture{}
	ts.setLastStreamer(c)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.captures = append(s.captures, c)
	s.resumes = append(s.resumes, resume)
}

func (s *r2t5Seam) snapshot() ([]*r2DoneCapture, []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*r2DoneCapture(nil), s.captures...), append([]bool(nil), s.resumes...)
}

func TestR2T5_SteerContinuationSendsNoDoneUntilTheEnd(t *testing.T) {
	al, agent, d := u10bTaskFixture(t)
	seam := &r2t5Seam{}
	taskExternalTurnStarted = seam.record
	t.Cleanup(func() { taskExternalTurnStarted = nil })

	done := make(chan taskRunResult, 1)
	go func() {
		resp, err := al.processTaskDirectExternalCLI(context.Background(), agent, u10bTaskInput, "task-key", u10bTaskChat, 0)
		done <- taskRunResult{resp, err}
	}()
	select {
	case <-d.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the external task run never started")
	}

	// The first invocation's capture is bound before the steer lands.
	require.Eventually(t, func() bool {
		captures, _ := seam.snapshot()
		return len(captures) == 1
	}, 5*time.Second, 10*time.Millisecond,
		"R2-T5 arrange: the first invocation's capture is bound")

	_, err := al.DeliverExternalCLIInstruction(context.Background(), u10bTaskChat, u10bAgentID,
		providers.Message{Role: "user", Content: "focus on the failing test"}, "")
	require.NoError(t, err, "the live external task run must accept the steer")

	select {
	case r := <-done:
		require.NoError(t, r.err, "the resumed run completes")
	case <-time.After(15 * time.Second):
		t.Fatal("the task loop never resumed after the steer interrupt")
	}

	captures, resumes := seam.snapshot()
	require.Equal(t, []bool{false, true}, resumes,
		"R2-T5 arrange: exactly two invocations — the first, then the steer continuation")
	require.Len(t, captures, 2, "R2-T5 arrange: one capture per invocation")

	captures[0].mu.Lock()
	firstFinals := captures[0].finalizeCalled
	captures[0].mu.Unlock()
	require.Equal(t, 0, firstFinals,
		"R2-T5: the superseded first invocation never reaches the done call (got %d finals)", firstFinals)

	captures[1].mu.Lock()
	resumedFinals := captures[1].finalizeCalled
	captures[1].mu.Unlock()
	require.Equal(t, 1, resumedFinals,
		"R2-T5: exactly one done, sent by the resumed invocation (got %d)", resumedFinals)
}
