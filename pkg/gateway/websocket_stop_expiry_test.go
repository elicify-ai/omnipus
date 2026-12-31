// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// #2486 B7, Dec 30 ruling: browser-observed graceful + grace + cut + margin.
	wsStopExpiryGrace = 3 * time.Second
	wsStopExpiryBound = wsStopExpiryGrace + 3*time.Second + time.Second
	// A bounded negative observation after submitting the next input. This
	// does not require the read loop to have dispatched the input yet.
	wsStopExpiryPendingWindow = 200 * time.Millisecond
	// Separate post-release observation; not part of the terminal deadline
	// and not a claim that detached producers have all exited.
	wsStopExpiryLateWindow = time.Second
	wsStopExpiryAgent      = "mia"
	wsStopExpiryUser       = "b7-wire-user"
	wsStopExpiryTool       = "fetch_url"
	wsStopExpiryA          = "b7-wire-a"
	wsStopExpiryB          = "b7-wire-b"
	wsStopExpiryWarm       = "B7 establish this chat"
	wsStopExpiryWarmReply  = "B7 chat established"
	wsStopExpiryOld        = "B7 run the two fetches"
	wsStopExpiryNext       = "B7 new instruction after Stop"
	wsStopExpiryReply      = "B7 reply to the new instruction"
)

func TestWSStopExpiry_ArchiveAlreadyHeld_StillEscalatesAndEndsOldTurn(t *testing.T) {
	runWSStopExpiry(t, true)
}

func TestWSStopExpiry_StopArmedBeforeArchiveHold_EndsOldTurn(t *testing.T) {
	runWSStopExpiry(t, false)
}

