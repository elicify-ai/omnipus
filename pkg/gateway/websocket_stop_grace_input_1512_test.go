// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #1512 follow-on (test-only): the two rows the release coverage
// stops short of. Release already proves, from the agent-loop side, that a
// message a person sends while a Stop is still winding the session down is
// discarded and no model is called (the committed #1512 rows in pkg/agent).
// Still missing as tests:
//
//   - TestStopGraceGatewaySend_DiscardedNotRun_1512 — the send through the
//     REAL web intake: the WebSocket chat handler, the real bus, the real
//     inbound pump — not a direct call into the agent loop. The message
//     never runs, and its archived row is labelled discarded with the
//     stopped-before-delivery reason.
//   - TestStopGraceGatewaySend_LiveDiscardNotice_1512 — the live notice the
//     person sees: their tab is told at once, a message_status frame
//     (state "discarded", reason "stopped_before_delivery") naming the
//     message's client id, delivered through the web Stop's own
//     input-discarded reporting.
//
// ORACLE (never the code): issue #1512 — a message sent during the Stop's
// grace must not run after the Stop; the fail condition is "the agent
// starts a turn on that message". The queued-input-at-Stop treatment
// (labelled discarded / stopped_before_delivery) and the live reporting of
// a discarded message are the named behaviour this issue's fix ships.
//
// WINDOW: the winding-down shape — the Stop accepted, the fence stamped,
// the stopped turn not yet ended. It is held open deterministically by a
// first turn that ignores cancellation while parked at the provider (the
// model is a process edge), so no wall-clock value is shrunk and the send
// below always lands inside the window. Expected GREEN on release.
//
// Tests cite the issue number only; they name no workspace, pod, job or
// provider.

package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// stopGrace1512ChatID is the web chat the rows write into.
const stopGrace1512ChatID = "chat-1512-stop-grace"

// stopGrace1512GatewayProvider parks the first turn at the process edge
// (the model provider) and IGNORES cancellation: the turn only exits when
// the row releases it, which is what holds the Stop's winding-down window
// open deterministically.
type stopGrace1512GatewayProvider struct {
	mu      sync.Mutex
	entered int
	release chan struct{}
	once    sync.Once
}

func (p *stopGrace1512GatewayProvider) Chat(_ context.Context, _ []providers.Message,
	_ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.entered++
	p.mu.Unlock()
	<-p.release
	return &providers.LLMResponse{Content: "the parked first turn finished"}, nil
}

func (*stopGrace1512GatewayProvider) GetDefaultModel() string {
	return "stop-grace-1512-gateway"
}

func (p *stopGrace1512GatewayProvider) enteredCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entered
}

func (p *stopGrace1512GatewayProvider) release1512() {
	p.once.Do(func() { close(p.release) })
}

