// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// panicProvider2 makes the turn panic inside processMessage.
type panicProvider2 struct{}

func (panicProvider2) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	panic("1931 test: provider panic")
}
func (panicProvider2) GetDefaultModel() string { return "panic-1931" }

// Re-aim (2026-12-03, team-lead item): these two tests used to pin L-0
// ("Redirect was not applied … could not be started") for a turn that
// STARTED and then failed or panicked. The CA-approved amendment
// (session-kind-vs-channel-spec.md, commit 00a3b7086 on backup/chat-effort-spec)
// rules otherwise: FR-037 — "After the new turn has started, L-0 MUST NOT be
// sent for any end of that turn"; FR-034 case 3 — a turn that returned an
// error on a not-stopped Main gets line L-3 with reason C-a.
//
// Oracle (spec, never the code): table L L-3 is
//
//	"Your instruction did not finish. <reason from table C> Send it again."
//
// and C-a (record not stopped + the turn returned an error, loop not
// shutting down) is "The catalogue sentence for that error
// (translate_error.go::userVisibleTurnError), with a final period added if
// it has none; 'No reason was given.' when that is empty".
//
// Both fixtures' errors (the recovered panic — revive_support.go wraps it as
// a plain fmt.Errorf with no catalogue code — and r1CompletionProvider's
// fmt.Errorf) are uncoded, so the catalogue sentence is that of code
// `unknown`, quoted byte-exact from the contract
// contracts/components/schemas/LLMError.yaml x-user-messages `unknown`
// (U+2019 apostrophes, em dash).
const (
	wantL3Open      = "Your instruction did not finish."
	wantL3Reason    = "This turn didn’t finish, and we can’t tell why. Retry — if it keeps happening, open Verbose chat for details, or try a different model."
	wantL3SendAgain = "Send it again."
)

// redirectTurnEndL3 pins the re-aimed outcome shared by both tests: the one
// notice is L-3 on the redirected chat's own route, never L-0.
func redirectTurnEndL3(t *testing.T, out bus.OutboundMessage, sid string) {
	t.Helper()
	require.Equal(t, [3]string{connInst, chat1931, sid}, [3]string{out.Channel, out.ChatID, out.SessionID},
		"the L-3 notice goes to the chat that typed the redirect, on the redirect's session")
	require.Contains(t, out.Content, wantL3Open, "FR-034 case 3: the line opens with L-3's fixed sentence")
	require.Contains(t, out.Content, wantL3Reason, "C-a: the reason is the catalogue's sentence for code unknown")
	require.Contains(t, out.Content, wantL3SendAgain, "L-3 closes with Send it again.")
	// Table L is byte-exact and one message: the sentences joined by single
	// spaces, in the table's order (the withdrawal succeeded here, so no W).
	require.Equal(t, wantL3Open+" "+wantL3Reason+" "+wantL3SendAgain, out.Content,
		"table L L-3: the whole line, byte-exact, one message")
	require.NotContains(t, out.Content, "Redirect was not applied", "FR-037: after the turn started, L-0 MUST NOT be sent")
	require.NotContains(t, out.Content, "the instruction could not be started", "FR-037: the old L-0 cause is gone for a started turn")
}

// F-SF1 (panic path), re-aimed per FR-037/FR-034: a panic in the detached
// (already started) turn withdraws the capture and tells the chat L-3 —
// never L-0, which is only for an instruction that never started.
func TestRedirect1931_MainConnectorRedirectTurnPanicIsWithdrawn(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Provider = panicProvider2{}
	f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var got bool
		out, got = addrDrainOutbound(f.bus)
		return got
	}, 10*time.Second, 20*time.Millisecond, "the chat must be told the turn's end (L-3)")
	redirectTurnEndL3(t, out, m.ID)
	time.Sleep(300 * time.Millisecond)
	require.Empty(t, deps.errorFrames(), "a panicked turn is not a plain answer that was held back")
	wake, woke := addrDrainInbound(t, f.bus)
	require.False(t, woke, "no owner-wake for a withdrawn request: %+v", wake)
	extra, sent := addrDrainOutbound(f.bus)
	require.False(t, sent, "only one notice reaches the chat: %+v", extra)
	for _, c := range captures1931(t, f, m.ID) {
		require.True(t, c.Discarded)
	}
}

// F-SF1, re-aimed per FR-037/FR-034: a turn that starts and then fails inside
// its detached goroutine withdraws the capture and tells the chat L-3 — never
// L-0, which is only for an instruction that never started.
func TestRedirect1931_MainConnectorRedirectTurnFailureIsWithdrawn(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	// No staged answer: the provider's first call fails, so the turn errors.
	provider1931(t, f.al)
	f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var ok bool
		out, ok = addrDrainOutbound(f.bus)
		return ok
	}, 10*time.Second, 20*time.Millisecond, "the chat must be told the turn's end (L-3)")
	redirectTurnEndL3(t, out, m.ID)
	// The withdrawn request must not also raise the plain-answer refusal: no
	// "Not sent" frame in the web view and no owner-wake turn against it.
	time.Sleep(300 * time.Millisecond)
	require.Empty(t, deps.errorFrames(), "a failed turn is not a plain answer that was held back")
	wake, woke := addrDrainInbound(t, f.bus)
	require.False(t, woke, "no owner-wake for a withdrawn request: %+v", wake)
	extra, sent := addrDrainOutbound(f.bus)
	require.False(t, sent, "only one notice reaches the chat: %+v", extra)
	all := captures1931(t, f, m.ID)
	require.Len(t, all, 1)
	for _, c := range all {
		require.True(t, c.Discarded, "the failed turn's capture can no longer be answered")
	}
}