// #2486 B7: both browser Stop orders terminate the same old turn without
// waiting for its already-owned write. Only the model and fetch origin are
// scripted; the chat, socket, Stop adapter, fetch tool and archive are real.
func runWSStopExpiry(t *testing.T, heldFirst bool) {
	t.Helper()
	a, b := newWSStopExpiryBody(), newWSStopExpiryBody()
	mux := http.NewServeMux()
	mux.Handle("/a", a)
	mux.Handle("/b", b)
	fetchOrigin := httptest.NewServer(mux)
	t.Cleanup(fetchOrigin.Close)
	t.Cleanup(func() { a.release(); b.release() })
	provider := &wsStopExpiryProvider{urls: [2]string{fetchOrigin.URL + "/a", fetchOrigin.URL + "/b"}}
	h, finish, cookie := newWSStopExpiryHandler(t, provider)
	t.Cleanup(func() { a.release(); b.release() })
	store := h.agentLoop.GetSessionStore()
	require.NotNil(t, store, "SETUP OPEN: real shared chat store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", wsStopExpiryAgent)
	require.NoError(t, err)
	sid, owner := meta.ID, wsStopExpiryUser
	require.NoError(t, store.SetMeta(sid, session.MetaPatch{Owner: &owner}))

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

	sendWSStopExpiryMessage(t, conn, sid, uuid.NewString(), wsStopExpiryWarm)
	warmTurn := wsStopExpiryTurn(t, read, sid, "SETUP OPEN: live warmup turn")
	warm := decodeWSStopExpiry[generated.DoneFrame](t, read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: warmup completed", wsStopExpiryKind("done")))
	require.Equal(t, sid, warm.SessionId)
	require.Equal(t, warmTurn, wsStopExpiryValue(warm.TurnId))
	require.NotNil(t, warm.Stats, "SETUP OPEN: warmup must use ordinary live completion")
	require.False(t, wsStopExpiryValue(warm.Stats.TurnFailed), "SETUP OPEN: warmup failed")
	require.Equal(t, 3, wsStopExpiryValue(warm.Stats.SessionTokensTotal), "SETUP OPEN: ordinary live done must have a known nonzero usage total")

	sendWSStopExpiryMessage(t, conn, sid, uuid.NewString(), wsStopExpiryOld)
	oldTurn := wsStopExpiryTurn(t, read, sid, "SETUP OPEN: live old turn identity")
	require.NotEqual(t, warmTurn, oldTurn)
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
	bTarget, bRunning, bFound, err := store.LocateChatToolCall(sid, wsStopExpiryB)
	require.NoError(t, err)
	require.True(t, bFound, "SETUP OPEN: B must also have its own running record")
	require.Equal(t, "running", bRunning.Status)
	require.NotEqual(t, target, bTarget)
	require.Same(t, store, h.agentLoop.ResolveSessionStore(sid), "SETUP OPEN: warm the same metadata cache Stop will read")
	hold := armWSStopExpiryHold(t, store, sid, target)
	// Release everything before socket/runtime cleanup even on assertion failure.
	t.Cleanup(func() { hold.release(); a.release(); b.release() })
	var heldAt time.Time
	if heldFirst {
		a.release()
		hold.await(t, time.Now().Add(busDeliveryTimeout))
		heldAt = time.Now()
	}

	graceful, stopSent := sendWSStopExpiryCancel(t, conn, read, sid, oldTurn)
	if !heldFirst {
		// A is still gated. An application Pong after graceful proves that
		// the synchronous Stop handler returned, not when the cut expires.
		require.NoError(t, conn.WriteJSON(generated.PingFrame{Type: "ping"}))
		beforeEscalation := stopSent.Add(wsStopExpiryGrace)
		read.mustWait(beforeEscalation, "SETUP OPEN: Stop-first same-socket application Pong while A is gated", wsStopExpiryKind("pong"))
		a.release()
		hold.await(t, beforeEscalation)
		heldAt = time.Now()
	}
	// No Pong above for held-first: the moved status write can still block
	// the socket reader while escalation publishes to its separate writer.
	hold.check(t)
	if !observeWSStopExpiryTerminal(t, read, oldStart, sid, oldTurn, graceful.at, heldAt) {
		t.Log("B7_FOLLOWUP attempted=false: terminal prerequisites not met; cleanup releases the write")
		return
	}

	clientID := uuid.NewString()
	sendWSStopExpiryMessage(t, conn, sid, clientID, wsStopExpiryNext)
	// Keep draining this same socket. A premature frame is a failure, even
	// if the client might eventually receive the right reply as well.
	premature, found := read.wait(time.Now().Add(wsStopExpiryPendingWindow), func(f wsStopExpiryFrame) bool {
		return wsStopExpiryNextEvidence(t, f, sid, clientID) || f.kind == "token" || f.kind == "turn_started"
	})
	require.NoError(t, read.err, "B7: socket must stay connected during the pending observation")
	require.False(t, found, "B7: no confirmation, new turn or reply while held; got %s", premature.kind)
	require.Equal(t, []string{wsStopExpiryWarm, wsStopExpiryOld}, provider.prompts(), "B7: no new model call before write release")
	releasedAt := time.Now()
	hold.release()
	b.release()

	nextTurn := wsStopExpiryTurn(t, read, sid, "B7: distinct same-chat turn after releasing A")
	require.NotEqual(t, oldTurn, nextTurn, "B7: the next input is not part of the stopped turn")
	read.mustWait(time.Now().Add(busDeliveryTimeout), "B7: new turn must end after release", func(f wsStopExpiryFrame) bool {
		if f.kind != "done" {
			return false
		}
		done := decodeWSStopExpiry[generated.DoneFrame](t, f)
		return done.SessionId == sid && wsStopExpiryValue(done.TurnId) == nextTurn
	})
	// Keep the socket through shutdown of the inbound worker and outbound
	// relay, then put a last Pong behind the already-published frames.
	finish()
	require.NoError(t, conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	pong := read.mustWait(time.Now().Add(busDeliveryTimeout), "B7: drain queued live frames through the post-turn Pong", wsStopExpiryKind("pong"))
	// Pong fences already queued frames, not future writes by detached work.
	// Keep listening through a separate bounded late window on this socket.
	read.wait(pong.at.Add(wsStopExpiryLateWindow), func(wsStopExpiryFrame) bool { return false })
	require.NoError(t, read.err, "B7: socket must stay connected through the late-duplicate observation")
	assertWSStopExpiryFollowup(t, read.frames[oldStart:], sid, oldTurn, nextTurn, clientID, releasedAt, store)
	assertWSStopExpirySavedEnds(t, store, sid, target, bTarget)
	require.Equal(t, []string{wsStopExpiryWarm, wsStopExpiryOld, wsStopExpiryNext}, provider.prompts(), "B7: exactly one new provider call for the next input")
	require.False(t, provider.nextAt().Before(releasedAt), "B7: the next provider call started before release")
	require.Equal(t, int32(1), a.requests.Load(), "SETUP OPEN: exactly one real fetch of A")
	require.Equal(t, int32(1), b.requests.Load(), "SETUP OPEN: exactly one real fetch of B")
	hold.check(t)
}

func sendWSStopExpiryMessage(t *testing.T, conn *websocket.Conn, sid, clientID, content string) {
	t.Helper()
	agentID := wsStopExpiryAgent
	require.NoError(t, conn.WriteJSON(generated.MessageFrame{
		Type: "message", SessionId: &sid, AgentId: &agentID, ClientMessageId: &clientID, Content: content,
		Origin: &generated.SendOrigin{Kind: "chat", SessionId: &sid},
	}))
}

func sendWSStopExpiryCancel(t *testing.T, conn *websocket.Conn, read *wsStopExpiryRead, sid, turnID string) (wsStopExpiryFrame, time.Time) {
	t.Helper()
	clientID := uuid.NewString()
	frame := generated.CancelFrame{
		Type: "cancel", SessionId: sid, ClientFrameId: &clientID,
		Origin: &generated.SendOrigin{Kind: "chat", SessionId: &sid},
	}
	// The SPA sends a zero-text checkpoint on a live turn without narration.
	wsStopExpiryInit(&frame.Shown).TurnId = &turnID
	sentAt := time.Now()
	require.NoError(t, conn.WriteJSON(frame))
	by := sentAt.Add(busDeliveryTimeout)
	ack := read.mustWait(by, "SETUP OPEN: browser Stop command_received", wsStopExpiryKind("command_received"))
	require.Equal(t, generated.CommandReceivedFrame{Type: "command_received", Command: "cancel", ClientFrameId: clientID, SessionId: sid},
		decodeWSStopExpiry[generated.CommandReceivedFrame](t, ack), "SETUP OPEN: precise browser Stop correlation")
	graceful := read.mustWait(by, "SETUP OPEN: correlated live Stop must enter graceful", wsStopExpiryKind("cancel_stage"))
	stage := decodeWSStopExpiry[generated.CancelStageFrame](t, graceful)
	require.Equal(t, sid, stage.SessionId)
	require.Equal(t, "graceful", stage.Stage)
	require.NotNil(t, stage.Seq, "SETUP OPEN: graceful must come from the attached live chat")
	return graceful, sentAt
}

func observeWSStopExpiryTerminal(t *testing.T, read *wsStopExpiryRead, oldStart int, sid, oldTurn string, gracefulAt, heldAt time.Time) bool {
	t.Helper()
	// #2486 B7: independently observe both frames over one bounded timeline.
	// Even a wrong error must not end the observation before checking old done.
	read.wait(gracefulAt.Add(wsStopExpiryBound), func(wsStopExpiryFrame) bool { return false })
	var errorsSeen, exactNotice, doneSeen, exactOld, goodOld, providerTimeouts int
	var noticeSeq, doneSeq int64
	var noticeIndex, doneIndex int
	var errorKinds, doneShapes []string
	for i, f := range read.frames[oldStart:] {
		inWindow := !f.at.Before(gracefulAt) && !f.at.Before(heldAt)
		switch f.kind {
		case "error":
			errorsSeen++
			var notice generated.ErrorFrame
			if err := json.Unmarshal(f.data, &notice); err != nil {
				errorKinds = append(errorKinds, "invalid error frame")
				continue
			}
			kind := "payload-less"
			_, hasPayload := f.raw["payload"]
			if hasPayload {
				kind = "payload present"
			}
			if notice.Payload != nil {
				kind = notice.Payload.LlmError.Code
				if kind == string(agent.CodeTurnTimedOut) {
					providerTimeouts++
				}
			}
			errorKinds = append(errorKinds, kind)
			if inWindow && !hasPayload && notice.Message == agent.MessageNotSavedReply &&
				wsStopExpiryValue(notice.SessionId) == sid && wsStopExpiryValue(notice.Seq) > 0 &&
				notice.ClientMessageId == nil && notice.FirstMessageError == nil {
				exactNotice++
				noticeSeq, noticeIndex = *notice.Seq, i
			}
		case "done":
			doneSeen++
			var done generated.DoneFrame
			if err := json.Unmarshal(f.data, &done); err != nil {
				doneShapes = append(doneShapes, "invalid done frame")
				continue
			}
			if done.SessionId != sid || wsStopExpiryValue(done.TurnId) != oldTurn {
				doneShapes = append(doneShapes, "different session or turn")
				continue
			}
			exactOld++
			var stats map[string]json.RawMessage
			statsErr := json.Unmarshal(f.raw["stats"], &stats)
			_, hasTotal := stats["session_tokens_total"]
			failed := done.Stats != nil && wsStopExpiryValue(done.Stats.TurnFailed)
			sequenced := wsStopExpiryValue(done.Seq) > 0
			doneShapes = append(doneShapes, fmt.Sprintf("failed=%t session_tokens_total_present=%t sequenced=%t while_held=%t", failed, hasTotal, sequenced, inWindow))
			if inWindow && failed && statsErr == nil && !hasTotal && sequenced {
				goodOld++
				doneSeq, doneIndex = *done.Seq, i
			}
		}
	}
	t.Logf("B7_NOTICE exact_while_held=%d error_frames=%d turn_timed_out=%d error_kinds=%q", exactNotice, errorsSeen, providerTimeouts, errorKinds)
	t.Logf("B7_OLD_DONE exact_old=%d valid_while_held=%d done_frames=%d shapes=%q", exactOld, goodOld, doneSeen, doneShapes)
	if read.err != nil {
		t.Errorf("WIRE OPEN: socket failed before the complete B7 terminal observation: %v", read.err)
		return false
	}
	ok := true
	if exactNotice != 1 || errorsSeen != 1 || providerTimeouts != 0 {
		t.Errorf("B7 external terminal bound: want exactly one explicit payload-less save notice and no other error within 7s of graceful while A is held; got %d exact, %d errors, %d turn_timed_out", exactNotice, errorsSeen, providerTimeouts)
		ok = false
	}
	if exactOld != 1 || goodOld != 1 || doneSeen != 1 {
		t.Errorf("B7 external terminal bound: want exactly one old done with turn_failed and no session_tokens_total within 7s of graceful while A is held; got %d exact old, %d valid, %d done frames", exactOld, goodOld, doneSeen)
		ok = false
	}
	if exactNotice == 1 && goodOld == 1 && (noticeIndex >= doneIndex || noticeSeq >= doneSeq) {
		t.Errorf("B7: the explicit notice must precede the old done in both wire order and sequence; notice seq=%d, done seq=%d", noticeSeq, doneSeq)
		ok = false
	}
	return ok
}

func wsStopExpiryNextEvidence(t *testing.T, f wsStopExpiryFrame, sid, clientID string) bool {
	t.Helper()
	switch f.kind {
	case "user_message":
		echo := decodeWSStopExpiry[generated.UserMessageFrame](t, f)
		return echo.SessionId == sid && (wsStopExpiryValue(echo.ClientMessageId) == clientID || echo.Content == wsStopExpiryNext)
	case "message_status":
		status := decodeWSStopExpiry[generated.MessageStatusFrame](t, f)
		return status.SessionId == sid && status.ClientMessageId == clientID
	}
	return false
}

func assertWSStopExpiryFollowup(t *testing.T, frames []wsStopExpiryFrame, sid, oldTurn, nextTurn, clientID string, releasedAt time.Time, store *session.UnifiedStore) {
	t.Helper()
	var oldDone, nextDone, errs, echoes, received, starts int
	var reply, echoID string
	for _, f := range frames {
		switch f.kind {
		case "turn_started":
			start := decodeWSStopExpiry[generated.TurnStartedFrame](t, f)
			require.False(t, f.at.Before(releasedAt), "B7: no new turn can start before release")
			require.Equal(t, nextTurn, start.ActiveTurn.TurnId)
			require.Equal(t, 1, received, "B7: the saved send is confirmed before work starts")
			starts++
		case "error":
			errs++ // Isolated attached chat; the wire error has no turn_id.
		case "done":
			done := decodeWSStopExpiry[generated.DoneFrame](t, f)
			require.Equal(t, sid, done.SessionId)
			switch wsStopExpiryValue(done.TurnId) {
			case oldTurn:
				oldDone++
			case nextTurn:
				require.False(t, done.Stats != nil && wsStopExpiryValue(done.Stats.TurnFailed), "B7: follow-up turn must succeed")
				nextDone++
			default:
				t.Fatalf("B7: unexpected or unkeyed live done: %v", f.raw)
			}
		case "tool_call_result", "tool_result_projection":
			t.Fatalf("B7: no old tool result may publish while the append is held or when released: %v", f.raw)
		case "user_message":
			if wsStopExpiryNextEvidence(t, f, sid, clientID) {
				echo := decodeWSStopExpiry[generated.UserMessageFrame](t, f)
				require.False(t, f.at.Before(releasedAt), "B7: no saved echo before release")
				require.Equal(t, clientID, wsStopExpiryValue(echo.ClientMessageId))
				require.Equal(t, wsStopExpiryNext, echo.Content)
				echoID = echo.Id
				echoes++
			}
		case "message_status":
			if wsStopExpiryNextEvidence(t, f, sid, clientID) {
				status := decodeWSStopExpiry[generated.MessageStatusFrame](t, f)
				require.False(t, f.at.Before(releasedAt), "B7: no server status for the pending message before release")
				require.NotEqual(t, "failed", status.State)
				if status.State == "received" {
					require.Equal(t, 1, echoes, "B7: received follows the one saved echo")
					received++
				}
			}
		case "token":
			token := decodeWSStopExpiry[generated.TokenFrame](t, f)
			require.False(t, f.at.Before(releasedAt), "B7: no reply before release")
			require.Equal(t, sid, token.SessionId)
			require.Equal(t, nextTurn, wsStopExpiryValue(token.TurnId), "B7: no late old answer tokens")
			reply += token.Content
		}
	}
	require.Equal(t, 1, errs, "B7: one live save error, no late second error")
	require.Equal(t, 1, oldDone, "B7: one old done, no duplicate after release")
	require.Equal(t, 1, starts, "B7: exactly one next turn")
	require.Equal(t, 1, nextDone, "B7: exactly one next completion")
	require.Equal(t, 1, echoes, "B7: one durable echo for the queued send")
	require.Equal(t, 1, received, "B7: received describes the same saved send, not a second confirmation")
	require.Equal(t, wsStopExpiryReply, reply, "B7: exactly one new live reply")

	meta, err := store.GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, session.StatusActive, meta.Status, "B7: chat is active after release")
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var savedIDs []string
	for _, entry := range entries {
		if entry.Role == "user" && (entry.ClientMessageID == clientID || entry.Content == wsStopExpiryNext) {
			require.Equal(t, clientID, entry.ClientMessageID)
			require.Equal(t, wsStopExpiryNext, entry.Content)
			savedIDs = append(savedIDs, entry.ID)
		}
	}
	require.NotEmpty(t, echoID)
	require.Equal(t, []string{echoID}, savedIDs, "B7: echo refers to the one actual persisted send")
}

func assertWSStopExpirySavedEnds(t *testing.T, store *session.UnifiedStore, sid string, aTarget, bTarget session.ArchiveAddress) {
	t.Helper()
	addr, a, found, err := store.LocateChatToolCall(sid, wsStopExpiryA)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, aTarget, addr, "B7: release lets only the original settlement finish")
	require.Equal(t, "success", a.Status, "B7: the previously owned A write finishes silently")
	addr, b, found, err := store.LocateChatToolCall(sid, wsStopExpiryB)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, bTarget, addr)
	require.Equal(t, "running", b.Status, "B7: expiry must not fabricate or save a delayed end for unresolved B")
}

