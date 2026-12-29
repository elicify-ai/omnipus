package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

const sharedControlWatchOnly = "On this installation people can watch the browser but not use it."

func sharedControlCDP(t *testing.T, hook fixtureCDPInputHook) string {
	t.Helper()
	var ids atomic.Int32
	url, observe, discovered, watchQueried, hold := newViewportCDPEndpointWithTarget(t, false, nil, hook, func() string {
		return fmt.Sprintf("shared-control-target-%d", ids.Add(1))
	})
	_ = observe
	_ = discovered
	_ = watchQueried
	_ = hold
	return url
}

func attachSharedControlSocket(t *testing.T, srv *httptest.Server, agentID, sid string) *websocket.Conn {
	t.Helper()
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	require.NoError(t, conn.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: agentID, SessionId: sid}))
	status := readBrowserStatusFrame(t, conn, 5*time.Second)
	require.Equal(t, "attached", status.State, "attach reply: %+v", status)
	require.Equal(t, sid, status.SessionID)
	return conn
}

// The tab list publishes id; switch and close send it back as tab_id.
func requirePanelTabID(t *testing.T, tab browserTabWire) string {
	t.Helper()
	require.NotEmpty(t, tab.Id, "the panel tab ID must be usable as a command input")
	return tab.Id
}

func activePanelInputTabID(t *testing.T, frame generated.BrowserTabsFrame) string {
	t.Helper()
	require.GreaterOrEqual(t, frame.ActiveIndex, 0, "published active tab index must not be negative")
	require.Less(t, frame.ActiveIndex, len(frame.Tabs), "published list must contain the active tab")
	return requirePanelTabID(t, frame.Tabs[frame.ActiveIndex])
}

// Read what the gateway actually queued for the panel, not the Chrome target ID.
func takePanelInputTabID(t *testing.T, conn *browserWSConn) string {
	t.Helper()
	for {
		raw, ok := conn.takeLatest()
		require.True(t, ok, "the attached panel must have a published browser_tabs snapshot")
		var typ wsTypeOnly
		require.NoError(t, json.Unmarshal(raw, &typ))
		if typ.Type == string(generated.WsFrameTypeBrowserTabs) {
			var frame generated.BrowserTabsFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			return activePanelInputTabID(t, frame)
		}
	}
}

// Give a pre-attach or no-live-view probe an actual wire ID without attaching
// its sender or creating a live view in the manager whose error it tests.
func independentPanelInputTabID(t *testing.T) string {
	t.Helper()
	f, _ := newSharedControlPanel(t, false, nil)
	return takePanelInputTabID(t, f.conn)
}

func observePanelInputTabID(t *testing.T, ctx context.Context, mgr *browser.BrowserManager, panelSet, session, viewer string) string {
	t.Helper()
	observer := newTestBrowserWSConn()
	t.Cleanup(observer.close)
	status, tabs := browserAttachCallbacks(observer, ctx, session, viewer)
	require.NoError(t, mgr.Live().AttachContext(ctx, panelSet, viewer, status, tabs))
	t.Cleanup(func() { mgr.Live().Detach(panelSet, viewer) })
	return takePanelInputTabID(t, observer)
}

func marshalPanelInput(t *testing.T, frame generated.BrowserInputFrame) []byte {
	t.Helper()
	frame.Type = string(generated.WsFrameTypeBrowserInput)
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	return raw
}

func awaitSharedControlTabs(t *testing.T, conn *websocket.Conn, sid string, active, count int) generated.BrowserTabsFrame {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	for {
		_, raw, err := conn.ReadMessage()
		require.NoError(t, err, "waiting for %d tabs with active index %d", count, active)
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(raw, &status))
		if status.Type == "browser_status" && status.State == "error" {
			t.Fatalf("tab command was refused instead of changing the tabs: %s", raw)
		}
		if status.Type != "browser_tabs" {
			continue
		}
		var tabs generated.BrowserTabsFrame
		require.NoError(t, json.Unmarshal(raw, &tabs))
		require.NotNil(t, tabs.SessionId)
		require.Equal(t, sid, *tabs.SessionId)
		if len(tabs.Tabs) < count {
			continue
		}
		require.Len(t, tabs.Tabs, count)
		require.Equal(t, active, tabs.ActiveIndex)
		return tabs
	}
}

func TestBrowserSharedControl_TabCommandsFromBothConnectionsRun(t *testing.T) {
	endpoint := sharedControlCDP(t, nil)
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(h.Wait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	agentID := primaryChatAgent(al.GetRegistry()).ID
	const sid = "shared-control-chat"
	first := attachSharedControlSocket(t, srv, agentID, sid)
	second := attachSharedControlSocket(t, srv, agentID, sid)

	require.NoError(t, first.WriteJSON(generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "open"}))
	awaitSharedControlTabs(t, first, sid, 1, 2)
	secondList := awaitSharedControlTabs(t, second, sid, 1, 2)
	originalID := requirePanelTabID(t, secondList.Tabs[0])
	require.NoError(t, second.WriteMessage(websocket.TextMessage, marshalTabActionFrame(t, "switch", originalID)))
	awaitSharedControlTabs(t, second, sid, 0, 2)
	awaitSharedControlTabs(t, first, sid, 0, 2)
}

