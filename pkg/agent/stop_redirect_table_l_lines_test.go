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
//   - L-6: a second Stop during the registered redirect wait (FR-036), driven
//     through redirectOrdinarySession using the R3T1 lingering-call fixture.
//     The instruction is dropped before its capture/write/turn; table L fixes
//     the exact notice independently of the product's message constant.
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

// stopRedirectTableLNotice requires exactly the owed notices, each byte-exact
// and on the redirect's own route. CA ruling 2026-12-06 10:20Z (message
// 1579078698722926593): two instructions owe one L-1 (FR-033) plus one L-6
// (FR-036), no extras. Their relative order is not specified; neither notice
// may be missing, duplicated, prefixed, suffixed or split across messages.
func stopRedirectTableLNotice(t *testing.T, f *addrFixture, mID string, want ...string) {
	t.Helper()
	gotLines := make([]string, 0, len(want))
	for range want {
		var out bus.OutboundMessage
		require.Eventually(t, func() bool {
			var got bool
			out, got = addrDrainOutbound(f.bus)
			return got
		}, 10*time.Second, 20*time.Millisecond, "table L: every owed notice must arrive as one message")
		require.Equal(t, [3]string{connInst, chat1931, mID}, [3]string{out.Channel, out.ChatID, out.SessionID},
			"the table-L notice goes to the chat that typed the redirect, on the redirect's session")
		gotLines = append(gotLines, out.Content)
	}
	require.ElementsMatch(t, want, gotLines, "table L: exact owed notices, byte-exact and one each")
	extra, more := addrDrainOutbound(f.bus)
	require.False(t, more, "table L: no notices beyond the exact owed set: %+v", extra)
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
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		p := newR3StopAwareProvider(t, f.al)
		t.Cleanup(p.open) // release a lingering provider call even if an arrange assertion fails
		zero := time.Now()
		const droppedInstruction = "L6 table pin: this waiting instruction must never run"

		// Use the real redirect entry for both instructions: it registers the
		// pending wait before its own Stop. Turn 1's uncancellable provider call
		// keeps that wait open until the person's second Stop has reached it.
		r3StartFirstRedirect(t, f, p, m.ID, "L6 table pin: first instruction")
		errCh := r3StartSecondRedirect(t, f, m.ID, droppedInstruction)
		require.NoError(t, r3StopWithLingeringTurn(t, f, p, m, "person-2043", zero),
			"FR-036: the second Stop is accepted while the redirect waits")
		r3AwaitRedirectOutcome(t, errCh)
		await1931Requests(t, f.al) // join both instructions' notice publishers before counting extras

		// Independent oracles: FR-033 owes L-1 for the started instruction;
		// FR-036/table L owes L-6 for the waiting one. CA 10:20Z: one each.
		stopRedirectTableLNotice(t, f, m.ID, lineL1, lineL6)
		require.Never(t, func() bool { return p.count() > 1 },
			500*time.Millisecond, 50*time.Millisecond,
			"FR-036: the dropped instruction starts no new provider turn")
		entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
		require.NoError(t, err)
		for _, entry := range entries {
			require.NotContains(t, entry.Content, droppedInstruction,
				"FR-036: the waiting instruction is dropped before any transcript write")
		}
	})
}
