// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// HO-14's wire half (the hands-on row's live behaviour): what the OPEN web
// chat receives when a second Stop drops a waiting redirect instruction.
//
// T3 — the line "Stopped. Your instruction was not run." (spec 00a3b7086,
// table L's L-6; the row's own wording) must reach the open chat LIVE as its
// own entry — the replay_message frame a reload would show for it — and
// never as a turn's tokens: the SPA drops tokens that would land on the
// interrupted bubble, which is exactly how the line was lost before (tester
// FAIL, uat-2043, HO-14: "Stopped. Your instruction was not run." never
// shown or saved).
//
// T4 — a Stop that drops a waiting redirect is not reported as idle: the
// web Stop answers NO cancel_idle. The Stop touched the waiting instruction
// even though no turn was running (it found the chat's turn already ended
// by the redirect's own Stop), so the #1841 idle predicate must not fire.
// The redirect's own Stop is unchanged: it is the one that lands the live
// turn (the arrange proves the ordering — the turn dies BY that Stop, before
// any second Stop exists). A failed Stop is unchanged too: the refused
// empty-target cancel keeps its error frame and never gets a cancel_idle.
//
// Arrange (the r3 window lesson, pkg/agent/stop_redirect_window_r3t1_test.go):
// turn A holds inside an UNCANCELLABLE model call, so the redirect's own
// Stop cannot land it during the arrange and the registered window stays
// open; the redirect's own Stop then lands turn A with its FORCED stop (a
// hard abort ends the turn even against an uncancellable call), whose
// terminal entry this test waits for; the person's Stop is sent only in the
// fence gap after that — turn A is gone, so the second Stop has nothing to
// fire, exactly the hands-on shape that produced cancel_idle in the lane.
// The only fake is the model edge; frames in and out are the real wire.
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// ho14LineL6 is spec 00a3b7086 table L's L-6, quoted from the spec (the
// wording source), not from the code.
const ho14LineL6 = "Stopped. Your instruction was not run."

const (
	ho14LongTurnMessage = "HO14: write a 1500-word story about a lighthouse, in 10 numbered parts"
	ho14DropInstruction = "HO14 redirect: now only the lighthouse's last night, on one page"
)

// ho14GateProvider is the one fake: the model edge. Call 1 holds on the gate
// ignoring the call context (the r3 lesson: the redirect's own Stop would
// hard-cancel a context-respecting call before the arrange is set), and ends
// only when its own end channel closes, returning context.Canceled so the
// stop classifies as a stopped turn. Later calls hold on a fresh gate no
// test opens unless it says so.
type ho14GateProvider struct {
	mu       sync.Mutex
	requests int
	gate     chan struct{}
	ends     []chan struct{}
}

func newHO14GateProvider() *ho14GateProvider {
	return &ho14GateProvider{gate: make(chan struct{})}
}

func (p *ho14GateProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	i := p.requests
	p.requests++
	end := make(chan struct{})
	p.ends = append(p.ends, end)
	gate := p.gate
	p.mu.Unlock()
	select {
	case <-gate:
		return &providers.LLMResponse{Content: fmt.Sprintf("HO14 answer %d", i)}, nil
	case <-end:
		return nil, context.Canceled
	}
}

func (p *ho14GateProvider) GetDefaultModel() string { return "ho14-gate-model" }

func (p *ho14GateProvider) endCall(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i < len(p.ends) && p.ends[i] != nil {
		close(p.ends[i])
		p.ends[i] = nil
	}
}

func (p *ho14GateProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

func (p *ho14GateProvider) openAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.gate)
	p.gate = make(chan struct{})
}