// The callback records relevant invocations, including a wrong store, address,
// status, or second hit for A. It never parks B and never touches storage.
// A hard-cut cancelled settlement through the same writer cannot satisfy this.
type wsStopExpiryWitness struct {
	store  *session.UnifiedStore
	sid    string
	target session.ArchiveAddress
	callID session.ToolCallID
	status string
}

type wsStopExpiryHold struct {
	want     wsStopExpiryWitness
	first    chan wsStopExpiryWitness
	unblock  chan struct{}
	release  func()
	observed atomic.Int32
}

func armWSStopExpiryHold(t *testing.T, store *session.UnifiedStore, sid string, target session.ArchiveAddress) *wsStopExpiryHold {
	h := &wsStopExpiryHold{
		want:  wsStopExpiryWitness{store, sid, target, wsStopExpiryA, "success"},
		first: make(chan wsStopExpiryWitness, 1), unblock: make(chan struct{}),
	}
	h.release = sync.OnceFunc(func() { close(h.unblock) })
	session.SetToolCallSettleHoldForTest(func(s *session.UnifiedStore, chat string, addr session.ArchiveAddress, id session.ToolCallID, status string) {
		if id != wsStopExpiryA && (s != store || chat != sid || addr != target) {
			return // B's own target and unrelated calls are not A's witness.
		}
		if s != store && chat != sid {
			return // A different fixture/session is not part of this test.
		}
		got := wsStopExpiryWitness{s, chat, addr, id, status}
		if h.observed.Add(1) != 1 {
			return
		}
		h.first <- got
		if got == h.want {
			<-h.unblock
		}
	})
	t.Cleanup(func() { h.release(); session.SetToolCallSettleHoldForTest(nil) })
	return h
}

