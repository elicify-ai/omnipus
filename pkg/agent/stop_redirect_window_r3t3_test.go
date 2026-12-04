// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T3 (be-report.md Round 3, sfh-3): a NON-redirect Stop whose acceptance
// FAILS (here: the stop's durable fence cannot be written — the session's
// lifecycle record path is a directory, the opencodeR5 fault) while a
// redirect waits must NOT drop the waiting instruction: it runs, and no L-6
// is sent.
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
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestR3T3_AcceptanceFailingStopKeepsTheWaitingRedirect(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := provider1931(t, f.al, r3t1FirstAnswer)

	// Redirect #1 runs and holds (the chat's current turn); redirect #2
	// waits for it.
	msg1, err := f.al.ordinaryRedirectMessage(m.ID, r3t1FirstInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg1, 10*time.Second)
	r1AwaitProvider(t, p, 0)

	msg2, err := f.al.ordinaryRedirectMessage(m.ID, r3t1SecondInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg2, 10*time.Second)

	// Fault the session's lifecycle record so the Stop's durable fence
	// cannot be written: the acceptance fails.
	recordPath := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), m.ID+".jsonl")
	backup := filepath.Join(t.TempDir(), "lifecycle.saved")
	require.NoError(t, os.Rename(recordPath, backup), "instrument: the session's lifecycle record must exist")
	require.NoError(t, os.Mkdir(recordPath, 0o700))
	t.Cleanup(func() {
		require.NoError(t, os.Remove(recordPath))
		require.NoError(t, os.Rename(backup, recordPath))
	})

	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t3"},
	})
	require.Error(t, stopErr, "R3-T3 fixture: the Stop's acceptance must fail on the faulted record")

	// Per the row: the redirect is NOT dropped — the instruction runs.
	p.open(0) // turn 1 ends; the wait may now claim
	require.Eventually(t, func() bool { return len(p.Requests()) > 1 },
		10*time.Second, 20*time.Millisecond,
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
}