// ho14ServeAndBind is T3's server variant (its only caller): the production
// wiring of the shared landed fixture newIdleCancelServer — which stays
// untouched — PLUS the two pieces that fixture lacks and production wires at
// boot (gateway_boot.go:818-825): a webchatChannel on handler.webchatCh, and
// a consumer of msgBus.OutboundChan() that calls its Send for Channel
// "webchat" — the role channels.Manager.dispatchOutbound plays in production
// (pkg/channels/manager.go::dispatchOutbound). Without it the redirect's
// not-run line sits in the bus buffer and no replay_message ever reaches the
// attached tab (the lead's T3 ruling, 00:45Z; backend-lead diagnostic
// zz_t3diag_test.go, log l4-t3-diag-1: pump=true ⇒ replays=1). The Manager
// itself is not "simple" here (NewManager wants a secret bundle and a media
// store), so the pump is the minimal faithful reader.
// Returns the pieces the tests read, including the loop for transcript reads
// in failure messages.
func ho14ServeAndBind(t *testing.T, p *ho14GateProvider) (*websocket.Conn, string, *agent.AgentLoop) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cookie, hash, err := middleware.MintSessionToken()
	require.NoError(t, err, "SETUP: mint cookie + hash pair")
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1", Port: 0,
			Users: []config.UserConfig{{Username: sv22User, SessionTokenHash: config.BcryptHash(hash)}},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: workspaceDir, DefaultModel: config.DefaultModel{Model: "idle-cancel"}, MaxTokens: 4096},
			List:     []config.AgentConfig{{ID: "mia", Home: workspaceDir}},
		},
		Sandbox: config.OmnipusSandboxConfig{Mode: config.SandboxModeOff},
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, p)
	boot := session.NewBootEpochStore(home)
	_, err = boot.Mint()
	require.NoError(t, err, "SETUP: mint the boot epoch")
	al.SetBootEpochStore(boot)
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), lifecycle)
	setGatewaySteerCanceller(al, agent.NewSteerCanceller(lifecycle, al.SteerGenerationCancel).
		SetRevivalStateWriter(al.WriteSteerRevivalState))
	t.Cleanup(func() { gatewaySteerCancellers.Delete(al) })
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = al.Run(runCtx)
	}()
	t.Cleanup(func() {
		cancelRun()
		select {
		case <-runDone:
		case <-time.After(30 * time.Second):
		}
	})
	time.Sleep(20 * time.Millisecond)
	handler := newWSHandler(msgBus, al, "")

	// The production outbound path, end to end (gateway_boot.go:816-825):
	// the real channels.Manager is the bus's stream delegate, the handler is
	// its fallback for webchat streams, and webchat is registered as a
	// channel, so the Manager's own dispatchOutbound reads the bus and hands
	// non-streaming outbound messages to the webchat channel's Send — through
	// authorizeOutbound, the rate limiter, preSend and splitByLength, which
	// the hand-written pump this replaces all skipped (CHECK finding 3). A
	// channel with no credentials resolves an empty secret bundle, and the
	// media store is untouched by the outbound path.
	mgr, err := channels.NewManager(cfg, credentials.SecretBundle{}, msgBus, media.NewFileMediaStore())
	require.NoError(t, err, "SETUP: the real channels.Manager")
	mgr.SetStreamFallback(handler)
	wch := newWebchatChannel(handler)
	handler.webchatCh = wch
	mgr.RegisterChannel("webchat", wch)
	mgrCtx, stopMgr := context.WithCancel(context.Background())
	t.Cleanup(func() {
		_ = mgr.StopAll(context.Background())
		stopMgr()
	})
	require.NoError(t, mgr.StartAll(mgrCtx), "SETUP: start the Manager's outbound dispatch")

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Cleanup(handler.Wait)
	conn := dialIdleCancelBrowser(t, srv, cookie)
	t.Cleanup(func() { _ = conn.Close() })
	drainAdmissionOneShot(t, conn)
	sid := mintIdleFixtureChat(t, conn, ho14LongTurnMessage)
	bindIdleCancelFixture(t, conn, sid)
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond, "arrange: turn A is inside the model call")
	return conn, sid, al
}

