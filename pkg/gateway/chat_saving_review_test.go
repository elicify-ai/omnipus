// Chat-saving review tests in the gateway: one failing test for each fault
// the code and silent-failure reviews found in the saving change, written
// from docs/internal/specs/chat-saving-spec.md (FR-002 S3/S4 refusal sentence
// and the wait-position table) — not from a repair.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

func reviewErrorFrames(t *testing.T, frames []map[string]any) []generated.ErrorFrame {
	t.Helper()
	var out []generated.ErrorFrame
	for _, frame := range frames {
		if frame["type"] != "error" {
			continue
		}
		raw, err := json.Marshal(frame)
		require.NoError(t, err)
		var ef generated.ErrorFrame
		require.NoError(t, json.Unmarshal(raw, &ef))
		out = append(out, ef)
	}
	return out
}

// A chat whose save was refused must answer the next WebSocket message with
// the agreed refusal sentence (spec FR-002 S4), not the generic save wording.
func TestWebSocketNextMessageInRefusedChatShowsAgreedRefusalSentence(t *testing.T) {
	handler, _, wc := newIssue1090BoundHarness(t, 4000)
	handler.handleChatMessageWithClientID(context.Background(), "review-refused-chat", "",
		"the first message", "mia", nil, "", "", "cid-first-ok", nil, wc)
	first := issue1090DrainQueuedFrames(t, wc)
	sid := issue1090StartedSessionID(t, first)

	store := handler.agentLoop.GetSessionStore()
	require.NotNil(t, store)
	ledger := newSavAGatewayLedger()
	ledger.install(store)
	refusal := errors.New("simulated disk refusal")
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if call.SessionID == sid && !call.IsDir && filepath.Base(call.Path) == "transcript.jsonl" {
			return refusal
		}
		return nil
	}
	// Latch the chat's refusal with one real strict write.
	seedErr := store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID: "review-seed", Role: "user", AgentID: "mia", Content: "seed", Timestamp: time.Now().UTC(),
	})
	require.Error(t, seedErr, "SETUP: the seeded strict append must be refused so the chat latches")
	require.True(t, session.IsChatSaveRefused(seedErr), "SETUP: the refusal must be the chat-save refusal")

	handler.handleChatMessageWithClientID(context.Background(), "review-refused-chat", sid,
		"the next message", "mia", nil, "", "", "cid-next", nil, wc)
	frames := issue1090DrainQueuedFrames(t, wc)

	assert.NotContains(t, issue1090FrameTypes(frames), "user_message", "a refused message must not be echoed as saved")
	errFrames := reviewErrorFrames(t, frames)
	require.Len(t, errFrames, 1, "the refused send must produce exactly one error frame; frames=%v", frames)
	assert.Equal(t, session.ChatSaveRefusedReply, errFrames[0].Message,
		"the next message of a refused chat must show the agreed refusal sentence, not the generic save wording")
	cid := "cid-next"
	assert.Equal(t, &cid, errFrames[0].ClientMessageId, "the refusal must correlate the sender's message")
}

// A first message whose own save is refused must also get the agreed refusal
// sentence (spec FR-002 S4), never the generic "Could not save message" or
// "Delivery not confirmed" wording.
func TestWebSocketFirstMessageWithRefusedSaveShowsAgreedRefusalSentence(t *testing.T) {
	handler, _, wc := newIssue1090BoundHarness(t, 4000)
	store := handler.agentLoop.GetSessionStore()
	require.NotNil(t, store)
	ledger := newSavAGatewayLedger()
	ledger.install(store)
	refusal := errors.New("simulated disk refusal")
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if !call.IsDir && filepath.Base(call.Path) == "transcript.jsonl" {
			return refusal
		}
		return nil
	}

	handler.handleChatMessageWithClientID(context.Background(), "review-first-refused-chat", "",
		"the first message", "mia", nil, "", "", "cid-first-refused", nil, wc)
	frames := issue1090DrainQueuedFrames(t, wc)

	types := issue1090FrameTypes(frames)
	assert.NotContains(t, types, "session_started", "a refused first message must not acknowledge a session")
	assert.NotContains(t, types, "user_message", "a refused first message must not be echoed as saved")
	errFrames := reviewErrorFrames(t, frames)
	require.Len(t, errFrames, 1, "the refused first send must produce exactly one error frame; frames=%v", frames)
	assert.Equal(t, session.ChatSaveRefusedReply, errFrames[0].Message,
		"a refused first message must show the agreed refusal sentence, not the generic save wording")
	cid := "cid-first-refused"
	assert.Equal(t, &cid, errFrames[0].ClientMessageId, "the refusal must correlate the sender's message")
}

