// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// CHECK finding 1, gateway half — the #1841 idle predicate's HO-14/T4
// contract, pinned at the exact seam the dropped-redirect count feeds.
//
// What this pins: stopWasIdle must treat ANY discarded input — a dropped
// waiting redirect included — as "this Stop touched something", so a Stop
// that is idle EXCEPT for one dropped redirect is never answered cancel_idle
// (brief T4, HO-14 row). This is the predicate the web Stop consults
// (websocket_cancel.go::handleCancelShown).
//
// What this does NOT pin, stated rather than faked: the coupling that turns
// StopResult.RedirectsDropped into that discarded count lives in
// requestScopedStopCounted (websocket_stop_scope.go), and no test can drive a
// real RedirectsDropped through it — the only production registration of a
// pending redirect (pkg/agent, unexported) always races a running turn, so an
// end-to-end "idle except the drop" arrange is a lost race by construction
// (the same finding the CHECK made about T4's arrange). Killing a mutant of
// the coupling line needs a registration seam in pkg/agent — a product edit,
// which the test author never makes. The agent-side source of the count is
// killed by pkg/agent/ho14_idle_stop_gap_test.go (M5b); the coupling line
// itself (M5a) stays open for the lead to route.
//
// Oracle: the #1841 idle row ("Nothing to stop" only for a Stop that touched
// nothing at all) plus the HO-14 row, never the fix's code.

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func TestHO14Gap_ACountedDropKeepsTheStopNonIdle(t *testing.T) {
	emptyReport := steer.CancelReport{}
	// Zero outcome: no turn fired or armed, no background shells killed.
	idleOutcome := agent.CancelOutcome{}

	require.True(t, stopWasIdle(emptyReport, idleOutcome, 0, false),
		"#1841 base row: a Stop that touched nothing at all is idle")
	require.False(t, stopWasIdle(emptyReport, idleOutcome, 1, false),
		"HO-14/T4: one dropped waiting redirect is input this Stop discarded — the web Stop is not answered cancel_idle")
}
