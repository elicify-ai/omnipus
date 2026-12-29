// browser_deferral_counter_test.go — ADR-085 FR-013/FR-014/FR-015/FR-016
// acceptance rows S-017.6, S-017.8 and S-017.9's ledger half.
//
// WHY THIS FILE EXISTS. The per-turn deferral ledger (browser_deferral.go)
// is the TURN engine's bookkeeping: the spec's level table puts these rows
// in pkg/agent, not in pkg/tools/browser (the parity wheel file's header names
// this file). The rows here:
//
//	S-017.6  three deferrals; then browser_open_tab with an address that is
//	         REFUSED — the counter stays, and the next call still gets the
//	         final text.
//	S-017.8  the turn is running; the person writes in the chat — the wheel
//	         is free (the release hook fires) and the refusals are forgotten,
//	         so the next call acts in the normal tab.
//	S-017.9  a helper's result, a timer, another agent's message — the person
//	         still has the wheel: none of those may fire the release or
//	         forget the refusals. The trigger-side half is already covered
//		 under another name by browser_deferral_wiring_test.go's
//		 TestBrowserWheelReleaseHook_FiresOnlyForAnOperatorPrompt; the
//		 ledger-side half (no forgetting) is asserted in S-017.8's test.
//
// Unit boundary: the ledger, its production after-dispatch join
// (loop_run_turn_tools.go: forgetBrowserRefusalsAfterNewTab on the turn's
// browser_open_tab results; recordBrowserControlDeferral on the STRUCTURAL
// Deferred field) and the person's-message release wrapper are all REAL; the
// provider and the browser are not reached — the row is about what the turn
// engine counts and forgets, and that is exactly what it owns.

package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
)

// newDeferralLedgerTurn builds one bare turn with its ledger, registered in
// the loop's active map under its transcript session id — the state
// forgetBrowserRefusals walks.
func newDeferralLedgerTurn(t *testing.T, transcriptSessionID string) (*AgentLoop, *turnState) {
	t.Helper()
	al := &AgentLoop{}
	ts := newTurnState(&AgentInstance{ID: "mia"}, processOptions{
		TranscriptSessionID: transcriptSessionID,
	}, turnEventScope{})
	al.activeTurnStates.Store(transcriptSessionID, ts)
	t.Cleanup(func() { al.activeTurnStates.Delete(transcriptSessionID) })
	return al, ts
}

// driveThreeDeferrals puts the ledger at the bound (browserControlGateBound,
// FR-014's three) and returns nothing: the caller asserts the state it needs.
func driveThreeDeferrals(t *testing.T, ts *turnState) {
	t.Helper()
	for i := 1; i <= browserControlGateBound; i++ {
		used, justReached := ts.recordBrowserControlDeferral()
		require.Equal(t, i, used, "the ledger counts every deferral in order")
		require.Equal(t, i == browserControlGateBound, justReached,
			"exactly the call that REACHES the bound carries FR-015's note")
	}
	require.True(t, ts.browserControlGateExhausted(),
		"fixture: the turn is at the bound (FR-016's short-circuit is armed)")
}

