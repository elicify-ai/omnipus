// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #1512, spec §11 test 15 (pass value from the Chief Architect,
// relayed by the lead 16 Dec 2026 06:04Z): a message a person sends to a
// session WITHIN the 3-second Stop grace does NOT run after the Stop. It is
// dropped and reported the same way as queued steering at Stop
// (pkg/agent/stop_discard_input.go::discardUndeliveredHumanInput): removed
// from the queue, the archive entry labelled discarded, reply authority
// revoked, reported as DiscardedInput.
//
// ORACLE (never the code): the CA pass value above and the fail condition
// "the agent starts a turn on that message". Sources:
//   - pkg/agent/cancel.go:38 — cancelHardAbortDelay, the 3-second grace,
//     declared a var "so tests can shrink it" (its own doc); this file
//     shrinks it and restores it via t.Cleanup. RequestCancel snapshots the
//     value synchronously before scheduling PHASE B (cancel.go:851-852), so
//     restoring after the Stop returns is safe.
//   - pkg/agent/stop_discard_input.go::discardUndeliveredHumanInput — the
//     discard treatment: RecordInputDiscarded labels the archive entry
//     (InputState "discarded", InputReason "stopped_before_delivery";
//     pkg/session/input_disposition.go:26-30) and revokes reply authority
//     (DiscardRequest — a documented no-op for a message without a capture,
//     which an ordinary composer message is; the ledger is therefore not an
//     observable here).
//   - the normal inbound path: the same two halves the WebSocket composer
//     send writes (the transcript entry persist with ClientMessageID, then
//     AgentLoop.enqueueSteeringFromMessage) — the real entry points, no
//     direct store writes beyond the persist half the gateway itself makes.
//
// RED expectation on release 5fc34298e: the polite stop phase lands fast
// (the parked first turn honours its cancellation), so the record reads
// stopped-clear while still inside the shrunk grace wall-clock. The inbound
// path then takes the revive branch (pkg/agent/steering.go::
// reviveInactiveInbound → ReviveStoppedSession) and DISPATCHES A NEW TURN on
// the message — observable as a second provider call — and no disposition is
// ever written: the agent starts a turn on the message, exactly the fail
// condition. The in-flight-fence refusal (steering.go:617-627) does not
// apply: that branch covers a fence still in flight, not the landed shape
// this row sends into.
//
// PLAN (elicify-test-writing step 1): row 1 is the CA's in-grace window;
// row 2 is the control (a message after the grace has expired is handled
// normally — must pass on release, and after the fix). Determinism: waits on
// the lifecycle record and the provider counter, never on a fixed sleep —
// the single wall-clock wait is row 2's grace expiry, which is wall-clock by
// definition (shrunk 3 s → 1 s, slept 1.3 s). What would break these rows
// (mutations, deferred to CHECK): removing the in-grace discard entirely
// (row 1's never-turn assert catches it); widening the discard to ALL input
// (row 2's control catches it); labelling without removing from the queue
// (row 1's never-turn assert catches the turn the queue would still start).

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

// grace1512 is the shrunk Stop grace (cancel.go:38 declares the production
// var shrinkable for tests). 1 s keeps the row fast while leaving a wide,
// deterministic wall-clock window for a message sent milliseconds after the
// stop landed.
const grace1512 = 1 * time.Second

// stopGrace1512Setup boots the shared #2181 steer fixture (real loop, real
// stores, real delegation edge; the first turn parks until its stop cancels
// it) and shrinks the grace before any Stop runs.
func stopGrace1512Setup(t *testing.T) (*AgentLoop, *sr2181ParkedProvider, string) {
	t.Helper()
	al, prov, parentID := newSR2181Loop(t, 1 /* parks: the first turn only */, false)
	sr2181Launch(t, al, parentID)
	prov.awaitEntered2181(t, 1, "the helper's first turn")
	old := cancelHardAbortDelay
	cancelHardAbortDelay = grace1512
	t.Cleanup(func() { cancelHardAbortDelay = old })
	return al, prov, parentID
}

// sr1512Stop is the person's Stop through the real one-stop entry
// (stop_session.go::StopSession), verbatim call shape.
func sr1512Stop(t *testing.T, al *AgentLoop) {
	t.Helper()
	by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: "r1512-person"}
	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sr2181HelperSession, By: by, Channel: "webchat",
		HooksFor: func(string) CancelHooks { return CancelHooks{} },
	})
	require.NoError(t, err, "SETUP: the person's Stop errored: %v", err)
	require.NotEmpty(t, res.Selected, "SETUP: the Stop stamped nothing")
	require.Empty(t, res.Report.Unreachable, "SETUP: the Stop could not reach the helper")
}

// sr1512AwaitLanded waits (condition, not sleep) until the stop has LANDED
// — the record reads LifecycleStopped with the fence cleared — which on this
// fixture happens within milliseconds of the Stop and therefore well inside
// the shrunk grace.
func sr1512AwaitLanded(t *testing.T, al *AgentLoop) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return err == nil && rec.State == session.LifecycleStopped && rec.Stop == nil
	}, 10*time.Second, 20*time.Millisecond,
		"SETUP: the stop never landed (state never reached LifecycleStopped with the fence cleared)")
}

