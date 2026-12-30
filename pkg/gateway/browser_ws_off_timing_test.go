package gateway

// browser_ws_off_timing_test.go — #1302: the three windows a live-view attach
// can cross a completed switch-off in, each pinned end to end on the real
// handler with barriers, no sleeps. In every window the outcome is the same
// user-visible contract: the panel gets the whole off notice, the server
// really closes the socket, and nothing stays registered behind the switch.
//
//	window                                        what the off pass overtakes
//	1  off completes while the attach is held     the lookup runs after the pass
//	2  off completes during the attach's Chrome  resolution/registration runs
//	   phase, before any viewer registers        after the pass
//	3  off completes right after a SUCCESSFUL    the pass's own retirement
//	   attach                                   takes the registered viewer
//
// The control pins the boundary the off-aware failure exit must respect: with
// browsing ON, a start that fails keeps the old start-failure text and leaves
// the socket open — the off refusal must never replace an ordinary failure.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// requireBrowserOffAttachOutcome reads the off notice and the terminal close
// off conn and asserts the whole user-visible contract of a refused attach.
func requireBrowserOffAttachOutcome(t *testing.T, conn *websocket.Conn, why string) {
	t.Helper()
	frame := readBrowserStatusFrame(t, conn, 5*time.Second)
	require.Equal(t, "error", frame.State, why)
	require.Equal(t, browserOffRefusalSentence, frame.Message,
		"the panel must get the whole off notice, word for word — %s", why)
	requireReadClosed(t, conn)
}

func TestBrowserWS_OffCompletesWhileAttachIsHeld_RefusedWithNoticeAndClose(t *testing.T) {
	handler, al := newBrowserWSTestHandler(t, nil)
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	// Hold the attach at its first statement and complete the switch-off
	// underneath it. The lookup then runs in an already-off world.
	entered, release := blockSlowHandler(t, workKindAttach)
	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-off-while-held",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handleAttach was never entered — the browser_attach frame was not dispatched at all")
	}

	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off))
	release()

	requireBrowserOffAttachOutcome(t, conn,
		"an attach whose lookup runs after the off pass must end with the off notice, "+
			"never a registration or launch reason")
	require.Empty(t, al.BrowserManagers(),
		"no manager may be minted for a lookup that runs after the off pass")
}

func TestBrowserWS_OffCompletesDuringAttachChromePhase_NoticeAndClose(t *testing.T) {
	// The hold parks the fixture's ANSWER to the first frame-tree query, so
	// the attach does not merely START its Chrome phase — it sits parked
	// inside it until the test releases. The switch-off completes underneath
	// the parked attach, which makes the overtaking deterministic instead of
	// a race between machine speeds.
	endpoint, hold := newViewportCDPEndpointURLWithHolds(t, []string{"Page.getFrameTree"})
	t.Cleanup(hold.Release)
	t.Cleanup(config.SetMemoryProviderForTest(func() (bool, bool) { return false, true }, func() (uint64, bool) { return 8 << 30, true }))
	handler, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-off-mid-chrome",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	// The park is the barrier: the attach's Chrome phase has sent its first
	// frame-tree query and its answer is held.
	select {
	case <-hold.Arrived("Page.getFrameTree"):
	case <-time.After(5 * time.Second):
		t.Fatal("the fixture never received the frame-tree query — the attach never reached its Chrome phase")
	}

	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off))
	hold.Release()

	// Whether the interrupted attach comes back as a failure (the manager was
	// shut down under it) or lands after the off pass and is refused there,
	// the outcome is the same contract: the off notice, a real close, nothing
	// left registered. The read limit is only a safety net — the test waits
	// for the notice event itself. The handler answers after the interrupted
	// start has run its own bounded clean-up: the failed new tab's close is
	// bounded by pkg/tools/browser/tab_open.go::closeTargetBestEffort's
	// newTabCloseTimeout (5s, unchanged by this delivery), and the start
	// itself by pkg/tools/browser/manager.go::firstAttachTimeout; both sit
	// far inside this cap.
	frame := readBrowserStatusFrame(t, conn, 30*time.Second)
	require.Equal(t, "error", frame.State,
		"an attach that crossed the off pass must end with the off notice, "+
			"never a start-failure story about disk space or permissions")
	require.Equal(t, browserOffRefusalSentence, frame.Message,
		"the panel must get the whole off notice, word for word")
	requireReadClosed(t, conn)
	require.Empty(t, al.BrowserManagers(),
		"nothing may stay registered behind the switched-off family")
}

