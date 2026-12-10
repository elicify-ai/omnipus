// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T2 (be-report.md Round 3, the hand-over companion): a person's Stop
// that lands AFTER the hand-over completed — the second instruction's turn is
// already ADMITTED and holding in its own model call — is NOT a drop: the
// Stop's cancel reaches the ADMITTED turn, no L-6 is sent, no further call
// runs, and the instruction is recorded (admission recorded it).
//
// Oracle: the be-report R3-T2 row + spec 00a3b7086 (the hand-over ends the
// redirect's wait; a Stop from then on reaches the new turn), never this
// code.
//
// Arrange: the R3 window shape (r3StopAwareProvider's uncancellable calls;
// open() answers the CURRENT holders and re-arms the gate, so the admitted
// turn holds again). The hand-over completes on its own once turn 1 answers;
// the cancellation observation is the provider's per-call context watcher.
//
// Proof shape: the machinery is post-fix (the hand-over itself is #2043's),
// so this row has no parent to red against — the row pins the fixed
// behavior's boundary with the drop rows (T1/T4): a Stop after admission
// never takes the L-6 path.
import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR3T2_StopAfterTheHandoverReachesTheAdmittedTurn(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)
	zero := time.Now()

	r3StartFirstRedirect(t, f, p, m.ID, r3t1FirstInstruction)

	errCh := r3StartSecondRedirect(t, f, m.ID, r3t1SecondInstruction)

	// Turn 1 completes NATURALLY: its call answers, the redirect's own Stop
	// returns (the turn is gone), and the hand-over admits the instruction.
	p.open()
	r3AwaitRedirectOutcome(t, errCh)

	// The admitted turn holds in its own call (the gate re-armed on open).
	require.Eventually(t, func() bool { return p.count() == 2 },
		10*time.Second, 20*time.Millisecond,
		"R3-T2 arrange: the second instruction's turn is admitted and holding")

	// The person's Stop: not a drop — it reaches the ADMITTED turn.
	resCh := r3PressStopWhileTheTurnLives(t, f, m, "person-r3t2", zero)
	require.Eventually(t, func() bool { return p.r3CallCancelled(1) },
		10*time.Second, 20*time.Millisecond,
		"R3-T2: the Stop's cancel reached the admitted turn's call")
	p.r3EndCall(1) // release the call so the Stop's cancel can return
	r3AwaitStopResult(t, resCh, "R3-T2: the Stop is accepted")

	// No further call runs and the L-6 drop line never appears.
	require.Never(t, func() bool { return p.count() > 2 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T2: the Stop must not re-run or re-queue the instruction")
	require.Never(t, func() bool {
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
	}, 500*time.Millisecond, 50*time.Millisecond,
		"R3-T2: a Stop after admission never takes the L-6 drop path")

	// The instruction was admitted: it is recorded like any ordinary turn.
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	found := false
	for _, e := range entries {
		if strings.Contains(e.Content, r3t1SecondInstruction) {
			found = true
		}
	}
	require.True(t, found,
		"R3-T2: the admitted instruction is recorded as a transcript entry")
}