func (h *wsStopExpiryHold) await(t *testing.T, by time.Time) {
	t.Helper()
	timer := time.NewTimer(time.Until(by))
	defer timer.Stop()
	select {
	case got := <-h.first:
		require.True(t, time.Now().Before(by), "SETUP OPEN: A's ordinary owned append reached too late")
		require.True(t, h.want == got,
			"SETUP OPEN: want exact ordinary A settlement (store %p chat %s target %v call %s status success); got (store %p chat %s target %v call %s status %s)",
			h.want.store, h.want.sid, h.want.target, h.want.callID, got.store, got.sid, got.target, got.callID, got.status)
	case <-timer.C:
		t.Fatal("SETUP OPEN: A never reached the exact ordinary success append while owning the chat lock")
	}
}

func (h *wsStopExpiryHold) check(t *testing.T) {
	t.Helper()
	require.Equal(t, int32(1), h.observed.Load(), "B7: one exact A write witness and no extra A settlement through the archive writer")
}

type wsStopExpiryBody struct {
	entered  chan struct{}
	gate     chan struct{}
	release  func()
	requests atomic.Int32
}

func newWSStopExpiryBody() *wsStopExpiryBody {
	b := &wsStopExpiryBody{entered: make(chan struct{}), gate: make(chan struct{})}
	b.release = sync.OnceFunc(func() { close(b.gate) })
	return b
}

