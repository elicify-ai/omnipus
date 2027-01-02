// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #2487 guard for the #1512 rule — a message a person sends BEFORE the
// stopped turn's end was sent keeps today's discard treatment: it never runs,
// its archived row is labelled discarded with the stopped-before-delivery
// reason, and the person's tab receives the live message_status discarded
// report naming the message.
//
// ORACLE: issue #1512 (a message sent while the Stop winds the session down
// must not run after the Stop; it is dropped and reported like the queued
// input the Stop discarded) and the message_status contract
// (contracts/components/schemas/MessageStatusFrame.yaml). The issue #2487
// change moves the decision point to the moment the end of the stopped turn is
// sent; a message that arrives before that moment must behave exactly as
// before.
//
// WINDOW: the winding-down shape is held open deterministically by a first
// turn parked inside the model provider that ignores cancellation; the stopped
// turn's end (its done frame) cannot be sent until that parked turn is
// released, so the guard message is always sent before the end was sent.
// Expected GREEN before and after the change.

package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const stopBeforeEndClientID = "client-2487-before-end"

type stopBeforeEndConnFrame struct {
	kind string
	raw  []byte
}

// readStopBeforeEndFrames drains the bound test connection until keep reports
// true for the frames read so far, or the bound passes.
func readStopBeforeEndFrames(t *testing.T, wc *wsConn, by time.Time, keep func(seen []stopBeforeEndConnFrame) bool) []stopBeforeEndConnFrame {
	t.Helper()
	var seen []stopBeforeEndConnFrame
	for !keep(seen) {
		remaining := time.Until(by)
		if remaining <= 0 {
			break
		}
		select {
		case raw := <-wc.sendCh:
			var envelope struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(raw, &envelope), "every frame on the bound connection is JSON")
			seen = append(seen, stopBeforeEndConnFrame{kind: envelope.Type, raw: raw})
		case <-time.After(remaining):
			return seen
		}
	}
	return seen
}

// stopBeforeEndDiscardIndex returns the index of the message_status discarded
// frame for clientID, or -1.
func stopBeforeEndDiscardIndex(t *testing.T, seen []stopBeforeEndConnFrame, clientID string) int {
	t.Helper()
	for i, f := range seen {
		if f.kind != string(generated.WsFrameTypeMessageStatus) {
			continue
		}
		var status generated.MessageStatusFrame
		if json.Unmarshal(f.raw, &status) != nil {
			continue
		}
		if status.ClientMessageId == clientID && status.State == string(session.InputStateDiscarded) {
			return i
		}
	}
	return -1
}

func stopBeforeEndKinds(seen []stopBeforeEndConnFrame) []string {
	kinds := make([]string, 0, len(seen))
	for _, f := range seen {
		kinds = append(kinds, f.kind)
	}
	return kinds
}

// stopBeforeEndStreamProvider parks the first turn at the model provider (the
// process edge) and ignores cancellation, holding the issue #2487
// winding-down window open, and also implements providers.StreamingProvider.
// A webchat turn takes the streaming path in the running app, so the stopped
// turn's end is the done frame its streamer publishes in Finalize.
type stopBeforeEndStreamProvider struct {
	*stopGrace1512GatewayProvider
}

func (p *stopBeforeEndStreamProvider) ChatStream(ctx context.Context, messages []providers.Message,
	defs []providers.ToolDefinition, model string, opts map[string]any,
	_ func(string), _ providers.OnToolCallProgress,
) (*providers.LLMResponse, error) {
	return p.Chat(ctx, messages, defs, model, opts)
}

var _ providers.StreamingProvider = (*stopBeforeEndStreamProvider)(nil)