func newSharedControlPanel(t *testing.T, watchOnly bool, hook fixtureCDPInputHook) (handlerContextFixture, string) {
	t.Helper()
	return newSharedControlPanelAt(t, watchOnly, sharedControlCDP(t, hook))
}

func newSharedControlPanelAt(t *testing.T, watchOnly bool, endpoint string) (handlerContextFixture, string) {
	t.Helper()
	h, al, auditDir := newADR085BehaviourHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.TakeControlEnabled = !watchOnly
		cfg.Tools.Browser.WebRTCEnabled = true
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	state, conn := &browserConnState{}, newTestBrowserWSConn()
	t.Cleanup(conn.close)
	const viewer = "fixture-viewer"
	h.panelPeople.Store(viewer, &browserPanelPerson{user: "fixture-account"})
	t.Cleanup(func() { h.panelPeople.Delete(viewer) })
	agentID := primaryChatAgent(al.GetRegistry()).ID
	data, err := json.Marshal(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: agentID, SessionId: "chat"})
	require.NoError(t, err)
	h.handleAttach(conn, state, viewer, data, al.GetConfig(), state.beginAttach())
	a := state.commandAttachment()
	require.NotNil(t, a.mgr, "attach must bind a tab set")
	t.Cleanup(func() { h.handleDetach(conn, state, viewer); h.Wait() })
	var status generated.BrowserStatusFrame
	select {
	case out := <-conn.sendCh:
		require.NoError(t, json.Unmarshal(out.data, &status))
	case <-time.After(2 * time.Second):
		t.Fatal("attach did not publish browser status")
	}
	require.Equal(t, "browser_status", status.Type)
	require.Equal(t, "attached", status.State)
	require.NotNil(t, status.SessionId)
	require.Equal(t, "chat", *status.SessionId)
	require.NotNil(t, status.WatchOnly, "attach must announce the watch-only setting")
	require.Equal(t, watchOnly, *status.WatchOnly)
	for len(conn.sendCh) > 0 {
		<-conn.sendCh
	}
	return handlerContextFixture{handler: h, cfg: al.GetConfig(), manager: a.mgr, state: state, conn: conn, agentID: agentID, original: a.ctx}, auditDir
}

func TestBrowserSharedControl_WatchOnlyRefusesActionsButKeepsInput(t *testing.T) {
	var commands atomic.Int32
	f, _ := newSharedControlPanel(t, true, func(method string, _ map[string]json.RawMessage) (bool, string) {
		if strings.HasPrefix(method, "Input.") {
			commands.Add(1)
		}
		return false, ""
	})
	a := f.state.commandAttachment()
	const viewer = "fixture-viewer"
	before := commands.Load()
	initialTabs, initialActive, err := f.manager.ListTabs(a.panelSessionID)
	require.NoError(t, err)
	require.Len(t, initialTabs, 1)
	initialID := takePanelInputTabID(t, f.conn)
	url := "https://example.test/"
	for _, tc := range []struct{ name, raw string }{
		{"address", string(marshalPanelInput(t, generated.BrowserInputFrame{Kind: "navigate", Url: &url, TabId: initialID}))},
		{"Back", string(marshalPanelInput(t, generated.BrowserInputFrame{Kind: "navigate_back", TabId: initialID}))},
		{"open tab", `{"type":"browser_tab_action","action":"open"}`},
		{"switch tab", string(marshalTabActionFrame(t, "switch", initialID))},
		{"close tab", string(marshalTabActionFrame(t, "close", initialID))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Contains(tc.raw, `"browser_tab_action"`) {
				f.handler.handleTabAction(f.conn, f.state, viewer, []byte(tc.raw))
			} else {
				f.handler.handleInput(f.conn, f.state, viewer, []byte(tc.raw))
			}
			status := readWCFrame(t, f.conn, 2*time.Second)
			require.Equal(t, "browser_status", status.Type)
			require.Equal(t, "error", status.State)
			require.Equal(t, "chat", status.SessionID)
			require.Equal(t, sharedControlWatchOnly, status.Message)
		})
	}
	for _, in := range []browser.LiveInput{{Kind: "mouse_down", X: 10, Y: 10, Button: "left"}, {Kind: "key_down", Key: "a", Code: "KeyA", KeyCode: 65}, {Kind: "wheel", X: 10, Y: 10, DeltaY: 10}} {
		in.TabID = initialID
		require.ErrorIs(t, f.handler.sendPersonInput(a.ctx, a.mgr, a.panelSessionID, viewer, in), browser.ErrWatchOnly, "%s must be refused", in.Kind)
	}
	tabs, active, err := f.manager.ListTabs(a.panelSessionID)
	require.NoError(t, err)
	require.Equal(t, initialTabs, tabs)
	require.Equal(t, initialActive, active)
	require.Equal(t, before, commands.Load(), "refused gestures must not reach the page")

	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	client := offerGatewayInputClient(t, f, 1, 1)
	key, code, keyCode := "Shift", "ShiftLeft", 16
	client.send(t, 1, 1, string(marshalPanelInput(t, generated.BrowserInputFrame{
		Kind: "key_down", Key: &key, Code: &code, KeyCode: &keyCode, TabId: initialID,
	})))
	_ = client.next(t)
	require.Equal(t, before, commands.Load(), "refused key on the input channel reached the page")
	client.send(t, 2, 2, string(marshalPanelInput(t, generated.BrowserInputFrame{
		Kind: "key_up", Key: &key, Code: &code, KeyCode: &keyCode, TabId: initialID,
	})))
	require.Equal(t, gatewayInputReceipt(8, 2, false), client.next(t), "the same input connection must complete key release")
}