func (b *wsStopExpiryBody) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	if b.requests.Add(1) != 1 {
		http.Error(w, "duplicate fixture fetch", http.StatusInternalServerError)
		return
	}
	close(b.entered)
	<-b.gate
	w.Header().Set("Content-Type", "text/plain")
	_, _ = io.WriteString(w, "B7 ordinary fetch body")
}

type wsStopExpiryProvider struct {
	urls      [2]string
	mu        sync.Mutex
	calls     []string
	nextStart time.Time
}

func (*wsStopExpiryProvider) GetDefaultModel() string { return terminalMessageModel }

func (p *wsStopExpiryProvider) prompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

func (p *wsStopExpiryProvider) nextAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nextStart
}

func (p *wsStopExpiryProvider) Chat(_ context.Context, messages []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	started := time.Now()
	var prompt string
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && !messages[i].Volatile {
			prompt = messages[i].Content
			break
		}
	}
	p.mu.Lock()
	p.calls = append(p.calls, prompt)
	step := len(p.calls)
	if step == 3 {
		p.nextStart = started
	}
	p.mu.Unlock()
	switch {
	case step == 1 && prompt == wsStopExpiryWarm:
		return &providers.LLMResponse{Content: wsStopExpiryWarmReply, FinishReason: "stop",
			Usage: &providers.UsageInfo{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}}, nil
	case step == 2 && prompt == wsStopExpiryOld:
		for _, def := range defs {
			if def.Function.Name == wsStopExpiryTool {
				return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: []providers.ToolCall{
					{ID: wsStopExpiryA, Function: &providers.FunctionCall{Name: wsStopExpiryTool, Arguments: fmt.Sprintf(`{"url":%q}`, p.urls[0])}},
					{ID: wsStopExpiryB, Function: &providers.FunctionCall{Name: wsStopExpiryTool, Arguments: fmt.Sprintf(`{"url":%q}`, p.urls[1])}},
				}}, nil
			}
		}
		return nil, errors.New("B7 fixture: real fetch_url was not offered")
	case step == 3 && prompt == wsStopExpiryNext:
		return &providers.LLMResponse{Content: wsStopExpiryReply, FinishReason: "stop"}, nil
	default:
		return nil, fmt.Errorf("B7 fixture: unexpected model request %d, latest user message %q", step, prompt)
	}
}