// ho14SendRedirect issues the /stop-redirect frame and settles so the
// redirect's wait is registered (it registers before its own Stop).
func ho14SendRedirect(t *testing.T, conn *websocket.Conn, sid, instruction, clientFrameID string) {
	t.Helper()
	require.NoError(t, conn.SetWriteDeadline(time.Now().Add(10*time.Second)))
	require.NoError(t, conn.WriteJSON(generated.RedirectFrame{
		Type: "redirect", SessionId: sid, Instruction: instruction,
		ClientFrameId: strPtr(clientFrameID),
		Origin:        &generated.SendOrigin{Kind: "chat", SessionId: &sid},
	}), "the redirect frame is sent")
	time.Sleep(1 * time.Second) // the wait is registered; its own Stop is in flight (the r3 settle)
}

// ho14SendCancel sends the person's Stop frame.
func ho14SendCancel(t *testing.T, conn *websocket.Conn, sid, clientFrameID string) {
	t.Helper()
	require.NoError(t, conn.SetWriteDeadline(time.Now().Add(10*time.Second)))
	require.NoError(t, conn.WriteJSON(generated.CancelFrame{
		Type: "cancel", SessionId: sid, ClientFrameId: strPtr(clientFrameID),
		Origin: &generated.SendOrigin{Kind: "chat", SessionId: &sid},
	}), "the cancel frame is sent")
}

// ho14CollectFrames returns every frame the connection receives within the
// window d. One deadline covers the whole window and the loop breaks on the
// FIRST read error: gorilla makes every read error sticky (conn.go::NextReader
// with hideTempErr — after the first error, even a read-deadline tick, every
// later ReadMessage returns it at once and the connection panics after 1000
// repeats), so a per-read tick loop that continues after an error spins hot
// into that panic — which is exactly how the first RED run's gateway binary
// died. The landed pattern (websocket_cancel_idle_test.go::collectCancelReplies)
// never continues after an error either.
func ho14CollectFrames(t *testing.T, conn *websocket.Conn, d time.Duration) [][]byte {
	t.Helper()
	var out [][]byte
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(d)))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			break // the window's deadline or a closed connection — keep what arrived
		}
		out = append(out, append([]byte(nil), raw...))
	}
	return out
}

type ho14FramePeek struct {
	Type    string `json:"type"`
	Content string `json:"content"`
	Role    string `json:"role"`
}

// ho14SavedLineState reads the chat's transcript and names whether the not-run
// line was saved there — for a T3 failure that distinguishes "saved and told,
// but no replay_message reached the attached connection" (a transport gap:
// the fixture's hub binding or the live delivery) from "never saved" (the
// pre-fix behaviour T2 pins at the agent level). Diagnostic evidence only;
// it changes no assertion.
func ho14SavedLineState(t *testing.T, al *agent.AgentLoop, sid string) string {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	if err != nil {
		return fmt.Sprintf("transcript unreadable: %v", err)
	}
	saved := 0
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && strings.Contains(e.Content, ho14LineL6) {
			saved++
		}
	}
	switch saved {
	case 0:
		return "the line was NOT saved in the chat's transcript"
	default:
		return fmt.Sprintf("the line IS saved in the chat's transcript (%d system entries with it)", saved)
	}
}

