// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #2043 — Stop on a redirected chat turn: the false not-applied notice.
//
// A Main chat redirected from a bound connector chat (#1931 FR-028) runs its
// instruction as a captured request whose turn carries the onFailed hook
// (stop_redirect_main_connector.go::continueMainConnectorRedirect, reached
// through continueOrdinaryAfterStop's mainConnectorTurn branch). Today that
// hook treats every turn error — a person's Stop included — as "not applied",
// and the chat is told "Redirect was not applied: … Send it again." That is
// false: the redirect WAS applied and the person stopped it on purpose
// (founder Q62 B; the chief's brief reads the lifecycle record, never the
// error type).
//
// Oracle: the issue and the chief's #2043 brief. Pinned here ONLY what
// team-lead asked to pin: a person's Stop must not produce the false
// "Redirect was not applied … Send it again" notice. The replacement wording
// ("Your instruction was stopped." or whatever the design lands) is NOT
// pinned — the Stop design may still change. Routing (the notice still
// reaches the chat that typed the redirect) is asserted as a fixture guard.
//
// Fixture: the landed bound1931Fixture (bound connector + Main), driven
// exactly like TestRedirect1931_MainConnectorRedirectTurnPanicIsWithdrawn,
// with a gated provider and a real person's Stop (StopSession, human
// principal) while the redirected turn is inside the model call.
import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestStopRedirect2043_PersonStopIsNotANotAppliedNotice(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	p := provider1931(t, f.al, "redirected answer")

	go f.al.continueOrdinaryAfterStop(context.Background(), msg, 10*time.Second)

	// The redirected turn reaches the model (fixture guard: it really runs).
	r1AwaitProvider(t, p, 0)

	// A person stops the Main's turn (web Stop control or /stop — one
	// StopSession, human principal).
	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-2043"},
	})
	require.NoError(t, stopErr, "the person's Stop must be accepted")
	p.open(0)

	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var got bool
		out, got = addrDrainOutbound(f.bus)
		return got
	}, 10*time.Second, 20*time.Millisecond, "the chat must still hear about the stopped instruction")
	// Routing guard, wording-neutral: the notice still reaches the chat that
	// typed the redirect. assert1931Notice cannot be used here — it requires
	// the old "Redirect was not applied" wording that this defect's fix
	// replaces, and the stopped notice's own wording is not pinned (the Stop
	// design may still change).
	require.Equal(t, [3]string{connInst, chat1931, m.ID}, [3]string{out.Channel, out.ChatID, out.SessionID},
		"the stopped redirect's notice must still reach the chat that typed it")
	require.NotEmpty(t, out.Content, "the chat must be told something about its stopped instruction")

	require.NotContains(t, out.Content, "Redirect was not applied",
		"#2043: a person's Stop on a redirected turn must not be reported as not applied")
	require.NotContains(t, out.Content, "Send it again",
		"#2043: the person stopped it on purpose — they must not be told to send the instruction again")
}