func (p *wsStopExpiryProvider) ChatStream(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any, onChunk func(string), _ providers.OnToolCallProgress) (*providers.LLMResponse, error) {
	response, err := p.Chat(ctx, messages, defs, model, opts)
	if err == nil && response.Content != "" {
		onChunk(response.Content)
	}
	return response, err
}

func newWSStopExpiryHandler(t *testing.T, provider providers.LLMProvider) (*WSHandler, func(), string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv("OMNIPUS_HOME", home)
	cookie, _ := laneCSeedStoreUser(t, home, wsStopExpiryUser)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Users: []config.UserConfig{{Username: wsStopExpiryUser}}},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{DefaultModel: config.DefaultModel{Model: terminalMessageModel}, MaxTokens: 4096, MaxToolIterations: 4},
			List:     []config.AgentConfig{{ID: wsStopExpiryAgent}},
		},
	}
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustAgentLoop(t, cfg, mb, provider)
	fetch, err := tools.NewWebFetchToolWithConfig(50_000, "", "", 0, []string{"127.0.0.0/8"})
	require.NoError(t, err)
	al.RegisterTool(fetch)
	offerToolLevels(al.GetConfig(), wsStopExpiryTool)
	inst, ok := al.GetRegistry().GetAgent(wsStopExpiryAgent)
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{wsStopExpiryTool: config.ToolPolicyAllow}})
	h := newWSHandler(mb, al, "")
	mb.SetStreamDelegate(h)
	w := newWebchatChannel(h)
	h.webchatCh = w

	ctx, cancel := context.WithCancel(context.Background())
	runDone, relayDone := make(chan error, 1), make(chan error, 1)
	drain := make(chan struct{})
	go func() { runDone <- al.Run(ctx) }()
	go func() { relayDone <- relayWSStopExpiryOutbound(mb, w, drain) }()
	finish := sync.OnceFunc(func() {
		cancel()
		wsStopExpiryJoin(t, runDone, "agent loop")
		close(drain)
		wsStopExpiryJoin(t, relayDone, "outbound relay")
	})
	t.Cleanup(finish)
	return h, finish, cookie
}

