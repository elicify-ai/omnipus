package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/gorilla/websocket"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tabInputLossPrefix        = "browser live: the tab changed at that moment"
	tabInputWireFailurePrefix = "browser input failed: "
)

// §16.1: two independently attached panel sockets act on a shared tab set.
// Record actual Chrome-protocol insertions, not a manager bookkeeping field.
func TestBrowserPanelsDoNotRetargetQueuedText(t *testing.T) {
	cdpCommands := make(chan string, 16)
	writer, switcher, view, a, b := newBrowserTabInputPanels(t, func(method string, params map[string]json.RawMessage) (bool, string) {
		if method == "Input.insertText" {
			var value string
			_ = json.Unmarshal(params["text"], &value)
			cdpCommands <- value
		}
		return false, ""
	})
	for seq, key := range "abc" {
		view.text(t, seq+1, a, string(key))
	}
	switcher.switchTo(t, b)
	for seq, key := range "defghij" {
		view.text(t, seq+4, a, string(key))
	}
	view.text(t, 11, b, "k")
	var delivered []string
	for len(cdpCommands) > 0 {
		delivered = append(delivered, <-cdpCommands)
	}
	assert.Equal(t, []string{"a", "b", "c", "k"}, delivered, "not one of the seven stale letters may reach either tab")
	assert.Equal(t, pion.DataChannelStateOpen, view.reliable.ReadyState())
	msgs := writer.inputAcknowledgment(t, b)
	require.Len(t, msgs, 1, "the abandoned burst has exactly one person-visible loss message")
	require.True(t, strings.HasPrefix(msgs[0], tabInputWireFailurePrefix+tabInputLossPrefix), msgs[0])
}

type tabInputConnection struct {
	ws   *websocket.Conn
	chat string
}

func (p tabInputConnection) frame(t *testing.T, want string, skipped func([]byte)) []byte {
	t.Helper()
	require.NoError(t, p.ws.SetReadDeadline(time.Now().Add(6*time.Second)))
	for {
		_, raw, err := p.ws.ReadMessage()
		require.NoError(t, err, "waiting for %s on the same panel socket", want)
		var envelope wsTypeOnly
		require.NoError(t, json.Unmarshal(raw, &envelope))
		if envelope.Type == want {
			return raw
		}
		if skipped != nil {
			skipped(raw)
		}
	}
}

func (p tabInputConnection) activeTab(t *testing.T, want string) string {
	t.Helper()
	for range 8 {
		var tabs generated.BrowserTabsFrame
		require.NoError(t, json.Unmarshal(p.frame(t, "browser_tabs", nil), &tabs))
		if tabs.ActiveIndex >= 0 && tabs.ActiveIndex < len(tabs.Tabs) {
			id := tabs.Tabs[tabs.ActiveIndex].Id
			if id != "" && (want == "" || want == id) {
				return id
			}
		}
	}
	t.Fatalf("panel did not announce active tab %q", want)
	return ""
}

func (p tabInputConnection) switchTo(t *testing.T, id string) {
	t.Helper()
	require.NoError(t, p.ws.WriteJSON(generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "switch", TabId: &id}))
	require.Equal(t, id, p.activeTab(t, id), "the second person's own socket saw its tab switch complete")
}

func (p tabInputConnection) inputAcknowledgment(t *testing.T, id string) []string {
	t.Helper()
	// This later successful control reply is an ordering witness on the same
	// server-to-panel socket: it follows the completed reliable input receipts.
	require.NoError(t, p.ws.WriteJSON(generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "switch", TabId: &id, InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1)}))
	var notices []string
	raw := p.frame(t, "browser_input_control_ack", func(frame []byte) {
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(frame, &status))
		if status.Type == "browser_status" && status.State == "error" && status.Message != nil {
			notices = append(notices, *status.Message)
		}
	})
	var ack generated.BrowserInputControlAckFrame
	require.NoError(t, json.Unmarshal(raw, &ack))
	require.Equal(t, 1, ack.ControlEpoch)
	require.True(t, ack.Ok)
	return notices
}

type tabInputData struct {
	reliable *pion.DataChannel
	feedback <-chan pion.DataChannelMessage
}