// ho14Summarize names the frames a window held, for a failure that shows
// what arrived instead of what was required.
func ho14Summarize(frames [][]byte) string {
	var parts []string
	for _, raw := range frames {
		var peek ho14FramePeek
		if err := json.Unmarshal(raw, &peek); err != nil {
			parts = append(parts, "<unparseable>")
			continue
		}
		part := peek.Type
		if peek.Content != "" {
			part += fmt.Sprintf("(%q)", peek.Content)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

// T3 — the not-run line reaches the open chat LIVE as its own entry
// (replay_message, role system), and never as a turn's tokens. RED on the
// broken head: the line is sent as plain reply content — dropped at the
// gateway by the interrupted turn's streaming bookkeeping, or delivered as
// token frames the SPA discards after a Stop — never as its own entry.
func TestHO14_NotRunLineReachesTheOpenChatLiveAsItsOwnEntry(t *testing.T) {
	p := newHO14GateProvider()
	conn, sid, al := ho14ServeAndBind(t, p)

	ho14SendRedirect(t, conn, sid, ho14DropInstruction, "ho14-t3-redirect")

	// The person's second Stop lands in the registered window (turn A still
	// holds; the Stop fires on it — the drop is decided by the acceptance).
	ho14SendCancel(t, conn, sid, "ho14-t3-stop")
	time.Sleep(500 * time.Millisecond) // the Stop counted itself on the waiting redirect

	p.endCall(0) // turn A ends; both Stops resolve; the drop is decided and the line goes out
	frames := ho14CollectFrames(t, conn, 4*time.Second)

	replays, tokensWithLine := 0, 0
	for _, raw := range frames {
		var peek ho14FramePeek
		require.NoError(t, json.Unmarshal(raw, &peek), "every frame parses")
		switch peek.Type {
		case string(generated.WsFrameTypeReplayMessage):
			var frame generated.ReplayMessageFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame.Role == "system" && frame.Content == ho14LineL6 {
				replays++
			}
		case string(generated.WsFrameTypeToken):
			var frame generated.TokenFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			if strings.Contains(frame.Content, ho14LineL6) {
				tokensWithLine++
			}
		}
	}
	require.Equal(t, 1, replays,
		"HO-14: the not-run line must reach the open chat live as its own system entry (one replay_message); frames in the window: %s; "+
			"save state: %s",
		ho14Summarize(frames), ho14SavedLineState(t, al, sid))
	require.Equal(t, 0, tokensWithLine,
		"HO-14: the line must never be delivered as a turn's tokens — the SPA drops those on the interrupted bubble")
}

// T4 — a Stop that drops a waiting redirect is not reported as idle: the web
// Stop answers NO cancel_idle (#2043 FR-036: the Stop touched the waiting
// instruction, so the #1841 idle predicate must not fire). The fix counts the
// drop into the gateway's discarded inputs (websocket_stop_scope.go::
// requestScopedStopCounted via StopResult.RedirectsDropped); the broken head
// counts nothing.
//
// Honest limitation, evidenced by run ho-red3-f5b0f818c: on the broken head
// this arrange resolves as "the Stop waited out the hand-over and landed the
// hand-off turn before its model call" (pendingRedirectStops' own wait,
// stop_redirect_pending.go) — a Stop that FIRED a turn is correctly not
// idle, so this test is green there too. The lane's cancel_idle bug shape —
// a Stop that touches nothing but the waiting instruction, because it lands
// in the gap between the old turn's terminal entry and the hand-off's
// beginHandoff — is a lost race on the broken head: no landed seam freezes
// the waiter in that gap, so a deterministic red on b7fa3a3de is not
// achievable from outside. What THIS test pins deterministically is the
// fixed behaviour: when the Stop DROPS the waiting redirect (the arrange's
// fixture guard: no new turn may start), it is never answered cancel_idle.
// Its failability against a regression (removing the RedirectsDropped
// counting restores cancel_idle on this exact arrange) is proven by the
// mutation check, which belongs to CHECK.
func TestHO14_AStopDroppingAWaitingRedirectIsNotAnsweredCancelIdle(t *testing.T) {
	p := newHO14GateProvider()
	srv, cookie, al, _ := newIdleCancelServer(t, p)
	_ = cookie
	conn := dialIdleCancelBrowser(t, srv, cookie)
	t.Cleanup(func() { _ = conn.Close() })
	drainAdmissionOneShot(t, conn)
	sid := mintIdleFixtureChat(t, conn, ho14LongTurnMessage)
	bindIdleCancelFixture(t, conn, sid)
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond, "arrange: turn A is inside the model call")

	ho14SendRedirect(t, conn, sid, ho14DropInstruction, "ho14-t4-redirect")

	// The redirect's own Stop lands turn A: polite cancel first (the call
	// ignores it), then the forced stop — a hard abort ends the turn even
	// against an uncancellable call, and its terminal entry reaches the
	// transcript. This Stop was NOT idle: turn A was live when it fired.
	require.Eventually(t, func() bool {
		entries, err := al.GetSessionStore().ReadTranscript(sid)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.Type == session.EntryTypeTurnCancelled {
				return true
			}
		}
		return false
	}, 15*time.Second, 20*time.Millisecond,
		"arrange: the redirect's own Stop landed turn A (forced stop, terminal entry)")
	require.Equal(t, 1, p.count(), "arrange: still exactly turn A's one call")

	// The fence gap: turn A is gone, the redirect still waits with the person's
	// instruction — the person's Stop now.
	ho14SendCancel(t, conn, sid, "ho14-t4-stop")
	time.Sleep(400 * time.Millisecond) // the Stop counts itself on the waiting redirect and settles
	p.endCall(0)                       // the lingering call unwinds; every wait resolves

	frames := ho14CollectFrames(t, conn, 4*time.Second)

	// Fixture guard: the drop happened — the instruction never ran (no new
	// turn, still exactly turn A's one call). A lost race admits turn B and
	// fails here loudly instead of faking a pass.
	require.Equal(t, 1, p.count(),
		"arrange guard: the Stop dropped the waiting instruction (no new turn may start for it)")

	idle := 0
	for _, raw := range frames {
		var peek ho14FramePeek
		require.NoError(t, json.Unmarshal(raw, &peek), "every frame parses")
		if peek.Type == string(generated.WsFrameTypeCancelIdle) {
			idle++
		}
	}
	require.Equal(t, 0, idle,
		"HO-14: the Stop that dropped a waiting redirect must NOT be answered cancel_idle — it touched the waiting instruction; frames in the window: %s",
		ho14Summarize(frames))
}

// T4's failed-Stop neighbour — unchanged on both heads: a Stop that is
// refused (an empty target) keeps its send_refused frame
// (ws_send_origin.go::refuseSend — reason frame_malformed, echoing the
// refused cancel) and never gets a cancel_idle.
func TestHO14_ARefusedStopKeepsItsErrorFrameAndNoCancelIdle(t *testing.T) {
	p := newHO14GateProvider()
	srv, cookie, _, _ := newIdleCancelServer(t, p)
	_ = cookie
	conn := dialIdleCancelBrowser(t, srv, cookie)
	t.Cleanup(func() { _ = conn.Close() })
	drainAdmissionOneShot(t, conn)

	require.NoError(t, conn.SetWriteDeadline(time.Now().Add(10*time.Second)))
	require.NoError(t, conn.WriteJSON(generated.CancelFrame{
		Type: "cancel", SessionId: "", ClientFrameId: strPtr("ho14-t4-refused"),
		Origin: &generated.SendOrigin{Kind: "new_chat", NewChatKey: strPtr("K-ho14-refused-origin")},
	}), "the refused cancel frame is sent")
	frames := ho14CollectFrames(t, conn, 2*time.Second)

	refusals, idle := 0, 0
	for _, raw := range frames {
		var peek ho14FramePeek
		require.NoError(t, json.Unmarshal(raw, &peek), "every frame parses")
		switch peek.Type {
		case string(generated.WsFrameTypeSendRefused):
			var rf generated.SendRefusedFrame
			require.NoError(t, json.Unmarshal(raw, &rf))
			if rf.Reason == sendRefusedFrameMalformed && rf.RefusedFrame == "cancel" {
				refusals++
			}
		case string(generated.WsFrameTypeCancelIdle):
			idle++
		}
	}
	require.Equal(t, 1, refusals, "the refused Stop keeps its send_refused frame (cancel requires session_id)")
	require.Equal(t, 0, idle, "a refused Stop is never answered cancel_idle")
}