// A normal streamed turn waits once, in Finalize, after its answer and the
// beforeDone notices (spec FR-002 wait table, "Normal streamed": not an extra
// wait for a later signal on that path). While an earlier chat write is still
// unconfirmed on a slow drive, the turn-end signal must already be emitted —
// there is no wait at turn end — and only afterwards does Finalize write the
// answer, its stop notice and the turn_canceled marker in that order and wait.
func TestStreamedStoppedTurnWaitsOnceAfterAnswerAndNotices(t *testing.T) {
	const answerText = "Partial response before"
	const noticeText = "This turn was stopped before it finished."
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "blocking-stream-model"},
				MaxTokens:    4096,
			},
			List: []config.AgentConfig{{ID: "mia", Home: t.TempDir()}},
		},
	}
	msgBus := bus.NewMessageBus()
	provider := &blockingStreamingProvider{startedStreaming: make(chan struct{})}
	al := mustAgentLoop(t, cfg, msgBus, provider)

	ctx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		if err := al.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.Logf("agent loop Run exited: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancelRun()
		select {
		case <-runDone:
		case <-time.After(cancelTestTurnStartDeadline):
			t.Logf("agent loop Run did not exit within %v of cancel", cancelTestTurnStartDeadline)
		}
	})
	time.Sleep(20 * time.Millisecond)

	handler := newWSHandler(msgBus, al, "")
	msgBus.SetStreamDelegate(handler)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Cleanup(handler.Wait)

	conn := dialTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)

	msg := wsClientFrameTestHelper{Type: "message", Content: "please write a long essay", AgentID: "mia"}
	data, err := json.Marshal(msg)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	started := readFrameOfType(t, conn, "session_started", cancelTestTurnStartDeadline)
	sessionID := started.SessionID
	require.NotEmpty(t, sessionID, "session_started must carry a non-empty session_id")
	tokenFrame := readFrameOfType(t, conn, "token", cancelTestTurnStartDeadline)
	require.NotEmpty(t, tokenFrame.Content, "token frame must carry the streamed chunk")

	store := al.GetSessionStore()
	require.NotNil(t, store, "session store must exist")
	require.NoError(t, store.WaitSaved(context.Background(), sessionID),
		"SETUP: the turn's earlier writes must be confirmed before the hold is armed")

	// Wrap the handler's hub tap: record the root turn-end signal, then let the
	// hub publish as usual.
	endSignal := make(chan agent.TurnEndStatus, 4)
	al.SetEventSyncTap(func(evt agent.Event) {
		if evt.Kind == agent.EventKindTurnEnd {
			if p, ok := evt.Payload.(agent.TurnEndPayload); ok && p.SessionID == sessionID && p.IsRoot {
				select {
				case endSignal <- p.Status:
				default:
				}
			}
		}
		handler.hubSyncTap(evt)
	})
	t.Cleanup(func() { al.SetEventSyncTap(handler.hubSyncTap) })

	ledger := newSavAGatewayLedger()
	ledger.install(store)
	hub := handler.hubs.lookup(sessionID)
	require.NotNil(t, hub, "SETUP: the streamed chat must have its real hub")
	liveObs := newSavAGwObserver(ledger)
	_, boundLive := hub.bindLive(liveObs)
	require.True(t, boundLive, "SETUP: the live observer must bind to the real hub")

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	entered := make(chan struct{})
	var enteredOnce sync.Once
	finalGate := make(chan struct{})
	var finalGateOnce sync.Once
	releaseFinalGate := func() { finalGateOnce.Do(func() { close(finalGate) }) }
	t.Cleanup(releaseFinalGate)
	finalEntered := make(chan struct{})
	var finalEnteredOnce sync.Once
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if call.SessionID == sessionID && !call.IsDir && filepath.Base(call.Path) == "transcript.jsonl" {
			if strings.Contains(call.Text, answerText) {
				finalEnteredOnce.Do(func() { close(finalEntered) })
				<-finalGate
				return nil
			}
			enteredOnce.Do(func() { close(entered) })
			<-gate
		}
		return nil
	}

	// Leave one chat write admitted but unconfirmed on the slow drive before
	// the Stop: an own-turn write opts out of its immediate confirmation wait.
	_, writeErr := store.AppendTranscriptAddressedContext(session.WithTurnWaitsLater(context.Background()), sessionID,
		session.TranscriptEntry{
			ID: "review-early-unconfirmed", Role: "user", AgentID: "mia",
			Content: "an earlier write left unconfirmed", Timestamp: time.Now().UTC(),
		})
	require.NoError(t, writeErr, "SETUP: the earlier write is admitted without waiting")
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatalf("the earlier write's confirmation was never reached through the store's confirmation path (seam never reached)")
	}

	_, stopErr := al.StopSession(context.Background(), agent.StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-review-user"},
		Channel:   "web",
	})
	require.NoError(t, stopErr, "Stop must be accepted on the streamed turn")

	select {
	case status := <-endSignal:
		assert.NotEqual(t, agent.TurnEndStatusCompleted, status, "a stopped turn must not report a completed status")
	case <-time.After(3 * time.Second):
		t.Fatalf("the stopped streamed turn did not emit its end-of-turn signal while an earlier write was unconfirmed: the turn waits at turn end before its answer and notices are written")
	}

	releaseGate()
	select {
	case <-finalEntered:
	case <-time.After(4 * time.Second):
		t.Fatalf("the final answer's confirmation was never reached after the earlier write was released (seam never reached)")
	}
	// The final answer's save is now held. The real frames sent to a bound
	// client must contain no done and no save error until the save is
	// confirmed: a done published before confirmation would already be in the
	// observer's snapshot here.
	heldFrames, _, _ := liveObs.snapshot()
	assert.Zero(t, savAGwCountType(heldFrames, "done"),
		"a done frame was published before the final answer's save was confirmed")
	assert.Empty(t, framesOfType(t, heldFrames, "error"),
		"a save error was shown while the final answer's save was still held")
	releaseFinalGate()
	done := readFrameOfType(t, conn, "done", cancelTestTurnStartDeadline)
	assert.Equal(t, sessionID, done.SessionID, "the done frame belongs to the stopped chat")
	liveObs.waitType(t, "done", "the done frame must reach the bound live observer")
	doneSnap := liveObs.firstSnapOf("done")
	require.NotNil(t, doneSnap, "the done frame's ledger snapshot was not captured at publication")
	assert.Empty(t, savAGwRequiredCutProblem(doneSnap, sessionID, answerText),
		"at the moment the done frame went out, the stopped answer's save must be confirmed")

	textPath := filepath.Join(store.BaseDir(), sessionID, "transcript.jsonl")
	raw, rerr := os.ReadFile(textPath)
	require.NoError(t, rerr)
	finalText := string(raw)
	answerIdx := strings.Index(finalText, answerText)
	noticeIdx := strings.Index(finalText, noticeText)
	markerIdx := strings.Index(finalText, `"type":"turn_canceled"`)
	require.GreaterOrEqual(t, answerIdx, 0, "the answer must be in the transcript; got %q", finalText)
	require.GreaterOrEqual(t, noticeIdx, 0, "the stop notice must be in the transcript; got %q", finalText)
	require.GreaterOrEqual(t, markerIdx, 0, "the turn_canceled marker must be in the transcript; got %q", finalText)
	assert.Less(t, answerIdx, noticeIdx, "the answer must be written before its stop notice")
	assert.Less(t, noticeIdx, markerIdx, "the stop notice must be written before the turn_canceled marker")
}