// sr1512Send is the person's composer send through the real inbound path:
// the two halves the WebSocket chat handler writes, in the same order —
// (1) the transcript entry persist with its client id, (2)
// enqueueSteeringFromMessage.
func sr1512Send(t *testing.T, al *AgentLoop, entryID, content string) {
	t.Helper()
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	require.NoError(t, store.AppendTranscriptWithProvenance(sr2181HelperSession, session.TranscriptEntry{
		ID:              entryID,
		Role:            "user",
		AgentID:         sr2181HelperID,
		Content:         content,
		Timestamp:       time.Now().UTC(),
		ClientMessageID: entryID + "-client",
	}, "r1512-user"), "SETUP: the browser-side user entry did not persist")
	require.NoError(t, al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "chat-" + sr2181HelperSession,
		Content:       content,
		SessionID:     sr2181HelperSession,
		SessionKey:    "agent:" + sr2181HelperID + ":session:" + sr2181HelperSession,
		GatewayUserID: "r1512-user",
	}), "SETUP: the send was refused before reaching the session")
}

// TestStopGraceMessage_DiscardedNotRun_1512 — row 1: a message sent INSIDE
// the Stop grace (the record already reads stopped-clear, the grace timer has
// not expired) must never run; it must be dropped and labelled discarded.
func TestStopGraceMessage_DiscardedNotRun_1512(t *testing.T) {
	// Release expectation: RED — the inbound path takes the revive branch
	// (steering.go::reviveInactiveInbound → ReviveStoppedSession) on the
	// landed stopped record and dispatches a NEW TURN on the message
	// (observable as a second provider call), and no disposition is written.
	al, prov, _ := stopGrace1512Setup(t)
	sr1512Stop(t, al)
	sr1512AwaitLanded(t, al)

	// Inside the grace: the wall-clock since the Stop is milliseconds (the
	// landed observation above), far below the shrunk 1 s grace.
	const msg1512 = `r1512-msg: you must never run; the stop landed first.`
	sr1512Send(t, al, "r1512-entry-1", msg1512)

	// Observable 1 — the decisive one: NO turn ever runs on the message. The
	// window covers the shrunken grace three times over plus a settle margin,
	// so a late (hard-abort-time) pickup cannot hide from it.
	require.Never(t, func() bool {
		return prov.enteredCount() >= 2
	}, 3*grace1512+2*time.Second, 20*time.Millisecond,
		"the message started a turn after the Stop — the CA pass value says a message inside the "+
			"grace must NOT run (issue #1512: the agent starts a turn on that message)")

	// Observable 2 — the discard treatment: the archive entry is labelled
	// discarded with the stopped-before-delivery reason (the
	// discardUndeliveredHumanInput treatment: RecordInputDiscarded). The
	// window allows the fix to label at the grace's end (hard-abort time).
	require.Eventually(t, func() bool {
		store := al.GetSessionStore()
		require.NotNil(t, store)
		dispositions, err := store.InputDispositions(sr2181HelperSession)
		if err != nil {
			return false
		}
		disp, ok := dispositions["r1512-entry-1"]
		if !ok {
			return false
		}
		return disp.State == session.InputStateDiscarded &&
			disp.Reason == session.InputReasonStoppedBeforeDelivery
	}, 5*grace1512, 20*time.Millisecond,
		"the message was never labelled discarded (want InputState %q / reason %q) — the CA pass "+
			"value says in-grace input is dropped and reported the same way as queued steering at "+
			"Stop (discardUndeliveredHumanInput: removed from the queue, archive entry labelled "+
			"discarded)", session.InputStateDiscarded, session.InputReasonStoppedBeforeDelivery)

	// Reporting and reply authority, pinned as far as the fixture can see:
	// the message arrived AFTER StopSession returned, so the Stop result
	// cannot carry a DiscardedInput for it — the durable report of record is
	// the disposition above. DiscardRequest is a documented no-op for a
	// message without a capture (stop_discard_input.go), and an ordinary
	// composer message has none, so the reply-authority revoke has no
	// ledger-observable on this shape; the fix's live reporting surface
	// (hook or event) is its own choice — this row pins the CA-named
	// user-visible facts: it never runs, and it is labelled discarded.
}

// TestStopGraceMessage_AfterGraceRunsNormally_1512 — row 2, the control: a
// message sent AFTER the turn has fully ended and the grace has expired is
// handled normally (a new turn runs and answers; nothing is discarded). Must
// pass on release, and must keep passing after the fix — the discard is for
// the grace window only.
func TestStopGraceMessage_AfterGraceRunsNormally_1512(t *testing.T) {
	al, prov, _ := stopGrace1512Setup(t)
	sr1512Stop(t, al)
	sr1512AwaitLanded(t, al)

	// Let the grace expire: the grace is wall-clock by definition, so this is
	// the row's one deliberate wall-clock wait (shrunk 3 s → 1 s; slept
	// 1.3 s).
	time.Sleep(grace1512 + 300*time.Millisecond)

	// Now the message is ordinary input: the normal path runs it.
	const ctrl1512 = `r1512-ctrl: answer me normally now.`
	sr1512Send(t, al, "r1512-entry-2", ctrl1512)
	prov.awaitEntered2181(t, 2, "the post-grace turn")
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return err == nil && rec.Terminal()
	}, 20*time.Second, 20*time.Millisecond, "the post-grace turn never finished")

	// And it was NOT discarded: post-grace input is handled normally.
	store := al.GetSessionStore()
	require.NotNil(t, store)
	dispositions, err := store.InputDispositions(sr2181HelperSession)
	require.NoError(t, err)
	_, discarded := dispositions["r1512-entry-2"]
	require.False(t, discarded,
		"the post-grace control message was discarded — the CA pass value scopes the drop to the "+
			"grace window only; input after the grace is handled normally (issue #1512 control row)")
}
