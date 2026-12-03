// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// The #2043 hotfix's chat lines, pinned BYTE-EXACT against the CA-approved
// amendment (session-kind-vs-channel-spec.md, commit 00a3b7086 on
// backup/chat-effort-spec, table "L: the exact lines" and the W row). The
// spec fixes both the words and the assembly: each line is sent as ONE
// message, its sentences joined by single spaces, in the table's order; W is
// added only when the withdrawal failed (FR-035), right after the opening
// sentence and before "Send it again." where the line has one.
//
// Oracle: the spec's table, never the code. The BE developer's constants
// (stop_redirect_turn_end.go on the chat BE branch) are themselves required
// to be the table's words unchanged, so a green here and a green there must
// agree by construction.
//
// Case → arrange (all through the landed bound1931Fixture, the same seams the
// #1931/#2043 pins use):
//   - L-1: a person's Stop while the redirected turn is inside the model call
//     (FR-034 case 1, FR-033).
//   - L-1 with W: the same Stop with the session's ledger file (requests.jsonl)
//     replaced by a directory, so the withdrawal's Discard fails (FR-035) —
//     the opencodeR5FaultLifecycle technique, applied to the ledger file only,
//     so the lifecycle record stays readable and the case stays case 1.
//   - L-2: the loop shuts down while the redirected turn is inside the model
//     call (FR-034 case 2). A safety timer opens the provider gate after 2s so
//     the arrange can never hang the suite on a Close that waits.
//   - L-6: a second Stop in the window between claim and turn registration —
//     see the BLOCKED subtest: the release head has no seam that holds the
//     redirect inside that window, so the subtest refuses loudly instead of
//     pretending to pin it (FR-036).
//
// On the release head every notice for these cases is the L-0 text
// ("Redirect was not applied: …"), so each drivable subtest is red below for
// exactly the amendment's reason.
import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// Table L (exact), quoted from spec 00a3b7086.
const (
	lineL1  = "Your instruction was stopped."
	lineL1W = "Your instruction was stopped. It could not be withdrawn, so an answer may still arrive here."
	lineL2  = "I was shut down before your instruction finished. Send it again."
	lineL6  = "Stopped. Your instruction was not run."
)

// stopRedirectTableLNotice requires the one notice the chat receives for the
// redirected instruction to be EXACTLY the given line, on the redirect's own
// route. Byte-exact: the spec sends each line as one message, sentences
// joined by single spaces — any prefix, suffix or different assembly is a
// defect against table L, not a tolerance question.
func stopRedirectTableLNotice(t *testing.T, f *addrFixture, mID string, want string) {
	t.Helper()
	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var got bool
		out, got = addrDrainOutbound(f.bus)
		return got
	}, 10*time.Second, 20*time.Millisecond, "the chat must be told the turn's end with the table-L line")
	require.Equal(t, [3]string{connInst, chat1931, mID}, [3]string{out.Channel, out.ChatID, out.SessionID},
		"the table-L notice goes to the chat that typed the redirect, on the redirect's session")
	require.Equal(t, want, out.Content, "table L: the line is sent as one message, byte-exact")
	extra, more := addrDrainOutbound(f.bus)
	require.False(t, more, "exactly one line-message reaches the chat: %+v", extra)
}

func TestStopRedirect2043_NoticeLinesMatchSpecTableL(t *testing.T) {
	t.Run("L-1: a person's Stop says the stop line, byte-exact", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "redirected answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, 10*time.Second)
		r1AwaitProvider(t, p, 0)

		_, stopErr := f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-2043"},
		})
		require.NoError(t, stopErr, "the person's Stop must be accepted")
		p.open(0)

		stopRedirectTableLNotice(t, f, m.ID, lineL1)
	})

	t.Run("L-1 with W: a failed withdrawal says so in the same line, byte-exact", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "redirected answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, 10*time.Second)
		r1AwaitProvider(t, p, 0) // the capture is admitted; the ledger file exists

		// Fault the ledger file ONLY (FR-035's withdrawal): the capture's
		// Discard append fails, while the lifecycle record stays readable so
		// the case stays case 1. Same technique as opencodeR5FaultLifecycle.
		ledgerPath := filepath.Join(f.al.GetSessionStore().BaseDir(), m.ID, "requests.jsonl")
		backup := filepath.Join(t.TempDir(), "requests.saved")
		require.NoError(t, os.Rename(ledgerPath, backup), "instrument: the admitted capture's ledger file must exist")
		require.NoError(t, os.Mkdir(ledgerPath, 0o700), "instrument: the ledger path is now unwritable")
		t.Cleanup(func() {
			require.NoError(t, os.Remove(ledgerPath))
			require.NoError(t, os.Rename(backup, ledgerPath))
		})

		_, stopErr := f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-2043"},
		})
		require.NoError(t, stopErr, "the person's Stop must be accepted")
		p.open(0)

		stopRedirectTableLNotice(t, f, m.ID, lineL1W)
	})

	t.Run("L-2: a shutdown while the turn runs says the shutdown line, byte-exact", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "redirected answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, 10*time.Second)
		r1AwaitProvider(t, p, 0)

		// Safety: whatever Close does with an in-flight gated turn, the gate
		// opens after 2s so this arrange can never hang the suite.
		timer := time.AfterFunc(2*time.Second, func() { p.open(0) })
		defer timer.Stop()

		f.al.Close()
		stopRedirectTableLNotice(t, f, m.ID, lineL2)
	})

	t.Run("L-6: a second Stop before the instruction started", func(t *testing.T) {
		t.Fatal("BLOCKED: the release head has no seam that holds the redirect between " +
			"claim and turn registration (the window FR-036/L-6 rule about), so the L-6 line " +
			"cannot be arranged deterministically here — required by spec 00a3b7086 table L. " +
			"The fix round must expose the window (or land its own hook) for this pin to drive.")
	})
}