// stopGrace1512GatewaySetup boots the real web surface: a WS handler on a
// real agent loop, the real inbound pump consuming the bus (production's
// own consumption path), and a first turn parked inside the window. The
// test connection is bound to the session's hub, so live frames reach it.
func stopGrace1512GatewaySetup(t *testing.T) (*WSHandler, *wsConn, string, *stopGrace1512GatewayProvider) {
	t.Helper()
	handler, _ := newTestWSHandlerForModelName(t, bus.NewMessageBus())

	park := &stopGrace1512GatewayProvider{release: make(chan struct{})}
	inst, ok := handler.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the chat agent is not registered")
	inst.Provider = park

	// The real inbound pump: the send under test travels handler → bus →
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

// stopGrace1512GatewayStop is the person's Stop through the real web
// surface (the one entry that wires the input-discarded reporting), then
// waits for the winding-down shape: the fence stamped, the parked turn not
// yet ended.
func stopGrace1512GatewayStop(t *testing.T, handler *WSHandler, wc *wsConn, sessionID string) {
	t.Helper()
	_, cascaded, outcome, _, err := handler.requestScopedStop(wc, sessionID, false)
	require.NoError(t, err, "SETUP: the person's Stop through the web surface errored")
	// Issue #1512: the winding-down window this helper waits for only exists
	// after a CLAIMED cancel that durably stamped the session's lifecycle.
	// outcome.Fired is false exactly when no live, unclaimed turn existed
	// for the session at all, and cascaded false means no durable lifecycle
	// cascade ran — in either state the fence below would never stamp and
	// the scenario would be meaningless, so the helper refuses to set it up
	// on those terms.
	require.True(t, outcome.Fired,
		"issue #1512: the person's Stop must claim the live turn; the cancel outcome says nothing was claimed, so the winding-down window cannot exist")
	require.True(t, cascaded,
		"issue #1512: the Stop must run the durable lifecycle cascade that stamps the fence the winding-down window is observed through")
	require.Eventually(t, func() bool {
		rec, loadErr := handler.agentLoop.GetSessionLifecycleStore().Load(sessionID)
		return loadErr == nil && rec != nil && rec.Stop != nil &&
			!rec.Terminal() && rec.State != session.LifecycleStopped
	}, 10*time.Second, 20*time.Millisecond,
		"SETUP: the stop fence never stamped in flight (Stop accepted, the turn not yet ended)")
}

// TestStopGraceGatewaySend_DiscardedNotRun_1512 — the send through the REAL
// web intake: a message sent while the Stop winds the session down is
// dropped and reported the same way as the queued input the Stop discarded,
// and no turn ever runs on it. Expected GREEN on release.
func TestStopGraceGatewaySend_DiscardedNotRun_1512(t *testing.T) {
	handler, wc, sessionID, park := stopGrace1512GatewaySetup(t)
	stopGrace1512GatewayStop(t, handler, wc, sessionID)

	// The person's send, INSIDE the winding-down window, through the real
	// web intake (handler → bus → the real pump) — the surface the committed
	// agent-loop row replaces with a direct call into the loop. The frame
	// names the existing chat's session id, exactly what the web client
	// sends for a chat that already exists.
	handler.handleChatMessageWithClientID(context.Background(), stopGrace1512ChatID, sessionID,
		"you must never run; the stop has not landed yet", "mia", nil, "", "",
		"client-1512-grace", nil, wc)

	// The intake persisted the message's own row under its client id.
	store := handler.agentLoop.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	var entryID string
	require.Eventually(t, func() bool {
		entries, err := store.ReadTranscript(sessionID)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.ClientMessageID == "client-1512-grace" {
				entryID = e.ID
				return true
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond,
		"SETUP: the in-window send's archived row never persisted")

	// Observable 1 — the discard treatment: the archived entry is labelled
	// discarded with the stopped-before-delivery reason.
	require.Eventually(t, func() bool {
		dispositions, err := store.InputDispositions(sessionID)
		if err != nil {
			return false
		}
		disp, ok := dispositions[entryID]
		if !ok {
			return false
		}
		return disp.State == session.InputStateDiscarded &&
			disp.Reason == session.InputReasonStoppedBeforeDelivery
	}, 10*time.Second, 20*time.Millisecond,
		"the in-window send was never labelled discarded (want state %q / reason %q) — "+
			"issue #1512: a message sent while the Stop winds the session down is dropped and "+
			"reported the same way as the queued input the Stop discarded",
		session.InputStateDiscarded, session.InputReasonStoppedBeforeDelivery)

	// The first turn is released only after the send was decided inside the
	// window; the Stop then lands.
	park.release1512()
	require.Eventually(t, func() bool {
		rec, err := handler.agentLoop.GetSessionLifecycleStore().Load(sessionID)
		return err == nil && rec != nil && rec.Stopped() && rec.Stop == nil
	}, 15*time.Second, 20*time.Millisecond, "SETUP: the stop never landed")

	// Observable 2 — the decisive one: NO turn ever runs on the message.
	// Issue #1512's fail condition ("the agent starts a turn on that
	// message") never happens.
	require.Never(t, func() bool { return park.enteredCount() >= 2 },
		3*time.Second, 20*time.Millisecond,
		"the in-window message started a turn after the Stop — issue #1512: it must be "+
			"discarded, never run")
}

// TestStopGraceGatewaySend_LiveDiscardNotice_1512 — the live notice the
// person sees: their tab is told at once that the in-window message was
// discarded, through the web Stop's own input-discarded reporting. Expected
// GREEN on release.
func TestStopGraceGatewaySend_LiveDiscardNotice_1512(t *testing.T) {
	handler, wc, sessionID, park := stopGrace1512GatewaySetup(t)
	stopGrace1512GatewayStop(t, handler, wc, sessionID)

	handler.handleChatMessageWithClientID(context.Background(), stopGrace1512ChatID, sessionID,
		"tell my tab I was dropped", "mia", nil, "", "", "client-1512-notice", nil, wc)

	// THE ORACLE: a message_status frame (state "discarded", reason
	// "stopped_before_delivery") naming this message's client id arrives on
	// the person's bound tab.
	var notice *generated.MessageStatusFrame
	deadline := time.Now().Add(10 * time.Second)
	for notice == nil && time.Now().Before(deadline) {
		select {
		case raw := <-wc.sendCh:
			var envelope struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &envelope) != nil ||
				envelope.Type != string(generated.WsFrameTypeMessageStatus) {
				continue
			}
			var frame generated.MessageStatusFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame.State == string(session.InputStateDiscarded) &&
				frame.ClientMessageId == "client-1512-notice" {
				frameCopy := frame
				notice = &frameCopy
			}
		case <-time.After(200 * time.Millisecond):
		}
	}
	require.NotNil(t, notice,
		"issue #1512: the person's tab never received the live discard notice for the "+
			"in-window message (message_status discarded, reason stopped_before_delivery, "+
			"naming the message)")
	require.Equal(t, sessionID, notice.SessionId,
		"the discard notice names the wrong session")
	require.NotNil(t, notice.Reason, "the discard notice carries no reason")
	require.Equal(t, session.InputReasonStoppedBeforeDelivery, *notice.Reason,
		"the discard notice carries the wrong reason")

	park.release1512()
}
