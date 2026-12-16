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
//
// REAIM-1512-row1 (16 Dec, CA option A ruling 11:30Z, relayed by the lead;
// R2 re-aim — the committed row 1 tested the wrong half of the window): the
// CA defines the grace window as the WINDING-DOWN window — Stop accepted,
// the turn not yet ended/unregistered; after "stop landed" a message revives
// as today. Row 1 therefore now sends BEFORE the stop lands, while the fence
// is stamped in flight (stopGrace1512SetupFenceInFlight holds that window
// open for the whole shrunk grace: the first turn ignores its cancellation,
// so only the hard abort can land the stop), and carries the
// TranscriptEntryID the real web send sets (websocket_chat.go:1055-1059 /
// :1104-1106 / :1169). The oracle is UNCHANGED — no turn ever runs on the
// message (require.Never) and it ends labelled discarded /
// stopped_before_delivery, the queued-steering-at-Stop treatment. The new
// TestStopGraceMessage_AfterLandedRevivesOnce_1512 pins the boundary from
// the landed side (revive exactly once; green on release and on the fix);
// row 2, the after-grace control, stays unchanged. Re-aimed row 1 is held
// for a cross-model checker PASS + the CA's yes before any commit.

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

// stopGrace1512SetupFenceInFlight is REAIM-1512-row1's setup (CA option A,
// ruling 16 Dec 11:30Z): the first turn IGNORES its cancellation
// (newSR2181Loop's ignoreCtx), so the polite stop cannot land it and the
// fence stays stamped in flight — Stop accepted, turn still registered —
// until the hard abort at the shrunk grace lands the stop. That holds
// option A's window open deterministically for the full shrunk grace,
// instead of the milliseconds the ctx-honouring shape leaves before the
// record reads stopped-clear.
func stopGrace1512SetupFenceInFlight(t *testing.T) (*AgentLoop, *sr2181ParkedProvider, string) {
	t.Helper()
	al, prov, parentID := newSR2181Loop(t, 1 /* parks: the first turn only */, true /* ignoreCtx: the fence stays in flight */)
	sr2181Launch(t, al, parentID)
	prov.awaitEntered2181(t, 1, "the helper's first turn")
	old := cancelHardAbortDelay
	cancelHardAbortDelay = grace1512
	t.Cleanup(func() { cancelHardAbortDelay = old })
	return al, prov, parentID
}

// sr1512AwaitFenceInFlight waits until the stop is ACCEPTED but the turn is
// still registered — option A's window: the fence stamped for the record's
// current generation while the state is still live (the in-flight fence
// shape lifecycleInFlightStopFence reads).
func sr1512AwaitFenceInFlight(t *testing.T, al *AgentLoop, sessionID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sessionID)
		return err == nil && rec.Stop != nil && rec.State != session.LifecycleStopped && !rec.Terminal()
	}, 10*time.Second, 20*time.Millisecond,
		"SETUP: the stop fence never stamped in flight (want Stop set with the state still live)")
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
// the shrunk grace. sessionID is the row's captured copy of the fixture's
// session id: testify's Eventually runs its condition on a tick goroutine
// that can outlive a TIMED-OUT call (row 1's expected release red), and the
// next row's sr2181Launch reassigns the sr2181HelperSession global — reading
// the global from a lingering closure raced the next launch (R6 receipt,
// out-2181-ta-1512-optA-1). Every closure in this file reads a captured
// local, never the global.
func sr1512AwaitLanded(t *testing.T, al *AgentLoop, sessionID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sessionID)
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