// stopBeforeEndGatewaySetup boots the real web surface for the issue #2487
// guard with the streaming wiring of the running app: the message bus
// delegates streaming to the WS handler, the handler owns its webchat
// channel, and the parked provider streams. The first turn parks inside
// ChatStream, so its done frame can only be sent after the test releases it.
func stopBeforeEndGatewaySetup(t *testing.T) (*WSHandler, *wsConn, string, *stopGrace1512GatewayProvider) {
	t.Helper()
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	handler, _ := newTestWSHandlerForModelName(t, mb)

	park := &stopGrace1512GatewayProvider{release: make(chan struct{})}
	inst, ok := handler.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the chat agent is not registered")
	inst.Provider = &stopBeforeEndStreamProvider{stopGrace1512GatewayProvider: park}

	// Issue #2487: the webchat channel and the stream delegate are what let a
	// webchat turn stream and deliver its end as a done frame, as in the
	// running app.
	handler.webchatCh = newWebchatChannel(handler)
	mb.SetStreamDelegate(handler)

	// The real inbound pump: the sends under test travel handler → bus →
	// this pump → the agent loop's inbound path — never a direct call.
	pumpCtx, cancel := context.WithCancel(context.Background())
	pumpDone := make(chan error, 1)
	go func() { pumpDone <- handler.agentLoop.Run(pumpCtx) }()
	t.Cleanup(func() {
		park.release1512() // runs first: the parked turn must exit before the pump joins
		cancel()
		select {
		case err := <-pumpDone:
			require.NoError(t, err, "the real inbound pump shut down cleanly")
		case <-time.After(15 * time.Second):
			t.Error("the real inbound pump did not join during cleanup")
		}
	})

	// The first send creates the session through the real intake and its
	// turn parks, holding the winding-down window open.
	wc := makeTestConn()
	handler.handleChatMessageWithClientID(context.Background(), stopGrace1512ChatID, "",
		"start the turn that will be stopped", "mia", nil, "", "", "client-1512-first", nil, wc)
	received := readMessageStatusFrames(t, wc, 1)
	sessionID := received[0].SessionId
	require.NotEmpty(t, sessionID, "SETUP: the first send created no session")
	bindTestConnToSession(handler, stopGrace1512ChatID, sessionID, wc)

	require.Eventually(t, func() bool { return park.enteredCount() >= 1 },
		15*time.Second, 20*time.Millisecond,
		"SETUP: the first turn never reached its provider")

	return handler, wc, sessionID, park
}

