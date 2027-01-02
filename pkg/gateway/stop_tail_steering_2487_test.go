// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #2487 fault 2 — the stopped turn began from a message that arrived in
// the tail of the turn before. The person presses Stop, one of the turn's two
// fetch calls is held in its save, and the turn must still end for the person
// within the same bound as an ordinary stopped turn: one explicit payload-less
// save notice and a failed done for the stopped turn within 7 s of the Stop
// (wsStopExpiryBound), with no provider-timeout error claiming the model
// provider timed out.
//
// ORACLE: issue #2487 (a stopped turn ends for the person even when the
// held save delays its end; the end must not depend on which message started
// the turn) and the existing outside-the-program terminal bound already used
// by TestWSStopExpiry_StopArmedBeforeArchiveHold_EndsOldTurn
// (wsStopExpiryGrace + 3 s + 1 s = wsStopExpiryBound from the Stop).
//
// WINDOW: the tail-steering order is forced, not raced. The warmup turn's
// turn-end event is held by the event sync tap installed here; the next
// message is sent while that tap holds the turn open, so the turn is still
// in-turn and the message is steered into its steering queue
// (EventKindInterruptReceived proves the queue push before the tap releases).
// The released turn then drains the steered message as a continuation turn,
// which is the stopped turn under test. Expected RED on the pre-change tree.

