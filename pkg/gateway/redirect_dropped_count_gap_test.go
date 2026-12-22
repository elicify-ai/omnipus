// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// FR-036 case 6 / HO-14: an accepted Stop drops a waiting instruction. That
// discarded input must reach the gateway count consumed by the idle predicate.
// This case observes requestScopedStopCounted's count DIRECTLY, not just the
// absence of cancel_idle. It does not need an otherwise-idle root: an active
// turn would already make cancel_idle absent and hide mutant M5a, as in T4.
//
// Only the provider edge is held. RedirectSessionTurn registers the real wait
// synchronously before returning, while its original provider call stays held.
// No registry fabrication, fake StopResult, hand pump or new product seam.
func TestRedirectDropCount_ARealWaitingInstructionReachesTheGatewayCount(t *testing.T) {
	p := newHO14GateProvider()
	defer p.openAll() // release the external edge even when a require aborts the case
	srv, cookie, al, _ := newIdleCancelServer(t, p)
	conn := dialIdleCancelBrowser(t, srv, cookie)
	t.Cleanup(func() { _ = conn.Close() })
	drainAdmissionOneShot(t, conn)
	sid := mintIdleFixtureChat(t, conn, ho14LongTurnMessage)
	bindIdleCancelFixture(t, conn, sid)
	require.Eventually(t, func() bool { return p.count() == 1 }, 10*time.Second, 20*time.Millisecond,
		"arrange: the original turn is held at the external provider edge")
	handler, ok := srv.Config.Handler.(*WSHandler)
	require.True(t, ok, "arrange: the live server runs the production WSHandler")
	handler.mu.Lock()
	var wc *wsConn
	for _, candidate := range handler.sessions {
		if candidate.userID == sv22User {
			wc = candidate
			break
		}
	}
	handler.mu.Unlock()
	require.NotNil(t, wc, "arrange: use the real authenticated browser connection, not a synthetic hook carrier")

	// A plain Stop with no waiting redirect is the zero-count control. The
	// provider deliberately ignores cancellation until endCall below, so its
	// real turn still keeps any following redirect in its waiting phase.
	report, cascaded, _, _, before, err := handler.requestScopedStopCounted(wc, sid, false, nil)
	_, _ = report, cascaded
	require.NoError(t, err, "arrange: the plain-Stop count control is accepted")
	require.Equal(t, 0, before, "M5a control: no queued or redirected instruction was discarded")

	require.NoError(t, al.RedirectSessionTurn(context.Background(), sid, ho14DropInstruction, sv22User, "web"),
		"arrange: public redirect admission registered its real waiting instruction")
	report, cascaded, _, _, dropped, err := handler.requestScopedStopCounted(wc, sid, false, nil)
	_, _ = report, cascaded
	require.NoError(t, err, "M5a: the later real web Stop is accepted")
	require.Equal(t, 1, dropped,
		"M5a / FR-036 / HO-14: the gateway counts the one real dropped redirect as discarded input, even when stopping the old turn is also non-idle")

	report, cascaded, _, _, repeated, err := handler.requestScopedStopCounted(wc, sid, false, nil)
	_, _ = report, cascaded
	require.NoError(t, err, "M5a: the repeated Stop is accepted")
	require.Equal(t, 0, repeated, "M5a: the same waiting instruction is not counted twice")
	p.endCall(0)
	require.Eventually(t, func() bool {
		entries, readErr := al.GetSessionStore().ReadTranscript(sid)
		if readErr != nil {
			return false
		}
		for _, entry := range entries {
			if entry.Content == ho14LineL6 {
				return true
			}
		}
		return false
	}, 10*time.Second, 20*time.Millisecond,
		"M5a fixture guard: the real drop tells this chat that its instruction was not run")
	require.Equal(t, 1, p.count(), "M5a fixture guard: the dropped instruction never starts a new model call")
}