// TestStopGraceMessage_DiscardedNotRun_1512 — row 1, RE-AIMED per CA option
// A (ruling 16 Dec 11:30Z, relayed by the lead): the grace window is while
// the stopped turn is still WINDING DOWN — Stop accepted, the turn not yet
// ended/unregistered. The send therefore happens BEFORE the stop has landed,
// while the fence is stamped in flight, and carries the TranscriptEntryID
// the real web send sets (REAIM-1512-row1). Oracle unchanged: no turn ever
// runs on the message, and it ends up reported/labelled the way queued
// steering at Stop is (discarded, stopped_before_delivery).
func TestStopGraceMessage_DiscardedNotRun_1512(t *testing.T) {
	// Release expectation: RED for the option-A reason — in the fence-in-
	// flight window release does not give the message the queued-steering
	// treatment (the in-flight fence refusal, steering.go:617-627, bounces
	// the send instead of queueing it), so no disposition is ever written on
	// the stored entry; whether release refuses the enqueue or (worse) runs a
	// turn on it, the observables below decide.
	al, prov, _ := stopGrace1512SetupFenceInFlight(t)
	sessionID := sr2181HelperSession // captured: closures never read the launch global (race receipt out-2181-ta-1512-optA-1)
	sr1512Stop(t, al)
	sr1512AwaitFenceInFlight(t, al, sessionID)

	// The person's send, in the winding-down window: the fence is stamped,
	// the first turn still registered. The two halves mirror production's
	// real web send (pkg/gateway/websocket_chat.go:1055-1059 the append,
	// :1104-1106 acceptPersistedUserMessage stores the id, :1169 the inbound
	// message carries TranscriptEntryID — the id of the entry persisted two
	// lines above). The enqueue's error is OBSERVED, not asserted: option A's
	// oracle is what the session does with the message (never a turn;
	// labelled like queued steering), and release's refusal shape is a
	// finding of the run, not a setup fault.
	const msg1512 = `r1512-msg: you must never run; the stop has not landed yet.`
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	require.NoError(t, store.AppendTranscriptWithProvenance(sessionID, session.TranscriptEntry{
		ID:              "r1512-entry-1",
		Role:            "user",
		AgentID:         sr2181HelperID,
		Content:         msg1512,
		Timestamp:       time.Now().UTC(),
		ClientMessageID: "r1512-entry-1-client",
	}, "r1512-user"), "SETUP: the browser-side user entry did not persist")
	enqueueErr := al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:           "webchat",
		ChatID:            "chat-" + sessionID,
		Content:           msg1512,
		SessionID:         sessionID,
		SessionKey:        "agent:" + sr2181HelperID + ":session:" + sessionID,
		GatewayUserID:     "r1512-user",
		TranscriptEntryID: "r1512-entry-1",
	})
	t.Logf("r1512 row 1: enqueueSteeringFromMessage returned %v (release may refuse an in-flight send; option A requires the queued-steering treatment instead)", enqueueErr)

	// The send's fate was decided entirely inside the window: the inbound
	// path is synchronous (steering.go:550 — reviveInactiveInbound runs in
	// the caller's goroutine and its error is the one logged above), so
	// release's refusal ("session … is stopping (a stop is in flight for its
	// current generation); retry once the stop has landed") is the observed
	// in-window behaviour. The park is released only now so the registered
	// turn can return and the stop can land (with ignoreCtx the park holds
	// the turn until released; the hard abort at the shrunk grace is the
	// backstop). The message was sent — and decided — entirely inside the
	// winding-down window.
	prov.releaseAll()

	// The stop lands; the observables then judge what the message became.
	sr1512AwaitLanded(t, al, sessionID)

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
		dispositions, err := store.InputDispositions(sessionID)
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
		"the message was never labelled discarded (want InputState %q / reason %q) — option A "+
			"(CA ruling 16 Dec 11:30Z) requires a message sent while the stopped turn is still "+
			"winding down to be dropped and reported the same way as queued steering at Stop "+
			"(discardUndeliveredHumanInput: removed from the queue, archive entry labelled "+
			"discarded); release gives it no such treatment in the fence-in-flight window",
		session.InputStateDiscarded, session.InputReasonStoppedBeforeDelivery)

	// Reporting and reply authority, pinned as far as the fixture can see:
	// the message arrived inside the winding-down window, while StopSession
	// had already returned, so the Stop result cannot carry a DiscardedInput
	// for it — the durable report of record is the disposition above.
	// DiscardRequest is a documented no-op for a
	// message without a capture (stop_discard_input.go), and an ordinary
	// composer message has none, so the reply-authority revoke has no
	// ledger-observable on this shape; the fix's live reporting surface
	// (hook or event) is its own choice — this row pins the CA-named
	// user-visible facts: it never runs, and it is labelled discarded.
}