// TestParity_S017_6_RefusalLeavesTheCounterAndTheFinalText is S-017.6: with
// three refusals already counted, an open_tab whose ADDRESS is refused is a
// real error — it opens nothing, so it neither resets nor grows the counter
// (loop_run_turn_tools.go runs forgetBrowserRefusalsAfterNewTab with the
// turn's UNCHANGED tab count), and the next gated call still gets the final
// text.
func TestParity_S017_6_RefusalLeavesTheCounterAndTheFinalText(t *testing.T) {
	_, ts := newDeferralLedgerTurn(t, "parity-2306-s0176")
	driveThreeDeferrals(t, ts)

	// The refused open_tab: a real error, no tab opened. The after-dispatch
	// join hands the turn's tab count to the ledger — unchanged here, which
	// is exactly "an address that is refused".
	ts.forgetBrowserRefusalsAfterNewTab(0)
	assert.True(t, ts.browserControlGateExhausted(),
		"the counter stays: a refusal is not a deferral and opens no tab (spec S-017.6)")

	// A REALLY opened tab is the one thing that resets it (the escape hatch
	// working) — the contrast case, proving the assertion above is about the
	// refusal and not a dead ledger.
	ts.forgetBrowserRefusalsAfterNewTab(1)
	assert.False(t, ts.browserControlGateExhausted(),
		"a tab that really opened resets the counter (FR-013's other reset)")

	// Back at the bound: further deferrals never re-fire the note — the
	// final text rode on exactly the third call (FR-015).
	driveThreeDeferrals(t, ts)
	used, justReached := ts.recordBrowserControlDeferral()
	assert.Equal(t, browserControlGateBound+1, used)
	assert.False(t, justReached,
		"only the call that reaches the bound carries the note; the calls after it do not")

	// And the final text the next call gets (FR-016's short-circuit message)
	// still names the bound and the way out.
	msg := browserControlGateExhaustedMessage("browser_get_text")
	assert.Contains(t, msg, "refused three times", "the final text names the bound")
	assert.Contains(t, msg, "do not repeat it", "the final text tells the agent to stop repeating")
	assert.Contains(t, msg, "browser_open_tab", "the final text names the escape hatch")
	assert.Contains(t, msg, "the person's next message gives the browser back",
		"the final text names the person's way out")
}

// covers S-017.9 (the ledger half: a helper's result frees nothing and
// forgets nothing — the person still has the wheel)
// TestParity_S017_8_PersonMessageFreesTheWheelAndForgetsTheRefusals is
// S-017.8 with S-017.9's ledger half: a person's message on the running
// turn's chat fires the release (the wheel is free) AND forgets the three
// refusals — the next call acts in the normal tab instead of
// short-circuiting at the bound. A helper result, a timer, another agent's
// message or an answered question card (OperatorPrompt false — S-017.9) must
// do NEITHER.
func TestParity_S017_8_PersonMessageFreesTheWheelAndForgetsTheRefusals(t *testing.T) {
	al, ts := newDeferralLedgerTurn(t, "parity-2306-s0178")
	driveThreeDeferrals(t, ts)

	// Register the release the way the gateway does — the wrapper adds the
	// ledger forgetting (browser_deferral.go's SetBrowserWheelReleaseHook).
	// Package-level state: save and restore, as the wiring test does.
	browserWheelReleaseHookMu.RLock()
	prev := browserWheelReleaseHook
	browserWheelReleaseHookMu.RUnlock()
	t.Cleanup(func() {
		browserWheelReleaseHookMu.Lock()
		browserWheelReleaseHook = prev
		browserWheelReleaseHookMu.Unlock()
	})
	var released []string
	al.SetBrowserWheelReleaseHook(func(_ context.Context, sessionID string, _ ReleaseActor) {
		released = append(released, sessionID)
	})

	// A NON-person message (a helper's result — OperatorPrompt false,
	// S-017.9): neither the release nor the forgetting may happen.
	al.releaseBrowserWheelDuringTurn(bus.InboundMessage{
		SessionID: "parity-2306-s0178",
		Channel:   "helper",
	})
	assert.Empty(t, released, "S-017.9: a helper result must not free the wheel")
	assert.True(t, ts.browserControlGateExhausted(),
		"S-017.9: a helper result must not forget the refusals — the person still has the wheel")

	// The person writes in the chat (OperatorPrompt true — the fail-closed
	// carrier only the three operator publish sites set).
	al.releaseBrowserWheelDuringTurn(bus.InboundMessage{
		SessionID:      "parity-2306-s0178",
		OperatorPrompt: true,
		GatewayUserID:  "admin",
	})
	assert.Equal(t, []string{"parity-2306-s0178"}, released,
		"the wheel is free: exactly the person's message released it, on its chat (spec S-017.8)")
	assert.False(t, ts.browserControlGateExhausted(),
		"the refusals are forgotten: the next call is dispatched, not short-circuited (spec S-017.8)")
}
