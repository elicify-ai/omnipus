// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #2487 — a message a person sends AFTER the stopped turn's end was
// sent, while the Stop has not landed yet. Agreed behaviour (issue #2487):
//
//   - The server decides by the moment it sends the end of the stopped turn.
//     A message that arrives before the end is sent keeps the #1512 discard
//     treatment (TestStopBeforeEnd_MessageStillDiscarded_2487).
//   - A message that arrives after the end was sent waits while the Stop has
//     not landed, and runs as an ordinary new turn exactly once when the Stop
//     lands. Its saved row is written once, not a second time.
//   - A second Stop while the message waits drops it and reports it the same
//     way a discarded message is reported today: message_status state
//     "discarded", reason "stopped_before_delivery".
//   - When the Stop can never land, the message never runs and the person is
//     told so: the message's own row reaches a terminal report.
//   - Several waiting messages run in the order they were sent.
//
// ORACLE: the agreed behaviour above and the message_status contract
// (contracts/components/schemas/MessageStatusFrame.yaml). No expected value is
// read off the implementation's output.
//
// WINDOW: "after the old turn's end was sent, before the Stop landed" is held
// open deterministically. The stopped turn's tool-call A save is held through
// the existing test seam until the stopped turn has reached its terminal
// frames on the wire; the stopped turn's turn-end event is then held by the
// event sync tap installed here, and the new message is sent while that tap
// holds the old turn open. The stop can land only when the old turn finishes,
// so it cannot have landed while the tap holds the turn. No wall-clock race
// decides any step; the one bounded window only proves the absence of a
// premature decision while the Stop is still in flight.
//
// TWO ORDERS FIXED FROM OUTSIDE:
//   - The old message must start an ordinary turn, not be steered into the
//     tail of the warmup turn. The warmup turn's returned reply reaches the
//     outbound bus only after its worker has left the turn, so the old message
//     is sent after that reply was delivered.
//   - The server must have routed a post-end message before the held turn end
//     is released. A message of another chat is published behind it on the
//     same inbound bus; once that chat's turn starts, the earlier message has
//     been routed.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	// Bounded observation window while the Stop has not landed. It is long
	// enough to see the premature discard the pre-change code sends at once
	// after the message is admitted, and to catch a turn that starts before
	// the Stop lands. It is a negative observation only, never a wait for a
	// product event.
	wsStopAfterEndWindow = 500 * time.Millisecond

	// Post-end message texts; the scripted model answers each with
	// wsStopAfterEndReply(text).
	wsStopAfterEndOne = "after the end: add the closing paragraph"
	wsStopAfterEndTwo = "after the end: name the two sources"

	// The other chat's message that proves earlier inbound messages were
	// routed. Its model call is answered but not recorded.
	wsStopAfterEndFence      = "another chat: routing fence"
	wsStopAfterEndFenceReply = "another chat: routed"
)

func wsStopAfterEndReply(prompt string) string { return "scripted reply to: " + prompt }

// wsStopAfterEndProvider scripts the model: the warmup reply, the old turn's
// two fetch calls, and one reply for every post-end message prompt it is told
// to allow. Any other call is an error, so a second model call for the same
// message (or a call for a dropped message) is visible.
type wsStopAfterEndProvider struct {
	urls  [2]string
	post  map[string]bool
	mu    sync.Mutex
	calls []string
	begun []time.Time
}

func (*wsStopAfterEndProvider) GetDefaultModel() string { return terminalMessageModel }

func (p *wsStopAfterEndProvider) prompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

func (p *wsStopAfterEndProvider) promptStarts() []time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]time.Time(nil), p.begun...)
}

func (p *wsStopAfterEndProvider) Chat(_ context.Context, messages []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	started := time.Now()
	var prompt string
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && !messages[i].Volatile {
			prompt = messages[i].Content
			break
		}
	}
	if prompt == wsStopAfterEndFence {
		return &providers.LLMResponse{Content: wsStopAfterEndFenceReply, FinishReason: "stop"}, nil
	}
	p.mu.Lock()
	p.calls = append(p.calls, prompt)
	p.begun = append(p.begun, started)
	step := len(p.calls)
	p.mu.Unlock()
	switch {
	case step == 1 && prompt == wsStopExpiryWarm:
		// The scripted warmup reply reports 2 + 1 tokens; it is the chat's
		// only model call before the old turn, so the session total is 3.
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
		return nil, errors.New("fixture: real fetch_url was not offered")
	case step >= 3 && p.post[prompt]:
		return &providers.LLMResponse{Content: wsStopAfterEndReply(prompt), FinishReason: "stop"}, nil
	default:
		return nil, fmt.Errorf("fixture: unexpected model request %d, latest user message %q", step, prompt)
	}
}

func (p *wsStopAfterEndProvider) ChatStream(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any, onChunk func(string), _ providers.OnToolCallProgress) (*providers.LLMResponse, error) {
	response, err := p.Chat(ctx, messages, defs, model, opts)
	if err == nil && response.Content != "" {
		onChunk(response.Content)
	}
	return response, err
}