// TestStopGraceMessage_AfterLandedRevivesOnce_1512 — the boundary row for
// CA option A (ruling 16 Dec 11:30Z, relayed by the lead): the grace window
// is only while the stopped turn is still winding down (Stop accepted, turn
// not yet ended/unregistered); AFTER "stop landed" a message revives as
// today. This row pins that boundary from the landed side: a message sent
// the instant the record first reads stopped-clear revives the session
// exactly ONCE — one turn runs on it, the person's entry is stored exactly
// once, nothing is discarded. Expected GREEN on release (the revive path as
// it is today) and on the fix (the fix must not over-tighten into queueing
// input that arrived after the stop landed).
func TestStopGraceMessage_AfterLandedRevivesOnce_1512(t *testing.T) {
	al, prov, _ := stopGrace1512Setup(t)
	sessionID := sr2181HelperSession // captured: closures never read the launch global (race receipt out-2181-ta-1512-optA-1)
	sr1512Stop(t, al)
	sr1512AwaitLanded(t, al, sessionID)

	// Right after landed: sr1512AwaitLanded polls every 20 ms and returns the
	// moment the condition first holds, so this send lands in the first
	// instants of the post-landing world — the boundary the fix must not
	// swallow. The person's send mirrors production's two halves, including
	// the TranscriptEntryID the real web send carries after its own write
	// (pkg/gateway/websocket_chat.go:1055-1059 the append, :1104-1106
	// acceptPersistedUserMessage stores the id, :1169 the inbound message
	// carries it).
	const after1512 = `r1512-after: answer me after the stop landed.`
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	require.NoError(t, store.AppendTranscriptWithProvenance(sessionID, session.TranscriptEntry{
		ID:              "r1512-entry-3",
		Role:            "user",
		AgentID:         sr2181HelperID,
		Content:         after1512,
		Timestamp:       time.Now().UTC(),
		ClientMessageID: "r1512-entry-3-client",
	}, "r1512-user"), "SETUP: the browser-side user entry did not persist")
	require.NoError(t, al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:           "webchat",
		ChatID:            "chat-" + sessionID,
		Content:           after1512,
		SessionID:         sessionID,
		SessionKey:        "agent:" + sr2181HelperID + ":session:" + sessionID,
		GatewayUserID:     "r1512-user",
		TranscriptEntryID: "r1512-entry-3",
	}), "SETUP: the post-landing send was refused before reaching the session")

	// Exactly one turn runs on it: the revived turn enters, and no second
	// turn ever starts on the same message.
	prov.awaitEntered2181(t, 2, "the post-landing revived turn")
	require.Never(t, func() bool {
		return prov.enteredCount() >= 3
	}, 2*time.Second, 20*time.Millisecond,
		"the post-landing message started more than one turn — option A says a message sent after "+
			"the stop landed revives the session exactly once (CA ruling 16 Dec 11:30Z)")

	// The person's entry is stored exactly once, under its own client id.
	// Interpretation (REAIM-1512-row1): release's revive path additionally
	// appends the instruction TEXT as a second transcript entry (there is no
	// id-based skip before the #1231 rework), so a whole-text count is
	// #1231's oracle, deliberately not this row's; this row pins the option-A
	// boundary fact — the person's own message is stored once and runs once.
	entries, err := store.ReadTranscript(sessionID)
	require.NoError(t, err)
	own := 0
	for _, e := range entries {
		if e.ClientMessageID == "r1512-entry-3-client" {
			own++
		}
	}
	require.Equal(t, 1, own,
		"the person's post-landing message is stored %d times under its own client id (want 1) — "+
			"the message a person sends after the stop landed must revive the session with that "+
			"message stored once (CA ruling 16 Dec 11:30Z, option A)", own)

	// It ran to a normal end and was NOT discarded: post-landing input is
	// handled as today (the revive), never as in-grace input.
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sessionID)
		return err == nil && rec.Terminal()
	}, 20*time.Second, 20*time.Millisecond, "the post-landing revived turn never finished")
	dispositions, err := store.InputDispositions(sr2181HelperSession)
	require.NoError(t, err)
	_, discarded := dispositions["r1512-entry-3"]
	require.False(t, discarded,
		"the post-landing message was discarded — option A scopes the queued-steering treatment "+
			"to the winding-down window only; a message that arrives after the stop landed revives "+
			"as today (CA ruling 16 Dec 11:30Z; issue #1512 boundary row)")
}