func relayWSStopExpiryOutbound(mb *bus.MessageBus, w *webchatChannel, drain <-chan struct{}) error {
	deliver := func(msg bus.OutboundMessage) error {
		if msg.Channel != "webchat" {
			return fmt.Errorf("fixture: unexpected outbound channel %q", msg.Channel)
		}
		return w.Send(context.Background(), msg)
	}
	for {
		select {
		case msg, ok := <-mb.OutboundChan():
			if !ok {
				return nil
			}
			if err := deliver(msg); err != nil {
				return err
			}
		case <-drain: // Inbound workers have returned: flush already queued replies.
			for {
				select {
				case msg, ok := <-mb.OutboundChan():
					if !ok {
						return nil
					}
					if err := deliver(msg); err != nil {
						return err
					}
				default:
					return nil
				}
			}
		}
	}
}

func wsStopExpiryJoin(t *testing.T, ch <-chan error, label string) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("fixture: %s exited: %v", label, err)
		}
	case <-time.After(busDeliveryTimeout):
		t.Errorf("fixture: %s did not exit", label)
	}
}

// read owns the only ReadMessage goroutine. Deadlines are for observations,
// not socket reads; a timed wait never poisons this connection for later steps.
type wsStopExpiryFrame struct {
	kind string
	at   time.Time
	data []byte
	raw  map[string]json.RawMessage
}