// wsStopAfterEndHarness is one chat whose stopped turn has been cut and has
// reached its terminal frames on the wire, while its turn-end event is held
// open: the Stop has not landed yet.
type wsStopAfterEndHarness struct {
	t      *testing.T
	h      *WSHandler
	store  *session.UnifiedStore
	sid    string
	conn   *websocket.Conn
	read   *wsStopExpiryRead
	finish func()

	provider *wsStopAfterEndProvider
	a, b     *wsStopExpiryBody
	hold     *wsStopExpiryHold

	warmTurn string
	oldTurn  string
	oldStart int
	// postMark indexes the first frame read after the old turn's end was held.
	postMark int

	browser *sendOriginSrv

	oldEndHeld      chan struct{}
	oldEndForwarded chan struct{}
	releaseOldEnd   func()
}

func newWSStopAfterEndHarness(t *testing.T, post ...string) *wsStopAfterEndHarness {
	t.Helper()
	x := &wsStopAfterEndHarness{t: t}
	postSet := make(map[string]bool, len(post))
	for _, prompt := range post {
		postSet[prompt] = true
	}
	x.a, x.b = newWSStopExpiryBody(), newWSStopExpiryBody()
	mux := http.NewServeMux()
	mux.Handle("/a", x.a)
	mux.Handle("/b", x.b)
	fetchOrigin := httptest.NewServer(mux)
	t.Cleanup(fetchOrigin.Close)
	t.Cleanup(func() { x.a.release(); x.b.release() })
	x.provider = &wsStopAfterEndProvider{
		urls: [2]string{fetchOrigin.URL + "/a", fetchOrigin.URL + "/b"},
		post: postSet,
	}
	h, finish, cookie, replies := newWSStopAfterEndHandler(t, x.provider)
	x.h, x.finish = h, finish
	x.store = h.agentLoop.GetSessionStore()
	require.NotNil(t, x.store, "SETUP OPEN: real shared chat store")
	meta, err := x.store.NewSession(session.SessionTypeChat, "webchat", wsStopExpiryAgent)
	require.NoError(t, err)
	x.sid = meta.ID
	owner := wsStopExpiryUser
	require.NoError(t, x.store.SetMeta(x.sid, session.MetaPatch{Owner: &owner}))

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	x.browser = &sendOriginSrv{srv: srv, cookie: cookie}
	x.conn = x.browser.dialBrowserConn(t)
	x.read = startWSStopExpiryRead(t, x.conn)
	x.read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: authenticate browser socket", wsStopExpiryKind("session_state"))
	require.NoError(t, x.conn.WriteJSON(generated.AttachSessionFrame{Type: "attach_session", SessionId: x.sid}))
	attached := x.read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: complete actual socket attach", wsStopExpiryKind("catch_up_complete"))
	catchUp := decodeWSStopExpiry[generated.CatchUpCompleteFrame](t, attached)
	require.Equal(t, x.sid, catchUp.SessionId)
	require.NotEqual(t, "live_only", catchUp.Mode, "SETUP OPEN: attach must not conceal a failed history load")

	sendWSStopExpiryMessage(t, x.conn, x.sid, uuid.NewString(), wsStopExpiryWarm)
	x.warmTurn = wsStopExpiryTurn(t, x.read, x.sid, "SETUP OPEN: live warmup turn")
	warm := decodeWSStopExpiry[generated.DoneFrame](t, x.read.mustWait(time.Now().Add(busDeliveryTimeout), "SETUP OPEN: warmup completed", func(f wsStopExpiryFrame) bool {
		if f.kind != "done" {
			return false
		}
		done := decodeWSStopExpiry[generated.DoneFrame](t, f)
		return done.SessionId == x.sid && wsStopExpiryValue(done.TurnId) == x.warmTurn
	}))
	require.NotNil(t, warm.Stats, "SETUP OPEN: warmup must use ordinary live completion")
	require.False(t, wsStopExpiryValue(warm.Stats.TurnFailed), "SETUP OPEN: warmup failed")
	require.Equal(t, 3, wsStopExpiryValue(warm.Stats.SessionTokensTotal), "SETUP OPEN: ordinary live done must have a known nonzero usage total")

	// The warmup worker has left its turn once the returned reply is out.
	select {
	case got := <-replies:
		require.Equal(t, wsStopExpiryWarmReply, got, "SETUP OPEN: the first outbound reply is the warmup reply")
	case <-time.After(busDeliveryTimeout):
		t.Fatal("SETUP OPEN: the warmup reply never reached the outbound bus")
	}

	sendWSStopExpiryMessage(t, x.conn, x.sid, uuid.NewString(), wsStopExpiryOld)
	x.oldTurn = wsStopExpiryTurn(t, x.read, x.sid, "SETUP OPEN: live old turn identity")
	require.NotEqual(t, x.warmTurn, x.oldTurn)
	x.oldStart = len(x.read.frames)
	for _, body := range []*wsStopExpiryBody{x.a, x.b} {
		select {
		case <-body.entered:
		case <-time.After(busDeliveryTimeout):
			t.Fatal("SETUP OPEN: both real fetch bodies must enter before either body is released")
		}
	}
	target, running, found, err := x.store.LocateChatToolCall(x.sid, wsStopExpiryA)
	require.NoError(t, err)
	require.True(t, found, "SETUP OPEN: A must already have a durable running record")
	require.Equal(t, "running", running.Status, "SETUP OPEN: A body has not been released")
	require.NotEqual(t, session.ArchiveAddress{}, target)
	_, bRunning, bFound, err := x.store.LocateChatToolCall(x.sid, wsStopExpiryB)
	require.NoError(t, err)
	require.True(t, bFound, "SETUP OPEN: B must also have its own running record")
	require.Equal(t, "running", bRunning.Status)
	require.Same(t, x.store, h.agentLoop.ResolveSessionStore(x.sid), "SETUP OPEN: warm the same metadata cache Stop will read")
	x.hold = armWSStopExpiryHold(t, x.store, x.sid, target)
	t.Cleanup(func() { x.hold.release(); x.a.release(); x.b.release() })

	// The Stop first, while A is gated: the stopped turn's terminal frames
	// arrive while A is still held, and the turn itself stays blocked in the
	// held A settlement, so the Stop cannot land yet.
	graceful, stopSent := sendWSStopExpiryCancel(t, x.conn, x.read, x.sid, x.oldTurn)
	require.NoError(t, x.conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	x.read.mustWait(stopSent.Add(wsStopExpiryGrace), "SETUP OPEN: Stop-first same-socket application Pong while A is gated", wsStopExpiryKind("pong"))
	x.a.release()
	x.hold.await(t, stopSent.Add(wsStopExpiryGrace))
	heldAt := time.Now()
	x.hold.check(t)
	if !observeWSStopExpiryTerminal(t, x.read, x.oldStart, x.sid, x.oldTurn, graceful.at, heldAt) {
		t.Fatal("SETUP OPEN: the stopped turn must reach its terminal frames while A is held before the post-end scenario can start")
	}

	// Hold the stopped turn's end: this is the moment right after the end was
	// sent and right before the Stop can land. Everything that arrives now is
	// an after-the-end message sent while the Stop is still in flight.
	x.oldEndHeld = make(chan struct{})
	x.oldEndForwarded = make(chan struct{})
	releaseEnd := make(chan struct{})
	var releaseOnce, heldOnce, forwardedOnce sync.Once
	x.releaseOldEnd = func() { releaseOnce.Do(func() { close(releaseEnd) }) }
	base := h.hubSyncTap
	h.agentLoop.SetEventSyncTap(func(evt agent.Event) {
		if evt.Kind == agent.EventKindTurnEnd {
			if p, ok := evt.Payload.(agent.TurnEndPayload); ok && p.SessionID == x.sid {
				first := false
				heldOnce.Do(func() { first = true; close(x.oldEndHeld) })
				if first {
					<-releaseEnd
					base(evt)
					forwardedOnce.Do(func() { close(x.oldEndForwarded) })
					return
				}
			}
		}
		base(evt)
	})
	t.Cleanup(func() {
		x.releaseOldEnd()
		h.agentLoop.SetEventSyncTap(h.hubSyncTap)
	})

	// Releasing A's write and B lets the stopped turn unwind up to its held
	// turn end; the Stop still cannot land.
	x.hold.release()
	x.b.release()
	select {
	case <-x.oldEndHeld:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("SETUP OPEN: the stopped turn never reached its turn end while the Stop was pending")
	}
	x.hold.check(t)
	x.postMark = len(x.read.frames)
	return x
}

// newWSStopAfterEndHandler builds the same runtime as newWSStopExpiryHandler
// and also reports the content of every outbound reply after it was delivered.
func newWSStopAfterEndHandler(t *testing.T, provider providers.LLMProvider) (*WSHandler, func(), string, <-chan string) {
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
	stopRelay := make(chan struct{})
	replies := make(chan string, 64)
	go func() { runDone <- al.Run(ctx) }()
	deliver := func(msg bus.OutboundMessage) error {
		if msg.Channel != "webchat" {
			return fmt.Errorf("fixture: unexpected outbound channel %q", msg.Channel)
		}
		if err := w.Send(context.Background(), msg); err != nil {
			return err
		}
		select {
		case replies <- msg.Content:
		default: // Only the first reply is awaited.
		}
		return nil
	}
	relay := func() error {
		for {
			select {
			case msg, ok := <-mb.OutboundChan():
				if !ok {
					return nil
				}
				if err := deliver(msg); err != nil {
					return err
				}
			case <-stopRelay: // Inbound workers have returned: flush queued replies.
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
	go func() { relayDone <- relay() }()
	finish := sync.OnceFunc(func() {
		cancel()
		wsStopExpiryJoin(t, runDone, "agent loop")
		close(stopRelay)
		wsStopExpiryJoin(t, relayDone, "outbound relay")
	})
	t.Cleanup(finish)
	return h, finish, cookie, replies
}

// awaitRouted returns once the server has routed every message this socket
// sent before. The Pong proves the socket's read loop published them to the
// inbound bus; the other chat's message is published after that, and the
// single dispatch loop takes the bus in order.
func (x *wsStopAfterEndHarness) awaitRouted() {
	x.t.Helper()
	require.NoError(x.t, x.conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	x.read.mustWait(time.Now().Add(busDeliveryTimeout), "routing fence: Pong behind the sent messages", wsStopExpiryKind("pong"))

	meta, err := x.store.NewSession(session.SessionTypeChat, "webchat", wsStopExpiryAgent)
	require.NoError(x.t, err)
	owner := wsStopExpiryUser
	require.NoError(x.t, x.store.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))
	conn := x.browser.dialBrowserConn(x.t)
	read := startWSStopExpiryRead(x.t, conn)
	read.mustWait(time.Now().Add(busDeliveryTimeout), "routing fence: authenticate", wsStopExpiryKind("session_state"))
	require.NoError(x.t, conn.WriteJSON(generated.AttachSessionFrame{Type: "attach_session", SessionId: meta.ID}))
	read.mustWait(time.Now().Add(busDeliveryTimeout), "routing fence: attach", wsStopExpiryKind("catch_up_complete"))
	sendWSStopExpiryMessage(x.t, conn, meta.ID, uuid.NewString(), wsStopAfterEndFence)
	turn := wsStopExpiryTurn(x.t, read, meta.ID, "routing fence: the other chat's turn never started")
	read.mustWait(time.Now().Add(busDeliveryTimeout), "routing fence: the other chat's turn never ended", func(f wsStopExpiryFrame) bool {
		if f.kind != "done" {
			return false
		}
		done := decodeWSStopExpiry[generated.DoneFrame](x.t, f)
		return done.SessionId == meta.ID && wsStopExpiryValue(done.TurnId) == turn
	})
}

// sendAndAwaitReceived sends a message over the real browser socket and waits
// for its saved echo and its "received" status. It returns the saved echo's
// entry id.
func (x *wsStopAfterEndHarness) sendAndAwaitReceived(clientID, content string) string {
	x.t.Helper()
	sendWSStopExpiryMessage(x.t, x.conn, x.sid, clientID, content)
	echoFrame := x.read.mustWait(time.Now().Add(busDeliveryTimeout), fmt.Sprintf("saved echo for the message sent after the end (%s)", clientID), func(f wsStopExpiryFrame) bool {
		if f.kind != "user_message" {
			return false
		}
		echo := decodeWSStopExpiry[generated.UserMessageFrame](x.t, f)
		return echo.SessionId == x.sid && wsStopExpiryValue(echo.ClientMessageId) == clientID
	})
	echo := decodeWSStopExpiry[generated.UserMessageFrame](x.t, echoFrame)
	require.Equal(x.t, content, echo.Content, "the saved echo carries the sent text")
	x.read.mustWait(time.Now().Add(busDeliveryTimeout), fmt.Sprintf("received status for the saved message (%s)", clientID), func(f wsStopExpiryFrame) bool {
		if f.kind != "message_status" {
			return false
		}
		status := decodeWSStopExpiry[generated.MessageStatusFrame](x.t, f)
		return status.SessionId == x.sid && status.ClientMessageId == clientID && status.State == "received"
	})
	require.NotEmpty(x.t, echo.Id, "the saved echo names its transcript entry")
	return echo.Id
}

// wsStopAfterEndOffends reports whether f is a decision about the post-end
// messages that must not happen while the Stop has not landed: the message
// runs (a turn starts or reply tokens stream), or the message's own row is
// reported terminal (discarded or failed).
func wsStopAfterEndOffends(t *testing.T, f wsStopExpiryFrame, sid string, clientIDs map[string]bool) bool {
	t.Helper()
	switch f.kind {
	case "turn_started":
		started := decodeWSStopExpiry[generated.TurnStartedFrame](t, f)
		return started.SessionId == sid
	case "token":
		tok := decodeWSStopExpiry[generated.TokenFrame](t, f)
		return tok.SessionId == sid
	case "message_status":
		status := decodeWSStopExpiry[generated.MessageStatusFrame](t, f)
		return status.SessionId == sid && clientIDs[status.ClientMessageId] &&
			(status.State == "discarded" || status.State == "failed")
	case "error":
		e := decodeWSStopExpiry[generated.ErrorFrame](t, f)
		return e.ClientMessageId != nil && clientIDs[*e.ClientMessageId]
	default:
		return false
	}
}

// assertNoDecisionBeforeStopLands watches the socket for the bounded window
// while the old turn's end is held: while the Stop has not landed, no
// post-end message may run and none may be reported discarded or failed.
func (x *wsStopAfterEndHarness) assertNoDecisionBeforeStopLands(why string, clientIDs ...string) {
	x.t.Helper()
	set := make(map[string]bool, len(clientIDs))
	for _, id := range clientIDs {
		set[id] = true
	}
	x.awaitRouted()
	f, found := x.read.wait(time.Now().Add(wsStopAfterEndWindow), func(f wsStopExpiryFrame) bool {
		return wsStopAfterEndOffends(x.t, f, x.sid, set)
	})
	require.NoError(x.t, x.read.err, "the socket must stay connected while a post-end message waits for the Stop to land")
	if found {
		x.t.Fatalf("%s; got a %s frame while the Stop had not landed: %s", why, f.kind, string(f.data))
	}
	// Every frame since the old turn's end was held, including the ones read
	// while waiting for an earlier echo or for the routing fence.
	for _, seen := range x.read.frames[x.postMark:] {
		if wsStopAfterEndOffends(x.t, seen, x.sid, set) {
			x.t.Fatalf("%s; got a %s frame while the Stop had not landed: %s", why, seen.kind, string(seen.data))
		}
	}
}

// sendSecondStop writes a second browser Stop for the stopped turn and waits
// for its acknowledgement and for an application Pong sent behind it. The
// read loop handles a cancel frame synchronously, so the Pong proves the
// second Stop's handler returned before the first Stop is allowed to land.
func (x *wsStopAfterEndHarness) sendSecondStop(turnID string) {
	x.t.Helper()
	frameClient := uuid.NewString()
	frame := generated.CancelFrame{
		Type: "cancel", SessionId: x.sid, ClientFrameId: &frameClient,
		Origin: &generated.SendOrigin{Kind: "chat", SessionId: &x.sid},
	}
	wsStopExpiryInit(&frame.Shown).TurnId = &turnID
	require.NoError(x.t, x.conn.WriteJSON(frame))
	x.read.mustWait(time.Now().Add(busDeliveryTimeout), "second Stop: command_received", func(f wsStopExpiryFrame) bool {
		if f.kind != "command_received" {
			return false
		}
		ack := decodeWSStopExpiry[generated.CommandReceivedFrame](x.t, f)
		return ack.Command == "cancel" && ack.ClientFrameId == frameClient && ack.SessionId == x.sid
	})
	require.NoError(x.t, x.conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	x.read.mustWait(time.Now().Add(busDeliveryTimeout), "second Stop: same-socket application Pong after the Stop handler returned", wsStopExpiryKind("pong"))
}

func (x *wsStopAfterEndHarness) statusFramesFor(clientID string) []generated.MessageStatusFrame {
	var out []generated.MessageStatusFrame
	for _, f := range x.read.frames {
		if f.kind != "message_status" {
			continue
		}
		status := decodeWSStopExpiry[generated.MessageStatusFrame](x.t, f)
		if status.SessionId == x.sid && status.ClientMessageId == clientID {
			out = append(out, status)
		}
	}
	return out
}

// discardedStatus returns the message_status discarded frame for clientID: one
// already received, else the next one within the bound.
func (x *wsStopAfterEndHarness) discardedStatus(clientID string, by time.Time, why string) generated.MessageStatusFrame {
	x.t.Helper()
	for _, status := range x.statusFramesFor(clientID) {
		if status.State == "discarded" {
			return status
		}
	}
	f := x.read.mustWait(by, why, func(f wsStopExpiryFrame) bool {
		if f.kind != "message_status" {
			return false
		}
		status := decodeWSStopExpiry[generated.MessageStatusFrame](x.t, f)
		return status.SessionId == x.sid && status.ClientMessageId == clientID && status.State == "discarded"
	})
	return decodeWSStopExpiry[generated.MessageStatusFrame](x.t, f)
}

// awaitTerminalReport returns the first message-keyed terminal report for
// clientID: message_status state discarded or failed, or an error frame that
// names the client message.
func (x *wsStopAfterEndHarness) awaitTerminalReport(clientID string, by time.Time, why string) string {
	x.t.Helper()
	f := x.read.mustWait(by, why, func(f wsStopExpiryFrame) bool {
		switch f.kind {
		case "message_status":
			status := decodeWSStopExpiry[generated.MessageStatusFrame](x.t, f)
			return status.SessionId == x.sid && status.ClientMessageId == clientID &&
				(status.State == "discarded" || status.State == "failed")
		case "error":
			e := decodeWSStopExpiry[generated.ErrorFrame](x.t, f)
			return e.ClientMessageId != nil && *e.ClientMessageId == clientID
		default:
			return false
		}
	})
	return f.kind
}

func (x *wsStopAfterEndHarness) tokensSince(mark int) string {
	var out strings.Builder
	for _, f := range x.read.frames[mark:] {
		if f.kind != "token" {
			continue
		}
		tok := decodeWSStopExpiry[generated.TokenFrame](x.t, f)
		if tok.SessionId == x.sid {
			out.WriteString(tok.Content)
		}
	}
	return out.String()
}

func (x *wsStopAfterEndHarness) startedTurns() []string {
	var out []string
	for _, f := range x.read.frames {
		if f.kind != "turn_started" {
			continue
		}
		started := decodeWSStopExpiry[generated.TurnStartedFrame](x.t, f)
		if started.SessionId == x.sid {
			out = append(out, started.ActiveTurn.TurnId)
		}
	}
	return out
}

func (x *wsStopAfterEndHarness) doneCount(turnID string) int {
	n := 0
	for _, f := range x.read.frames {
		if f.kind != "done" {
			continue
		}
		done := decodeWSStopExpiry[generated.DoneFrame](x.t, f)
		if done.SessionId == x.sid && wsStopExpiryValue(done.TurnId) == turnID {
			n++
		}
	}
	return n
}

// awaitNewTurnStart returns the next turn_started for the session whose turn
// id is not in seen, and requires it to have started no earlier than notBefore.
func (x *wsStopAfterEndHarness) awaitNewTurnStart(seen map[string]bool, notBefore time.Time, why string) (string, time.Time) {
	x.t.Helper()
	f := x.read.mustWait(time.Now().Add(busDeliveryTimeout), why, func(f wsStopExpiryFrame) bool {
		if f.kind != "turn_started" {
			return false
		}
		started := decodeWSStopExpiry[generated.TurnStartedFrame](x.t, f)
		return started.SessionId == x.sid && !seen[started.ActiveTurn.TurnId]
	})
	started := decodeWSStopExpiry[generated.TurnStartedFrame](x.t, f)
	require.Equal(x.t, wsStopExpiryAgent, started.ActiveTurn.AgentId)
	require.False(x.t, f.at.Before(notBefore), "%s: the new turn started before the Stop landing was released", why)
	return started.ActiveTurn.TurnId, f.at
}

func (x *wsStopAfterEndHarness) awaitDoneForTurn(turnID string, why string) generated.DoneFrame {
	x.t.Helper()
	f := x.read.mustWait(time.Now().Add(busDeliveryTimeout), why, func(f wsStopExpiryFrame) bool {
		if f.kind != "done" {
			return false
		}
		done := decodeWSStopExpiry[generated.DoneFrame](x.t, f)
		return done.SessionId == x.sid && wsStopExpiryValue(done.TurnId) == turnID
	})
	return decodeWSStopExpiry[generated.DoneFrame](x.t, f)
}

func (x *wsStopAfterEndHarness) savedEntries(clientID string) []session.TranscriptEntry {
	x.t.Helper()
	entries, err := x.store.ReadTranscript(x.sid)
	require.NoError(x.t, err)
	var out []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Role == "user" && entry.ClientMessageID == clientID {
			out = append(out, entry)
		}
	}
	return out
}

// observeLate reads for a further bounded window, so a second run or a late
// report of a message that already ran is among the frames checked afterwards.
func (x *wsStopAfterEndHarness) observeLate() {
	x.t.Helper()
	x.read.wait(time.Now().Add(wsStopExpiryLateWindow), func(wsStopExpiryFrame) bool { return false })
	require.NoError(x.t, x.read.err, "the socket must stay connected through the late observation")
}

func (x *wsStopAfterEndHarness) requireNoTerminalStatus(clientID string) {
	x.t.Helper()
	for _, status := range x.statusFramesFor(clientID) {
		require.NotEqual(x.t, "discarded", status.State,
			"issue #2487: a message sent after the old turn's end must not be reported discarded: %+v", status)
		require.NotEqual(x.t, "failed", status.State,
			"issue #2487: a message sent after the old turn's end must not be reported failed: %+v", status)
	}
}

// TestStopAfterEnd_MessageWaitsForStopLandingThenRunsOnce_2487: a message
// sent after the old turn's end was sent, while the Stop has not landed,
// waits for the Stop to land and then runs as an ordinary new turn exactly
// once; the model is called once for it, the saved chat holds it once, and no
// discarded status is sent. Expected RED before the change.
func TestStopAfterEnd_MessageWaitsForStopLandingThenRunsOnce_2487(t *testing.T) {
	x := newWSStopAfterEndHarness(t, wsStopAfterEndOne)
	clientID := uuid.NewString()
	echoID := x.sendAndAwaitReceived(clientID, wsStopAfterEndOne)
	x.assertNoDecisionBeforeStopLands(
		"issue #2487: a message sent after the old turn's end was sent must wait for the Stop to land; it must neither run nor be reported discarded or failed before the Stop lands", clientID)

	mark := len(x.read.frames)
	releasedAt := time.Now()
	x.releaseOldEnd()
	nextTurn, _ := x.awaitNewTurnStart(map[string]bool{x.warmTurn: true, x.oldTurn: true}, releasedAt,
		"issue #2487: the waiting message must start one new turn after the Stop lands")
	done := x.awaitDoneForTurn(nextTurn, "issue #2487: the new turn for the waiting message must end")
	require.False(t, done.Stats != nil && wsStopExpiryValue(done.Stats.TurnFailed), "the new turn for the waiting message must succeed")
	require.NoError(t, x.read.err, "the socket must stay connected through the new turn")
	x.observeLate()

	require.Equal(t, []string{wsStopExpiryWarm, wsStopExpiryOld, wsStopAfterEndOne}, x.provider.prompts(),
		"issue #2487: the model is called exactly once for the message sent after the end, and the stopped old message is never called again")
	require.Equal(t, wsStopAfterEndReply(wsStopAfterEndOne), x.tokensSince(mark),
		"issue #2487: exactly one reply streams after the Stop lands, for the one new turn")
	require.Equal(t, []string{x.warmTurn, x.oldTurn, nextTurn}, x.startedTurns(),
		"issue #2487: the message sent after the end starts exactly one new turn; the old turn does not restart")
	require.Equal(t, 1, x.doneCount(x.oldTurn), "issue #2487: the stopped old turn keeps its one done frame")

	saved := x.savedEntries(clientID)
	require.Len(t, saved, 1, "issue #2487: the saved chat holds the post-end message exactly once")
	require.Equal(t, wsStopAfterEndOne, saved[0].Content)
	require.Equal(t, echoID, saved[0].ID, "the one saved entry is the same record the echo named")
	x.requireNoTerminalStatus(clientID)

	starts := x.provider.promptStarts()
	require.Len(t, starts, 3)
	require.False(t, starts[2].Before(releasedAt), "issue #2487: the model call for the waiting message must not begin before the Stop landing is released")
	require.Equal(t, int32(1), x.a.requests.Load(), "the stopped turn's fetch of A ran once")
	require.Equal(t, int32(1), x.b.requests.Load(), "the stopped turn's fetch of B ran once")
}

// TestStopAfterEnd_SecondStopWhileWaitingDiscardsMessage_2487: a second Stop
// that arrives while the post-end message waits drops it and reports it the
// same way a discarded message is reported today (message_status discarded,
// reason stopped_before_delivery); it never runs. Expected RED before the
// change.
func TestStopAfterEnd_SecondStopWhileWaitingDiscardsMessage_2487(t *testing.T) {
	x := newWSStopAfterEndHarness(t, wsStopAfterEndOne)
	clientID := uuid.NewString()
	x.sendAndAwaitReceived(clientID, wsStopAfterEndOne)
	x.assertNoDecisionBeforeStopLands(
		"issue #2487: a message sent after the old turn's end was sent must wait for the Stop to land; no discard or run may be reported before a second Stop arrives", clientID)

	// The person presses Stop again while the message waits. The Pong behind
	// the frame proves the second Stop's handler returned before the first
	// Stop is allowed to land.
	x.sendSecondStop(x.oldTurn)
	discard := x.discardedStatus(clientID, time.Now().Add(wsStopExpiryBound),
		"issue #2487: a second Stop while the post-end message waits must report it discarded (message_status discarded, reason stopped_before_delivery) before the first Stop lands")
	require.NotNil(t, discard.Reason, "issue #2487: the discarded report must carry its reason")
	require.Equal(t, session.InputReasonStoppedBeforeDelivery, *discard.Reason,
		"issue #2487: the discarded report names the stopped-before-delivery reason")

	// Now the first Stop is allowed to land. The dropped message must not run.
	mark := len(x.read.frames)
	x.releaseOldEnd()
	select {
	case <-x.oldEndForwarded:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("the stopped turn never reached its turn end after the wait was released")
	}
	offending, found := x.read.wait(time.Now().Add(wsStopExpiryLateWindow), func(f wsStopExpiryFrame) bool {
		switch f.kind {
		case "turn_started", "token":
			return true
		case "message_status":
			status := decodeWSStopExpiry[generated.MessageStatusFrame](t, f)
			return status.SessionId == x.sid && status.ClientMessageId == clientID && status.State == "working"
		default:
			return false
		}
	})
	require.NoError(t, x.read.err, "the socket must stay connected while the dropped message is observed")
	if found {
		t.Fatalf("issue #2487: a post-end message dropped by a second Stop must not run after the Stop lands; got a %s frame: %s", offending.kind, string(offending.data))
	}
	require.Equal(t, []string{wsStopExpiryWarm, wsStopExpiryOld}, x.provider.prompts(),
		"issue #2487: no model call may happen for a message dropped by a second Stop")
	require.Equal(t, []string{x.warmTurn, x.oldTurn}, x.startedTurns(),
		"issue #2487: no turn may start for a message dropped by a second Stop")
	require.Equal(t, "", x.tokensSince(mark), "issue #2487: no reply may stream after a second-Stop drop")
	require.Equal(t, 1, x.doneCount(x.oldTurn), "issue #2487: the stopped old turn keeps its one done frame")
	saved := x.savedEntries(clientID)
	require.Len(t, saved, 1, "issue #2487: the archived message stays after the second-Stop discard")
	require.Equal(t, wsStopAfterEndOne, saved[0].Content)
	discarded := 0
	for _, status := range x.statusFramesFor(clientID) {
		if status.State == "discarded" {
			discarded++
		}
		require.NotEqual(t, "failed", status.State, "issue #2487: a second-Stop drop is reported discarded, not failed: %+v", status)
	}
	require.Equal(t, 1, discarded, "issue #2487: exactly one discarded report for the dropped message")
}

// TestStopAfterEnd_StopLandingRefusedTellsPersonMessageDidNotRun_2487: the
// Stop cannot land (the stop's own save is refused for good). The waiting
// message must not run, and the person must be told so: the message's row
// reaches a terminal report instead of staying at "received" for ever.
// Expected RED before the change.
func TestStopAfterEnd_StopLandingRefusedTellsPersonMessageDidNotRun_2487(t *testing.T) {
	x := newWSStopAfterEndHarness(t, wsStopAfterEndOne)
	clientID := uuid.NewString()
	x.sendAndAwaitReceived(clientID, wsStopAfterEndOne)
	x.assertNoDecisionBeforeStopLands(
		"issue #2487: a message sent after the old turn's end was sent must wait for the Stop to land; it must neither run nor be reported discarded or failed before the Stop lands", clientID)

	// Make every later stop-state save for this chat fail for good: the chat's
	// lifecycle journal path is replaced by a directory, so reading or writing
	// the record fails and the Stop can never land.
	dir := x.h.agentLoop.GetSessionLifecycleStore().Dir()
	journal := filepath.Join(dir, x.sid+".jsonl")
	require.FileExists(t, journal, "SETUP OPEN: the chat has a lifecycle journal before the refusal is planted")
	require.NoError(t, os.Rename(journal, journal+".kept"))
	require.NoError(t, os.Mkdir(journal, 0o700))

	mark := len(x.read.frames)
	x.releaseOldEnd()
	select {
	case <-x.oldEndForwarded:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("the stopped turn never reached its turn end after the wait was released")
	}
	reportKind := x.awaitTerminalReport(clientID, time.Now().Add(wsStopExpiryBound),
		"issue #2487: when the Stop cannot land, the person must be told the waiting message did not run: its row must reach a terminal message_status (discarded or failed) or a message-keyed error within 7s")
	require.Contains(t, []string{"message_status", "error"}, reportKind)

	// Give the refused landing a bounded moment to prove nothing else runs.
	offending, found := x.read.wait(time.Now().Add(wsStopExpiryLateWindow), func(f wsStopExpiryFrame) bool {
		return f.kind == "turn_started" || f.kind == "token"
	})
	require.NoError(t, x.read.err, "the socket must stay connected after the stop landing was refused")
	if found {
		t.Fatalf("issue #2487: a waiting message must not run when the Stop cannot land; got a %s frame: %s", offending.kind, string(offending.data))
	}
	require.Equal(t, []string{wsStopExpiryWarm, wsStopExpiryOld}, x.provider.prompts(),
		"issue #2487: no model call may happen for a waiting message when the Stop cannot land")
	require.Equal(t, []string{x.warmTurn, x.oldTurn}, x.startedTurns(),
		"issue #2487: no turn may start for a waiting message when the Stop cannot land")
	require.Equal(t, "", x.tokensSince(mark), "issue #2487: no reply may stream for a message that did not run")
	require.Equal(t, 1, x.doneCount(x.oldTurn), "issue #2487: the stopped old turn keeps its one done frame")
	saved := x.savedEntries(clientID)
	require.Len(t, saved, 1, "issue #2487: the saved chat holds the archived message once")
	require.Equal(t, wsStopAfterEndOne, saved[0].Content)
	starts := x.provider.promptStarts()
	require.Len(t, starts, 2, "only the warmup and the old turn reached the model")
}

// TestStopAfterEnd_TwoMessagesAfterEndRunInOrder_2487: two messages sent
// after the old turn's end was sent both wait for the Stop to land and then
// run, each once, in the order they were sent. Expected RED before the change.
func TestStopAfterEnd_TwoMessagesAfterEndRunInOrder_2487(t *testing.T) {
	x := newWSStopAfterEndHarness(t, wsStopAfterEndOne, wsStopAfterEndTwo)
	firstID, secondID := uuid.NewString(), uuid.NewString()
	echoOne := x.sendAndAwaitReceived(firstID, wsStopAfterEndOne)
	echoTwo := x.sendAndAwaitReceived(secondID, wsStopAfterEndTwo)
	x.assertNoDecisionBeforeStopLands(
		"issue #2487: two messages sent after the old turn's end was sent must wait for the Stop to land, in order; neither may run or be reported discarded or failed before the Stop lands", firstID, secondID)

	mark := len(x.read.frames)
	releasedAt := time.Now()
	x.releaseOldEnd()
	firstReply := wsStopAfterEndReply(wsStopAfterEndOne)
	wantTokens := firstReply + wsStopAfterEndReply(wsStopAfterEndTwo)
	seen := map[string]bool{x.warmTurn: true, x.oldTurn: true}
	for {
		f := x.read.mustWait(time.Now().Add(busDeliveryTimeout), "issue #2487: each post-end message must finish its turn after the Stop lands", func(f wsStopExpiryFrame) bool {
			if f.kind != "done" {
				return false
			}
			done := decodeWSStopExpiry[generated.DoneFrame](x.t, f)
			return done.SessionId == x.sid && !seen[wsStopExpiryValue(done.TurnId)]
		})
		done := decodeWSStopExpiry[generated.DoneFrame](x.t, f)
		seen[wsStopExpiryValue(done.TurnId)] = true
		require.False(x.t, done.Stats != nil && wsStopExpiryValue(done.Stats.TurnFailed), "issue #2487: a post-end turn must succeed")
		require.False(x.t, f.at.Before(releasedAt), "issue #2487: a post-end turn finished before the Stop landing was released")
		got := x.tokensSince(mark)
		if got == wantTokens {
			break
		}
		require.Equal(x.t, firstReply, got,
			"issue #2487: the two post-end messages must stream in the order they were sent")
		require.Less(x.t, len(seen), 8, "issue #2487: more post-end turns finished than messages were sent")
	}
	require.NoError(x.t, x.read.err, "the socket must stay connected through the new turns")
	x.observeLate()
	require.Equal(x.t, wantTokens, x.tokensSince(mark), "issue #2487: no further reply may stream after the two turns")

	require.Equal(x.t, []string{wsStopExpiryWarm, wsStopExpiryOld, wsStopAfterEndOne, wsStopAfterEndTwo}, x.provider.prompts(),
		"issue #2487: each post-end message is handed to the model once, in the order they were sent")
	starts := x.provider.promptStarts()
	require.Len(x.t, starts, 4)
	require.False(x.t, starts[2].Before(releasedAt), "issue #2487: the first post-end model call must not begin before the Stop landing is released")
	require.False(x.t, starts[3].Before(starts[2]), "issue #2487: the second post-end model call follows the first")

	entries, err := x.store.ReadTranscript(x.sid)
	require.NoError(x.t, err)
	firstIndex, secondIndex := -1, -1
	firstCount, secondCount := 0, 0
	for i, entry := range entries {
		if entry.Role != "user" {
			continue
		}
		switch entry.ClientMessageID {
		case firstID:
			firstCount++
			firstIndex = i
			require.Equal(x.t, wsStopAfterEndOne, entry.Content)
			require.Equal(x.t, echoOne, entry.ID)
		case secondID:
			secondCount++
			secondIndex = i
			require.Equal(x.t, wsStopAfterEndTwo, entry.Content)
			require.Equal(x.t, echoTwo, entry.ID)
		}
	}
	require.Equal(x.t, 1, firstCount, "issue #2487: the first post-end message is saved once")
	require.Equal(x.t, 1, secondCount, "issue #2487: the second post-end message is saved once")
	require.GreaterOrEqual(x.t, firstIndex, 0)
	require.GreaterOrEqual(x.t, secondIndex, 0)
	require.Less(x.t, firstIndex, secondIndex, "the saved chat keeps the two messages in the order they were sent")
	x.requireNoTerminalStatus(firstID)
	x.requireNoTerminalStatus(secondID)
	require.Equal(x.t, 1, x.doneCount(x.oldTurn), "issue #2487: the stopped old turn keeps its one done frame")
	require.Equal(x.t, int32(1), x.a.requests.Load(), "the stopped turn's fetch of A ran once")
	require.Equal(x.t, int32(1), x.b.requests.Load(), "the stopped turn's fetch of B ran once")
}