// TestStopBeforeEnd_MessageStillDiscarded_2487: a message sent before the
// stopped turn's end was sent is still discarded as today and never runs.
// Expected GREEN on the pre-change tree.
func TestStopBeforeEnd_MessageStillDiscarded_2487(t *testing.T) {
	handler, wc, sessionID, park := stopBeforeEndGatewaySetup(t)

	// Read the first turn's own start before the Stop. From here on, every
	// further turn_started belongs to another turn, which must not happen.
	setup := readStopBeforeEndFrames(t, wc, time.Now().Add(busDeliveryTimeout), func(seen []stopBeforeEndConnFrame) bool {
		return len(seen) > 0 && seen[len(seen)-1].kind == "turn_started"
	})
	require.NotEmpty(t, setup, "SETUP: no frame of the first turn arrived")
	require.Equal(t, "turn_started", setup[len(setup)-1].kind,
		"SETUP: the first turn never reported its start; frames seen: %v", stopBeforeEndKinds(setup))
	var firstTurn generated.TurnStartedFrame
	require.NoError(t, json.Unmarshal(setup[len(setup)-1].raw, &firstTurn),
		"SETUP: the first turn_started frame decodes")
	firstTurnID := firstTurn.ActiveTurn.TurnId
	require.NotEmpty(t, firstTurnID, "SETUP: the first turn_started names its turn")
	stopGrace1512GatewayStop(t, handler, wc, sessionID)

	// The parked first turn has not returned from the model provider, so its
	// end (done frame) has not been sent. The guard message lands inside this
	// winding-down window: after the Stop was accepted, before the end.
	handler.handleChatMessageWithClientID(context.Background(), stopGrace1512ChatID, sessionID,
		"this message arrived before the stopped turn's end was sent", "mia", nil, "", "",
		stopBeforeEndClientID, nil, wc)

	// The message is dropped inside the window, before the old turn's end.
	by := time.Now().Add(busDeliveryTimeout)
	seen := readStopBeforeEndFrames(t, wc, by, func(seen []stopBeforeEndConnFrame) bool {
		return stopBeforeEndDiscardIndex(t, seen, stopBeforeEndClientID) >= 0
	})
	discardIdx := stopBeforeEndDiscardIndex(t, seen, stopBeforeEndClientID)
	require.GreaterOrEqual(t, discardIdx, 0,
		"issue #2487 guard (#1512): a message sent before the stopped turn's end was sent must still be reported discarded; frames seen: %v",
		stopBeforeEndKinds(seen))
	for _, f := range seen[:discardIdx] {
		require.NotEqual(t, "done", f.kind,
			"issue #2487 guard precondition: the guard message must be sent before the stopped turn's end; a done frame preceded its discard")
	}

	var echoID string
	echoCount, receivedCount := 0, 0
	var notice *generated.MessageStatusFrame
	for _, f := range seen {
		switch f.kind {
		case "user_message":
			var echo generated.UserMessageFrame
			require.NoError(t, json.Unmarshal(f.raw, &echo))
			if echo.ClientMessageId != nil && *echo.ClientMessageId == stopBeforeEndClientID {
				echoCount++
				echoID = echo.Id
				require.Equal(t, sessionID, echo.SessionId)
				require.Equal(t, "this message arrived before the stopped turn's end was sent", echo.Content)
			}
		case "message_status":
			var status generated.MessageStatusFrame
			require.NoError(t, json.Unmarshal(f.raw, &status))
			if status.ClientMessageId != stopBeforeEndClientID {
				continue
			}
			switch status.State {
			case "received":
				receivedCount++
			case string(session.InputStateDiscarded):
				copyStatus := status
				notice = &copyStatus
			}
		case "turn_started":
			t.Fatalf("issue #2487 guard (#1512): no turn may start for the in-window message before the Stop lands: %s", string(f.raw))
		}
	}
	require.Equal(t, 1, echoCount, "the in-window message has its one saved echo")
	require.Equal(t, 1, receivedCount, "the in-window message has its one received status")
	require.NotNil(t, notice, "the in-window message has its discarded report")
	require.Equal(t, sessionID, notice.SessionId, "the discarded report names the chat's session")
	require.NotNil(t, notice.Reason, "the discarded report carries its reason")
	require.Equal(t, session.InputReasonStoppedBeforeDelivery, *notice.Reason,
		"issue #1512: the in-window discard names the stopped-before-delivery reason")

	// Observable: the archived row is labelled discarded with that reason. The
	// disposition is recorded before the live report is published, so reading
	// it after the report is deterministic.
	store := handler.agentLoop.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	require.NotEmpty(t, echoID, "the in-window message's archived row has its entry id")
	dispositions, err := store.InputDispositions(sessionID)
	require.NoError(t, err)
	disp, ok := dispositions[echoID]
	require.True(t, ok, "the in-window message's archived row carries a disposition (entry %s)", echoID)
	require.Equal(t, session.InputStateDiscarded, disp.State,
		"issue #1512: the in-window message's archived row is labelled discarded")
	require.Equal(t, session.InputReasonStoppedBeforeDelivery, disp.Reason,
		"issue #1512: the archived row names the stopped-before-delivery reason")

	// Release the parked turn: the stopped turn ends, its end is sent, and the
	// Stop lands. The discarded message must not run then.
	park.release1512()
	require.Eventually(t, func() bool {
		rec, err := handler.agentLoop.GetSessionLifecycleStore().Load(sessionID)
		return err == nil && rec != nil && rec.Stopped() && rec.Stop == nil
	}, 15*time.Second, 20*time.Millisecond, "SETUP: the Stop never landed after the parked turn was released")

	tail := readStopBeforeEndFrames(t, wc, time.Now().Add(busDeliveryTimeout), func(seen []stopBeforeEndConnFrame) bool {
		for _, f := range seen {
			if f.kind == "done" {
				return true
			}
		}
		return false
	})
	sawDone := false
	for _, f := range tail {
		require.NotEqual(t, "turn_started", f.kind,
			"issue #2487 guard (#1512): a message sent before the stopped turn's end must not start a turn after the Stop lands: %s", string(f.raw))
		if f.kind == "done" {
			var done generated.DoneFrame
			require.NoError(t, json.Unmarshal(f.raw, &done), "the stopped turn's done frame decodes")
			require.Equal(t, sessionID, done.SessionId,
				"the stopped turn's done frame names its chat's session")
			require.NotNil(t, done.TurnId, "the stopped turn's done frame names its turn")
			require.Equal(t, firstTurnID, *done.TurnId,
				"issue #2487 guard: the done frame ending the winding-down window is the stopped first turn's own done")
			sawDone = true
		}
	}
	require.True(t, sawDone, "issue #2487 guard: the stopped old turn must send its done frame after the parked provider is released")

	late := readStopBeforeEndFrames(t, wc, time.Now().Add(wsStopExpiryLateWindow), func(seen []stopBeforeEndConnFrame) bool {
		for _, f := range seen {
			if f.kind == "turn_started" {
				return true
			}
		}
		return false
	})
	for _, f := range late {
		require.NotEqual(t, "turn_started", f.kind,
			"issue #2487 guard (#1512): no turn may start for the discarded message after the Stop lands: %s", string(f.raw))
	}
	require.Equal(t, 1, park.enteredCount(),
		"issue #2487 guard (#1512): the discarded in-window message must never reach the model")
}