func TestBrowserWS_OffThenOn_NewAttachmentSucceedsAndStaysOpen(t *testing.T) {
	endpoint := newViewportCDPEndpointURL(t)
	t.Cleanup(config.SetMemoryProviderForTest(func() (bool, bool) { return false, true }, func() (uint64, bool) { return 8 << 30, true }))
	handler, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	// The server refuses and closes a connection whose sign-in it handles while
	// the browser is off. Wait until this one is in before switching off.
	probe, err := json.Marshal(generated.BrowserAttachFrame{Type: string(generated.WsFrameTypeBrowserAttach)})
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, probe))
	require.Contains(t, readBrowserStatusFrame(t, conn, 5*time.Second).Message, "required",
		"instrument: the server must have accepted the connection before the switch-off")

	// Off, then on again: the saved tool policies were never touched, so the
	// family comes back under exactly the posture it had — and a NEW
	// attachment must work against the re-opened gate.
	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off))
	require.Empty(t, al.BrowserManagers(),
		"instrument: the off pass must have cleared the family before the flip back on")

	on, err := al.GetConfig().Clone()
	require.NoError(t, err)
	on.Tools.Browser.Enabled = true
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, on))

	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-recovery-after-off",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))
	first := readBrowserStatusFrame(t, conn, 30*time.Second)
	require.Equal(t, "attached", first.State,
		"after off then on, a new attachment must succeed outright; the server said: %q", first.Message)
	require.NotEmpty(t, al.BrowserManagers(),
		"the recovered family must have minted a real manager for the new attach")

	// The connection stays open: a follow-up frame is still answered on the
	// same connection — no terminal close followed the success.
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, probe))
	again := readBrowserStatusFrame(t, conn, 5*time.Second)
	require.Contains(t, again.Message, "required",
		"the connection must stay open and answering after a successful recovery attach")
}

func TestBrowserWS_OffCompletesRightAfterSuccessfulAttach_NoticeAndClose(t *testing.T) {
	handler, al := newMeasuredBrowserWSTestHandler(t, nil)
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	// The attach fully succeeds first — the "attached" frame is the barrier.
	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-off-after-success",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))
	require.Equal(t, "attached", readBrowserStatusFrame(t, conn, 5*time.Second).State,
		"instrument: the attach must succeed before the switch-off runs")

	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off))

	// The off pass's own retirement takes the registered viewer: the same
	// notice a fresh connection gets, then the close.
	requireBrowserOffAttachOutcome(t, conn,
		"a viewer registered before the off pass's snapshot must be retired with the off notice")
	require.Empty(t, al.BrowserManagers(),
		"the off pass must retire the viewer and prune the manager — nothing left behind")
}

func TestBrowserWS_BrowsingOn_StartFailureKeepsOldTextAndOpenSocket(t *testing.T) {
	handler, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		// A configured exec path that cannot resolve: the start fails fast,
		// and nothing on this machine can be launched by accident.
		cfg.Tools.Browser.ExecPath = "/nonexistent/omnipus-test-no-chrome"
	})
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-start-failure-on",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	frame := readBrowserStatusFrame(t, conn, 5*time.Second)
	require.Equal(t, "error", frame.State)
	require.Equal(t, "The browser could not be started or attached. Check disk space and permissions; details are in the server log.", frame.Message,
		"with browsing ON, a start failure keeps the ordinary start-failure text — "+
			"the off refusal must never replace it")
	require.NotContains(t, frame.Message, "switched off",
		"with browsing ON, the failure must not read as the off notice")

	// The socket stays open: a follow-up frame is still answered on the same
	// connection — no terminal close followed the failure.
	probe, err := json.Marshal(generated.BrowserAttachFrame{Type: string(generated.WsFrameTypeBrowserAttach)})
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, probe))
	again := readBrowserStatusFrame(t, conn, 5*time.Second)
	require.Contains(t, again.Message, "required",
		"the connection must still be open and answering after a start failure")
}
