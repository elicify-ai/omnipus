// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T4 (be-report.md Round 3): a person's Stop ALREADY IN FLIGHT when the
// current turn ends NATURALLY still drops the waiting instruction — the
// interlock makes the hand-over wait for the in-flight Stop's outcome, and
// an accepted Stop takes the L-6 path exactly like T1's ending-the-call
// shape.
//
// Oracle: the be-report R3-T4 row + spec 00a3b7086 table L, never this code.
//
// Arrange: the T1 window shape, but the current turn is answered, not
// ended-by-the-test: the press lands while turn 1 holds (in-flight on the
// waiting redirect), then turn 1's call answers and completes naturally.
// beginHandoff waits for the in-flight Stop (stop_redirect_pending.go::
// beginHandoff), so the ordering is deterministic whichever way the two
// goroutines land.
//
// Proof shape: GUARD leg — the drop works before AND after the fix (the
// pre-fix code marked on arrival), so this passes at 477f0d47a^ and at
// 9fc9e8118.
import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR3T4_StopInFlightWhenTheTurnEndsNaturallyStillDrops(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)
	zero := time.Now()

	r3StartFirstRedirect(t, f, p, m.ID, r3t1FirstInstruction)

	errCh := r3StartSecondRedirect(t, f, m.ID, r3t1SecondInstruction)

	// The press lands while turn 1 holds: holdPendingRedirects counts it
	// in-flight on the waiting redirect, then the Stop waits on the
	// redirect's own Stop's fence.
	resCh := r3PressStopWhileTheTurnLives(t, f, m, "person-r3t4", zero)

	// The current turn ends NATURALLY: its call answers and completes.
	p.open()

	// The second redirect's own Stop returns once turn 1 is gone; the
	// hand-over waits for the in-flight Stop and then takes the drop path.
	r3AwaitRedirectOutcome(t, errCh)
	r3AwaitStopResult(t, resCh, "R3-T4: the in-flight Stop is accepted")

	// Exactly table-L's L-6 line reaches the chat, byte-exact.
	require.Eventually(t, func() bool {
		for {
			out, got := addrDrainOutbound(f.bus)
			if !got {
				return false
			}
			if out.Channel == connInst && out.ChatID == chat1931 &&
				out.Content == "Stopped. Your instruction was not run." {
				return true
			}
		}
	}, 10*time.Second, 20*time.Millisecond,
		"R3-T4 / table L: the chat is told L-6, byte-exact")

	// The dropped instruction's turn never runs and is never recorded.
	require.Never(t, func() bool { return p.count() > 1 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T4: the dropped instruction's turn must never reach the provider")
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	for _, e := range entries {
		require.False(t, strings.Contains(e.Content, r3t1SecondInstruction),
			"R3-T4: the dropped instruction is never recorded as a transcript entry")
	}
}