func TestBrowserSharedControl_HandoverLiveReloadAndNextCall(t *testing.T) {
	endpoint := sharedControlCDP(t, nil)
	h, al, _ := newADR085BehaviourHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(h.Wait)
	inbox := registerChatWSSink(t, al)
	store := al.GetSessionStore()
	instance := primaryChatAgent(al.GetRegistry())
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", instance.ID)
	require.NoError(t, err)
	const reason = "approve the requested payment"
	const wantText = "The agent asks for your help in the browser: approve the requested payment. Send a message when you are done."

	ctx := tools.WithAgentID(context.Background(), instance.ID)
	ctx = tools.WithTranscriptSessionID(ctx, meta.ID)
	ctx = tools.WithWorkspaceID(ctx, testHarnessWorkspaceMembershipID)
	call := func(name, turn string, args map[string]any) *tools.ToolResult {
		t.Helper()
		tool, ok := instance.Tools.GetIncludingHidden(name)
		require.True(t, ok, "registered tool %q is missing", name)
		result := tool.Execute(tools.WithTurnID(ctx, turn), args)
		require.NotNil(t, result)
		require.False(t, result.IsError, "%s: %s", name, result.ContentForLLM())
		require.Nil(t, result.Deferred, "%s was deferred", name)
		return result
	}
	result := call("browser_handover", "request-turn", map[string]any{"reason": reason, "person_asked": true})
	require.Equal(t, "browser_handover: the person was asked to do this in the browser (approve the requested payment). Conclude your turn: tell them in one short answer what to do and to write to you when it is done, and call no more tools. Notes from Omnipus at the end of the conversation are not a message from them.", result.ContentForLLM())
	live := awaitFrameOfType(t, inbox, "browser_handover_notice", 3*time.Second)
	require.Equal(t, meta.ID, live["session_id"])
	require.Equal(t, wantText, live["text"])
	notices := transcriptNotices(t, store, meta.ID)
	require.Len(t, notices, 1)
	require.NotEmpty(t, notices[0].ID)
	require.Equal(t, notices[0].ID, live["message_id"])

	replay := newWSHandler(bus.NewMessageBus(), al, "")
	t.Cleanup(replay.Wait)
	reloadFixture := &attachFixture{h: replay}
	viewer := reloadFixture.newConn("reload")
	replay.handleAttachSession(context.Background(), "reload", meta.ID, nil, viewer)
	var reloaded []generated.BrowserHandoverNoticeFrame
	for _, frame := range pagingDrain(t, viewer) {
		if frame.Type == "browser_handover_notice" {
			var notice generated.BrowserHandoverNoticeFrame
			require.NoError(t, json.Unmarshal(frame.raw, &notice))
			reloaded = append(reloaded, notice)
		}
	}
	require.Len(t, reloaded, 1, "reload must replay the live handover once")
	require.Equal(t, meta.ID, reloaded[0].SessionId)
	require.Equal(t, notices[0].ID, reloaded[0].MessageId)
	require.Equal(t, wantText, reloaded[0].Text)
	var next map[string]any
	require.NoError(t, json.Unmarshal([]byte(call("browser_open_tab", "next-turn", map[string]any{}).ContentForLLM()), &next))
	require.Equal(t, true, next["success"], "the next turn must open a new tab")
	require.Len(t, transcriptNotices(t, store, meta.ID), 1)
	require.Empty(t, inbox, "only one live handover notice is allowed")
}
