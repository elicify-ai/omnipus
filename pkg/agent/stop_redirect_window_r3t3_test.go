// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T3 (be-report.md Round 3, sfh-3): a NON-redirect Stop whose acceptance
// FAILS (the stop's durable fence cannot be written — the session's
// lifecycle record path is a directory) while a redirect's wait is
// REGISTERED must NOT drop the waiting instruction: it runs, and no L-6 is
// sent.
//
// Oracle: the be-report R3-T3 row, never this code.
//
// Red proof shape (corrected after reading the 477f0d47a diff — an earlier
// note here claimed the inverse): the pre-fix code (477f0d47a^ and earlier,
// stop_redirect_pending.go::stopPendingRedirects) marked a waiting redirect
// STOPPED the moment any Stop arrived, so a Stop whose acceptance then
// FAILED still dropped the instruction — the row's defect. The fix made the
// mark acceptance-gated (stop_session.go::StopSession holds redirects and
// defers held.settle(accepted)); a failed Stop now leaves the redirect
// waiting. This test therefore FAILS at 477f0d47a^ (the drop happened on
// arrival: L-6 sent, the instruction never runs — and the failing Stop even
// reported success) and PASSES at 9fc9e8118.
import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR3T3_AcceptanceFailingStopKeepsTheWaitingRedirect(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)
	zero := time.Now()

	r3StartFirstRedirect(t, f, p, m.ID, r3t1FirstInstruction)

	errCh := r3StartSecondRedirect(t, f, m.ID, r3t1SecondInstruction)

	// Fault the session's lifecycle record so the Stop's durable fence
	// cannot be written: the acceptance fails. Applied only AFTER the wait is
	// registered, so the fault cannot disturb the redirect's own flow.
	recordPath := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), m.ID+".jsonl")
	backup := filepath.Join(t.TempDir(), "lifecycle.saved")
	require.NoError(t, os.Rename(recordPath, backup), "instrument: the session's lifecycle record must exist")
	require.NoError(t, os.Mkdir(recordPath, 0o700))
	restoreRecord := func() {
		if _, statErr := os.Stat(backup); statErr != nil {
			return // already restored (the backup only exists while faulted)
		}
		require.NoError(t, os.Remove(recordPath))
		require.NoError(t, os.Rename(backup, recordPath))
	}
	t.Cleanup(restoreRecord)

	// The person's Stop lands in the same registered window as T1's (turn 1
	// still holds; the second redirect's own Stop is blocked inside it) — and
	// fails: its acceptance cannot write the durable fence on the faulted
	// record.
	resCh := r3PressStopWhileTheTurnLives(t, f, m, "person-r3t3", zero)
	stopErr := <-resCh
	require.Error(t, stopErr, "R3-T3 fixture: the Stop's acceptance must fail on the faulted record")

	// Undo the fault before the wait resumes: ordinaryTurnStopped reads the
	// record, and a record that is a directory would keep the wait looping
	// until its deadline gives up ("the current turn did not stop"). The
	// acceptance already failed — the mark never happened (the fix gates the
	// mark on acceptance), which is what this test pins.
	restoreRecord()

	// Turn 1 answers normally. Ending the call as a cancellation makes this
	// turn look stopped by a person and withdraws the instruction. The failed
	// Stop has already returned; answering lets its own Stop finish and the
	// hand-over admit the instruction (open re-arms the gate, so it holds).
	p.open()
	r3AwaitRedirectOutcome(t, errCh)

	// Per the row: the redirect is NOT dropped. The wait survives the failed
	// acceptance, the window closes, and the instruction runs.
	require.Eventually(t, func() bool { return p.count() > 1 },
		15*time.Second, 20*time.Millisecond,
		"R3-T3: the acceptance-failing Stop must not drop the waiting instruction — it runs")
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
		"R3-T3: no L-6 may be sent — the redirect survived the failed acceptance")
	// Inverse of T1: a dropped instruction is never recorded. This row's
	// instruction is not dropped, so the admitted text is on the transcript.
	// The first turn's answer text is not the row (be-report R3-T3: the
	// waiting instruction runs, and no L-6 is sent).
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	found := false
	for _, e := range entries {
		if strings.Contains(e.Content, r3t1SecondInstruction) {
			found = true
		}
	}
	require.True(t, found,
		"R3-T3: the waiting instruction is not dropped — it is recorded")
}