package gateway

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// TestStopTailSteeredTurn_EndsWithinBound_2487 stops a turn that began from a
// message steered into the tail of the turn before, with one fetch save held,
// and requires the same terminal frames within the same bound as an ordinary
// stopped turn. Expected RED on the pre-change tree.
func TestStopTailSteeredTurn_EndsWithinBound_2487(t *testing.T) {
	a, b := newWSStopExpiryBody(), newWSStopExpiryBody()
	mux := http.NewServeMux()
	mux.Handle("/a", a)
	mux.Handle("/b", b)
	fetchOrigin := httptest.NewServer(mux)
	t.Cleanup(fetchOrigin.Close)
	t.Cleanup(func() { a.release(); b.release() })
	provider := &wsStopExpiryProvider{urls: [2]string{fetchOrigin.URL + "/a", fetchOrigin.URL + "/b"}}
	h, _, cookie := newWSStopExpiryHandler(t, provider)
	store := h.agentLoop.GetSessionStore()
	require.NotNil(t, store, "SETUP OPEN: real shared chat store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", wsStopExpiryAgent)
	require.NoError(t, err)
	sid := meta.ID
	owner := wsStopExpiryUser
	require.NoError(t, store.SetMeta(sid, session.MetaPatch{Owner: &owner}))

	// Hold the warmup turn's end and watch the steering queue push. The tap
	// runs synchronously on the emitting goroutine: the turn end blocks the
	// warmup turn's worker goroutine, and the steering event confirms the
	// tail-steered message is in the queue before the turn end is released.
	warmEndHeld := make(chan struct{})
	releaseWarmEnd := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWarmEnd) }) }
	steerQueued := make(chan struct{})
	var heldOnce, steerOnce sync.Once
	base := h.hubSyncTap
	h.agentLoop.SetEventSyncTap(func(evt agent.Event) {
		switch evt.Kind {
		case agent.EventKindTurnEnd:
			if p, ok := evt.Payload.(agent.TurnEndPayload); ok && p.SessionID == sid {
				first := false
				heldOnce.Do(func() { first = true; close(warmEndHeld) })
				if first {
					<-releaseWarmEnd
					base(evt)
					return
				}
			}
		case agent.EventKindInterruptReceived:
			if p, ok := evt.Payload.(agent.InterruptReceivedPayload); ok &&
				p.Kind == agent.InterruptKindSteering && p.ContentLen == len(wsStopExpiryOld) {
				steerOnce.Do(func() { close(steerQueued) })
			}
		}
		base(evt)
	})
	t.Cleanup(func() {
		release()
		h.agentLoop.SetEventSyncTap(h.hubSyncTap)
	})

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Cleanup(h.Wait)
	browser := &sendOriginSrv{srv: srv, cookie: cookie}
	conn := browser.dialBrowserConn(t)
	read := startWSStopExpiryRead(t, conn)
	read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: authenticate browser socket", wsStopExpiryKind("session_state"))
	require.NoError(t, conn.WriteJSON(generated.AttachSessionFrame{Type: "attach_session", SessionId: sid}))
	attached := read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: complete actual socket attach", wsStopExpiryKind("catch_up_complete"))
	catchUp := decodeWSStopExpiry[generated.CatchUpCompleteFrame](t, attached)
	require.Equal(t, sid, catchUp.SessionId)
	require.NotEqual(t, "live_only", catchUp.Mode, "SETUP OPEN: attach must not conceal a failed history load")

	// Warmup turn. Its end is held by the tap right after it was sent.
	sendWSStopExpiryMessage(t, conn, sid, uuid.NewString(), wsStopExpiryWarm)
	warmTurn := wsStopExpiryTurn(t, read, sid, "SETUP OPEN: live warmup turn")
	select {
	case <-warmEndHeld:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("SETUP OPEN: the warmup turn never reached its turn end")
	}

	// The tail-steered message arrives while the warmup turn is still in-turn
	// (its end is held), so it is steered into that turn's queue.
	sendWSStopExpiryMessage(t, conn, sid, uuid.NewString(), wsStopExpiryOld)
	select {
	case <-steerQueued:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("SETUP OPEN: the tail message was never steered into the warmup turn's queue")
	}

	// Release the warmup turn's end: the warmup completes and the turn drains
	// the steered message as a continuation turn — the stopped turn under test.
	release()
	warmDone := decodeWSStopExpiry[generated.DoneFrame](t, read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: warmup completed after its held end was released", func(f wsStopExpiryFrame) bool {
		if f.kind != "done" {
			return false
		}
		done := decodeWSStopExpiry[generated.DoneFrame](t, f)
		return done.SessionId == sid && wsStopExpiryValue(done.TurnId) == warmTurn
	}))
	require.False(t, warmDone.Stats != nil && wsStopExpiryValue(warmDone.Stats.TurnFailed), "SETUP OPEN: warmup turn failed")

	oldTurn := wsStopExpiryTurn(t, read, sid, "SETUP OPEN: continuation turn started from the tail-steered message")
	require.NotEqual(t, warmTurn, oldTurn, "SETUP OPEN: the tail-steered message must begin its own turn")
	oldStart := len(read.frames)
	for _, body := range []*wsStopExpiryBody{a, b} {
		select {
		case <-body.entered:
		case <-time.After(busDeliveryTimeout):
			t.Fatal("SETUP OPEN: both real fetch bodies must enter before either body is released")
		}
	}
	target, running, found, err := store.LocateChatToolCall(sid, wsStopExpiryA)
	require.NoError(t, err)
	require.True(t, found, "SETUP OPEN: A must already have a durable running record")
	require.Equal(t, "running", running.Status, "SETUP OPEN: A body has not been released")
	require.NotEqual(t, session.ArchiveAddress{}, target)
	_, bRunning, bFound, err := store.LocateChatToolCall(sid, wsStopExpiryB)
	require.NoError(t, err)
	require.True(t, bFound, "SETUP OPEN: B must also have its own running record")
	require.Equal(t, "running", bRunning.Status)
	require.Same(t, store, h.agentLoop.ResolveSessionStore(sid), "SETUP OPEN: warm the same metadata cache Stop will read")
	hold := armWSStopExpiryHold(t, store, sid, target)
	t.Cleanup(func() { hold.release(); a.release(); b.release() })

	graceful, stopSent := sendWSStopExpiryCancel(t, conn, read, sid, oldTurn)
	require.NoError(t, conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	read.mustWait(stopSent.Add(wsStopExpiryGrace), "SETUP OPEN: same-socket application Pong while A is gated", wsStopExpiryKind("pong"))
	a.release()
	hold.await(t, stopSent.Add(wsStopExpiryGrace))
	heldAt := time.Now()
	hold.check(t)
	if !observeWSStopExpiryTerminal(t, read, oldStart, sid, oldTurn, graceful.at, heldAt) {
		t.Fatal("issue #2487 fault 2: a stopped turn that began from a message steered into the tail of the turn before must end for the person within the same bound as an ordinary stopped turn (one payload-less save notice and a failed done within 7s of the Stop)")
	}
	// Success path: release the held write so the turn can finish cleanly.
	hold.release()
	b.release()
	hold.check(t)
}