type wsStopExpiryRead struct {
	t         *testing.T
	incoming  <-chan wsStopExpiryFrame
	failure   <-chan error
	frames    []wsStopExpiryFrame
	lookahead *wsStopExpiryFrame
	err       error
}

func startWSStopExpiryRead(t *testing.T, conn *websocket.Conn) *wsStopExpiryRead {
	incoming, failure := make(chan wsStopExpiryFrame, 128), make(chan error, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, data, err := conn.ReadMessage()
			at := time.Now() // Retains Go's monotonic clock component.
			if err != nil {
				failure <- err
				return
			}
			f := wsStopExpiryFrame{at: at, data: data}
			if err := json.Unmarshal(data, &f.raw); err != nil {
				failure <- err
				return
			}
			if err := json.Unmarshal(f.raw["type"], &f.kind); err != nil {
				failure <- err
				return
			}
			select {
			case incoming <- f:
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		_ = conn.Close()
		select {
		case <-done:
		case <-time.After(busDeliveryTimeout):
			t.Error("fixture: WebSocket reader did not exit")
		}
	})
	return &wsStopExpiryRead{t: t, incoming: incoming, failure: failure}
}

func (r *wsStopExpiryRead) wait(by time.Time, match func(wsStopExpiryFrame) bool) (wsStopExpiryFrame, bool) {
	r.t.Helper()
	timer := time.NewTimer(time.Until(by))
	defer timer.Stop()
	for {
		var f wsStopExpiryFrame
		if r.lookahead != nil {
			f, r.lookahead = *r.lookahead, nil
		} else {
			select { // Prefer an already-read frame to the waiter timer.
			case f = <-r.incoming:
			default:
				if r.err != nil || !time.Now().Before(by) {
					select {
					case r.err = <-r.failure:
					default:
					}
					return wsStopExpiryFrame{}, false
				}
				select {
				case f = <-r.incoming:
				case r.err = <-r.failure:
					continue // Drain any earlier frames before reporting the failure.
				case <-timer.C:
					continue // Recheck the queue, then the absolute boundary.
				}
			}
		}
		if f.at.After(by) {
			r.lookahead = &f // A bounded observation must not consume the next phase's frame.
			return wsStopExpiryFrame{}, false
		}
		r.frames = append(r.frames, f)
		if match(f) {
			return f, true
		}
	}
}

func (r *wsStopExpiryRead) mustWait(by time.Time, why string, match func(wsStopExpiryFrame) bool) wsStopExpiryFrame {
	r.t.Helper()
	f, ok := r.wait(by, match)
	if !ok {
		kinds := make([]string, 0, len(r.frames))
		for _, seen := range r.frames {
			kinds = append(kinds, seen.kind)
		}
		r.t.Fatalf("%s; socket error: %v; wire frames: %s", why, r.err, strings.Join(kinds, ", "))
	}
	return f
}

func decodeWSStopExpiry[T any](t *testing.T, f wsStopExpiryFrame) T {
	t.Helper()
	var value T
	require.NoError(t, json.Unmarshal(f.data, &value), "decode actual %s frame", f.kind)
	return value
}

func wsStopExpiryKind(kind string) func(wsStopExpiryFrame) bool {
	return func(f wsStopExpiryFrame) bool { return f.kind == kind }
}

func wsStopExpiryTurn(t *testing.T, read *wsStopExpiryRead, sid, why string) string {
	t.Helper()
	f := read.mustWait(time.Now().Add(busDeliveryTimeout), why, wsStopExpiryKind("turn_started"))
	started := decodeWSStopExpiry[generated.TurnStartedFrame](t, f)
	require.Equal(t, sid, started.SessionId)
	require.Equal(t, wsStopExpiryAgent, started.ActiveTurn.AgentId)
	require.NotEmpty(t, started.ActiveTurn.TurnId)
	return started.ActiveTurn.TurnId
}

func wsStopExpiryValue[T any](ptr *T) (value T) {
	if ptr != nil {
		return *ptr
	}
	return value
}

func wsStopExpiryInit[T any](ptr **T) *T {
	*ptr = new(T)
	return *ptr
}
