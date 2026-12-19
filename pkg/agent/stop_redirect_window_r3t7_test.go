// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T7 (be-report.md Round 3, "registry" table): a caller WITHOUT a hook
// (runRevivedOrdinaryTurn — the web-redirect branch after a successful
// claim) still has its execution finished inside processMessage: the
// turn's answer is recorded in the session transcript by that execution
// itself, and no hook-driven settlement (withdrawal notice, captured
// request) fires for it. Unchanged-ordering guard: this holds before AND
// after 477f0d47a — the fix moved the HOOKED caller's settlement, not this
// caller's.
//
// Oracle: the be-report R3-T7 row, never this code. Arrange: the real root
// redirect flow on the bound1931 fixture with a WEBCHAT redirect (the branch
// that reaches runRevivedOrdinaryTurn after claim), the gated provider
// holding the turn, then the answer observed in the transcript.
import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const r3t7Instruction = "R3T7 web redirect instruction: answer with the ordering guard"

func TestR3T7_NoHookCallerFinishesItsExecutionInsideProcessMessage(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := provider1931(t, f.al, "the R3T7 ordering-guard answer")

	// A WEBCHAT redirect: after the wait and the claim, this branch calls
	// runRevivedOrdinaryTurn (no hook).
	msg, err := f.al.ordinaryRedirectMessage(m.ID, r3t7Instruction, "web-user", "webchat", "web-chat-r3t7")
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg, 10*time.Second)
	r1AwaitProvider(t, p, 0) // the turn is inside the model call
	p.open(0)                // the provider answers; the execution finishes

	// The execution's own transcript write: the answer row is in the
	// session's transcript once the turn completed.
	require.Eventually(t, func() bool {
		entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
		require.NoError(t, err)
		for _, e := range entries {
			if e.Role == "assistant" && e.Content == "the R3T7 ordering-guard answer" {
				return true
			}
		}
		return false
	}, 10*time.Second, 20*time.Millisecond,
		"R3-T7: the no-hook caller's execution records its answer in the transcript itself")

	// And nothing hook-driven fired for it: no captured request remains.
	require.Equal(t, 0, pendingR2RegistryCount(f.al),
		"R3-T7: the no-hook ending leaves no pending-registry entry")
}