func (d tabInputData) send(t *testing.T, seq int, frame generated.BrowserInputFrame) {
	t.Helper()
	frame.Type, frame.InputEpoch, frame.ControlEpoch = "browser_input", payloadInt(1), payloadInt(0)
	frame.ReliableSeq, frame.GestureBarrier = &seq, payloadInt(0)
	packet, err := webrtc.EncodeInputPacket(frame)
	require.NoError(t, err)
	require.NoError(t, d.reliable.Send(packet))
	select {
	case msg := <-d.feedback:
		require.False(t, msg.IsString)
		require.Equal(t, gatewayInputReceipt(8, seq, false), msg.Data, "sequenced feedback on the same channel")
	case <-time.After(4 * time.Second):
		t.Fatalf("no receipt for input %d", seq)
	}
}

func (d tabInputData) text(t *testing.T, seq int, id, text string) {
	t.Helper()
	d.send(t, seq, generated.BrowserInputFrame{Kind: "text", Text: &text, TabId: id})
}

func (p tabInputConnection) offerInput(t *testing.T, id string) tabInputData {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pc, dc, opened, feedback := newGatewayInputOfferPeer(t, ctx)
	require.NoError(t, p.ws.WriteJSON(generated.BrowserInputOfferFrame{Type: "browser_input_offer", AgentId: id, SessionId: p.chat, InputEpoch: 1, OfferId: 1, Sdp: pc.LocalDescription().SDP}))
	var answer generated.BrowserInputAnswerFrame
	require.NoError(t, json.Unmarshal(p.frame(t, "browser_input_answer", func(raw []byte) {
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(raw, &status))
		if status.Type == "browser_status" && status.State == "error" && status.Message != nil {
			t.Fatalf("dedicated input offer rejected: %s", *status.Message)
		}
	}), &answer))
	require.Equal(t, p.chat, answer.SessionId)
	require.Equal(t, 1, answer.InputEpoch)
	require.NoError(t, pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}))
	var state generated.BrowserInputStateFrame
	require.NoError(t, json.Unmarshal(p.frame(t, "browser_input_state", nil), &state))
	require.Equal(t, "ready", state.State)
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("the panel's input channel did not open")
	}
	return tabInputData{reliable: dc, feedback: feedback}
}

func newBrowserTabInputPanels(t *testing.T, hook fixtureCDPInputHook) (tabInputConnection, tabInputConnection, tabInputData, string, string) {
	t.Helper()
	writer, chooser, input, a, b, _ := newBrowserTabInputPanelsForCommands(t, hook)
	return writer, chooser, input, a, b
}

func newBrowserTabInputPanelsForCommands(t *testing.T, hook fixtureCDPInputHook, methods ...string) (tabInputConnection, tabInputConnection, tabInputData, string, string, *cdpAnswerHold) {
	t.Helper()
	var targets atomic.Int32
	endpoint, _, _, _, hold := newViewportCDPEndpointWithTarget(t, false, methods, hook, func() string {
		return fmt.Sprintf("tab-input-cdp-%d", targets.Add(1))
	})
	dir := t.TempDir()
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		cfg.Tools.Browser.ExecPath = filepath.Join(dir, "no-local-chrome")
		cfg.Tools.Browser.ProfileDir = filepath.Join(dir, "profile")
		cfg.Tools.Browser.WebRTCEnabled = true
		cfg.Sandbox.SSRF.AllowInternal = []string{"127.0.0.1"}
	})
	t.Cleanup(h.Wait)
	id := primaryChatAgent(al.GetRegistry()).ID
	m, outcome := al.BrowserManagerForAgent(context.Background(), id, "")
	require.Equal(t, agent.BrowserResolveOK, outcome)
	t.Cleanup(m.Shutdown)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	open := func(chat string, mode *string) tabInputConnection {
		ws := dialBrowserTestWS(t, srv)
		t.Cleanup(func() { _ = ws.Close() })
		sendWSAuthFrameDevMode(t, ws)
		require.NoError(t, ws.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: id, SessionId: chat, InputMode: mode}))
		p := tabInputConnection{ws, chat}
		return p
	}
	dedicated := "dedicated"
	writer := open("tab-input-first-viewer", &dedicated)
	a := writer.activeTab(t, "")
	switcher := open("tab-input-second-viewer", nil)
	require.Equal(t, a, switcher.activeTab(t, a), "both connections start on the same shared tab set")
	sid := m.PanelTabSetID(switcher.chat)
	added, err := m.OpenTabContext(context.Background(), sid)
	require.NoError(t, err)
	require.NotEmpty(t, added.ID)
	require.NotEqual(t, a, added.ID)
	switcher.switchTo(t, a)
	return writer, switcher, writer.offerInput(t, id), a, added.ID, hold
}