// stopDiscardEntries1512 counts the Stop-hook map entries kept for sessionID
// — the exact fact the fix's stopDiscardHookHeld reports (its doc: "Internal
// observation point for tests: after the stop has landed it is false"). The
// scan reads keys only, under the same mutex the code uses, so it compiles
// on the red base 29dd059d2 (where the accessor does not exist yet) and on
// the cleanup commit alike, and is immune to the map's value-type change
// between them (func(DiscardedInput) → stopDiscardHookEntry).
func stopDiscardEntries1512(al *AgentLoop, sessionID string) int {
	stopDiscardHooksMu.Lock()
	defer stopDiscardHooksMu.Unlock()
	n := 0
	for k := range stopDiscardHooks {
		if k.sessionID == sessionID {
			n++
		}
	}
	return n
}

// TestStopHookEntry_RemovedAfterLanding_1512 — CA 12:15Z, relayed by the
// lead (new row, not a re-aim): after the stop lands, the per-session Stop
// hook map holds NO entry for that session. On the red base 29dd059d2 the
// entry is kept until process end (the leak); the cleanup commit removes it.
// The row polls briefly after "stop landed" so it works for the background
// cadence (stopDiscardWindowPoll 25 ms, ~8 s upper bound) and for the CA's
// event-driven ruling (removal at the stop-landing point) alike.
func TestStopHookEntry_RemovedAfterLanding_1512(t *testing.T) {
	al, _, _ := stopGrace1512Setup(t)
	sessionID := sr2181HelperSession // captured: closures never read the launch global (race receipt out-2181-ta-1512-optA-1)
	sr1512Stop(t, al)

	// SETUP guard, not the oracle: the Stop must actually have kept an entry
	// (the hook is noted during the Stop); otherwise the oracle below would
	// be green by construction.
	require.Eventually(t, func() bool {
		return stopDiscardEntries1512(al, sessionID) >= 1
	}, 2*time.Second, 20*time.Millisecond,
		"SETUP: the Stop kept no Stop-hook map entry, so there is nothing whose removal this row could pin")

	sr1512AwaitLanded(t, al, sessionID)

	// THE ORACLE (CA 12:15Z): once the stop has landed the map holds no entry
	// for this session. 5 s (the lead's bound) covers the event-driven
	// removal at the landing point and the poll cadence comfortably.
	require.Eventually(t, func() bool {
		return stopDiscardEntries1512(al, sessionID) == 0
	}, 5*time.Second, 25*time.Millisecond,
		"the per-session Stop hook map still holds an entry for the landed session — CA 12:15Z: "+
			"after the stop lands the map holds no entry; on the red base the kept entry leaks a "+
			"per-session hook until process end (issue #1512, note 3)")
}

// TestStopGraceMessage_AfterGraceRunsNormally_1512 — row 2, the control: a
// message sent AFTER the turn has fully ended and the grace has expired is
// handled normally (a new turn runs and answers; nothing is discarded). Must
// pass on release, and must keep passing after the fix — the discard is for
// the grace window only.
func TestStopGraceMessage_AfterGraceRunsNormally_1512(t *testing.T) {
	al, prov, _ := stopGrace1512Setup(t)
	sessionID := sr2181HelperSession // captured: closures never read the launch global (race receipt out-2181-ta-1512-optA-1); oracle unchanged
	sr1512Stop(t, al)
	sr1512AwaitLanded(t, al, sessionID)

	// Let the grace expire: the grace is wall-clock by definition, so this is
	// the row's one deliberate wall-clock wait (shrunk 3 s → 1 s; slept
	// 1.3 s).
	time.Sleep(grace1512 + 300*time.Millisecond)

	// Now the message is ordinary input: the normal path runs it.
	const ctrl1512 = `r1512-ctrl: answer me normally now.`
	sr1512Send(t, al, "r1512-entry-2", ctrl1512)
	prov.awaitEntered2181(t, 2, "the post-grace turn")
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sessionID)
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
