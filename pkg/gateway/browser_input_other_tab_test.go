package gateway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/gorilla/websocket"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

const (
	otherTabChat     = "input-open-tabs"
	otherTabDeadline = 5 * time.Second
	otherTabWidth    = 800.0
	otherTabHeight   = 600.0
)

const (
	otherTabX     = 31.0
	otherTabY     = 29.0
	otherTabDelta = 48.0
)

func TestBrowserPersonInputNamesShownTab(t *testing.T) {
	for _, group := range []struct {
		name  string
		other bool
	}{{"wrong_open_tab", true}, {"absent_tab_id", false}} {
		t.Run(group.name, func(t *testing.T) {
			for _, frame := range otherTabInputs() {
				t.Run(frame.Kind, func(t *testing.T) {
					// An independent person's connection makes each submission the
					// first occurrence of this refusal, regardless of notice text.
					c, chrome := openOtherTabPanel(t)
					if group.other {
						frame.TabId = c.bID
					}
					assertOtherTabRefused(t, c, chrome, frame)
					start := chrome.mark()
					c.gesture(t, generated.BrowserInputFrame{Kind: "text", TabId: c.aID, Text: strPtr("still connected")})
					c.fenceNotices(t)
					assert.Equal(t, []otherTabDelivery{{target: c.aTarget, method: "Input.insertText", text: "still connected"}},
						chrome.since(start), "a valid input after %s must reach A on the same connection", frame.Kind)
					c.checkNotices(t, 0, "shown-tab recovery probe")
				})
			}
		})
	}
	t.Run("repeated_key_notice_is_coalesced", testOtherTabRepeatedKeyNotice)
	t.Run("repeated_address_notices_are_not_coalesced", testOtherTabRepeatedAddressNotice)
	t.Run("shown_tab_same_connection", testOtherTabShownDelivery)
	t.Run("release_with_other_tab_id", testOtherTabWrongIDReleases)
	t.Run("release_without_tab_id", testOtherTabReleaseWithoutID)
}

func otherTabInputs() []generated.BrowserInputFrame {
	delta := otherTabDelta
	wheel := otherTabMouse("wheel", otherTabX, otherTabY)
	wheel.DeltaY = &delta
	return []generated.BrowserInputFrame{
		otherTabMouse("mouse_down", otherTabX, otherTabY), otherTabKey("key_down"), wheel,
		{Kind: "text", Text: strPtr("amber")}, {Kind: "navigate"},
	}
}

func assertOtherTabRefused(t *testing.T, c *otherTabPanel, chrome *otherTabChrome, frame generated.BrowserInputFrame) {
	t.Helper()
	before := chrome.pages()
	start := chrome.mark()
	if frame.Kind == "navigate" {
		frame.Url = &chrome.address
		c.navigate(t, frame)
	} else {
		c.gesture(t, frame)
		c.fenceNotices(t)
	}
	assert.Empty(t, chrome.since(start), "%s reached a browser target despite the tab mismatch", frame.Kind)
	assert.Equal(t, before, chrome.pages(), "%s changed the open pages despite the tab mismatch", frame.Kind)
	c.checkNotices(t, 1, frame.Kind)
	assertOtherTabNoHold(t, c, chrome, frame.Kind)
}

// A refused press remembered by the server would yield a release command,
// even if the original press never reached the browser.
func assertOtherTabNoHold(t *testing.T, c *otherTabPanel, chrome *otherTabChrome, action string) {
	t.Helper()
	start := chrome.mark()
	c.release(t)
	assert.Empty(t, chrome.since(start), "%s left a hold behind for release-all", action)
	c.checkNotices(t, 0, "release-all after "+action)
}

func testOtherTabRepeatedKeyNotice(t *testing.T) {
	c, chrome := openOtherTabPanel(t)
	key := otherTabKey("key_down")
	key.TabId = c.bID
	start, burst := chrome.mark(), time.Now()
	first := c.sendGesture(t, key)
	second := c.sendGesture(t, key)
	c.awaitGesture(t, key.Kind, first)
	c.awaitGesture(t, key.Kind, second)
	require.Less(t, time.Since(burst), minInputErrorInterval, "the fixture must complete both key refusals in one coalescing interval")
	c.fenceNotices(t)
	assert.Empty(t, chrome.since(start), "neither rejected key press may reach A or B")
	c.checkNotices(t, 1, "two identical refused keys")
	assertOtherTabNoHold(t, c, chrome, "two refused keys")
}

func testOtherTabRepeatedAddressNotice(t *testing.T) {
	c, chrome := openOtherTabPanel(t)
	address := generated.BrowserInputFrame{Kind: "navigate", TabId: c.bID, Url: &chrome.address}
	start, before, burst := chrome.mark(), chrome.pages(), time.Now()
	// Use the command receipts to separate the two submissions, not as evidence
	// of delivery. Otherwise the second navigation may supersede the first.
	c.navigate(t, address)
	c.checkNotices(t, 1, "first refused address")
	c.navigate(t, address)
	require.Less(t, time.Since(burst), minInputErrorInterval, "the fixture must submit and finish both addresses within the coalescing interval")
	c.checkNotices(t, 1, "second identical refused address")
	assert.Empty(t, chrome.since(start), "neither refused address may reach A or B")
	assert.Equal(t, before, chrome.pages(), "both pages must keep their original addresses")
	assertOtherTabNoHold(t, c, chrome, "two refused addresses")
}

func testOtherTabShownDelivery(t *testing.T) {
	c, chrome := openOtherTabPanel(t)
	// Prove recovery from both kinds of refusal on this very same connection.
	assertOtherTabRefused(t, c, chrome, generated.BrowserInputFrame{Kind: "navigate"})
	wrong := otherTabMouse("mouse_down", otherTabX, otherTabY)
	wrong.TabId = c.bID
	assertOtherTabRefused(t, c, chrome, wrong)

	start := chrome.mark()
	inputs := otherTabInputs()
	for _, frame := range inputs[:len(inputs)-1] {
		frame.TabId = c.aID
		c.gesture(t, frame)
	}
	assert.Equal(t, []otherTabDelivery{
		{target: c.aTarget, method: "Input.dispatchMouseEvent", kind: "mousePressed", button: "left", buttons: 1, x: otherTabX, y: otherTabY},
		{target: c.aTarget, method: "Input.dispatchKeyEvent", kind: "rawKeyDown", key: "ArrowLeft", code: "ArrowLeft"},
		{target: c.aTarget, method: "Input.dispatchMouseEvent", kind: "mouseWheel", buttons: 1, x: otherTabX, y: otherTabY, deltaY: otherTabDelta},
		{target: c.aTarget, method: "Input.insertText", text: "amber"},
	}, chrome.since(start), "the four gestures must reach only A, with their original payloads and in order")
	c.fenceNotices(t)
	c.checkNotices(t, 0, "four shown-tab gestures")

	// Positive control for the refusal cases' hold witness. Observe real
	// releases before testing the last (navigation) action.
	start = chrome.mark()
	c.release(t)
	deliveries := chrome.since(start)
	released := make([]string, 0, len(deliveries))
	for _, event := range deliveries {
		assert.Equal(t, c.aTarget, event.target, "release-all must not touch B")
		assert.Zero(t, event.buttons, "left button must be up after release-all")
		released = append(released, event.method+":"+event.kind+":"+event.key+event.button)
	}
	assert.ElementsMatch(t, []string{"Input.dispatchKeyEvent:keyUp:ArrowLeft", "Input.dispatchMouseEvent:mouseReleased:left"}, released)
	c.checkNotices(t, 0, "release-all after shown-tab presses")

	start = chrome.mark()
	navigation := generated.BrowserInputFrame{Kind: "navigate", TabId: c.aID, Url: &chrome.address}
	before := chrome.pages()
	c.navigate(t, navigation)
	assert.Equal(t, []otherTabDelivery{{target: c.aTarget, method: "Page.navigate", url: chrome.address}}, chrome.since(start),
		"navigation must be fifth and reach only A")
	before[c.aTarget] = chrome.address
	assert.Equal(t, before, chrome.pages(), "only A must load the requested address")
	c.checkNotices(t, 0, "shown-tab navigation")
}

type otherTabHold struct {
	name              string
	down, up          generated.BrowserInputFrame
	pressed, released otherTabDelivery
}

func testOtherTabWrongIDReleases(t *testing.T) {
	for _, hold := range []otherTabHold{
		{name: "button", down: otherTabMouse("mouse_down", otherTabX, otherTabY), up: otherTabMouse("mouse_up", otherTabX, otherTabY),
			pressed:  otherTabDelivery{method: "Input.dispatchMouseEvent", kind: "mousePressed", button: "left", buttons: 1, x: otherTabX, y: otherTabY},
			released: otherTabDelivery{method: "Input.dispatchMouseEvent", kind: "mouseReleased", button: "left", x: otherTabX, y: otherTabY}},
		{name: "key", down: otherTabKey("key_down"), up: otherTabKey("key_up"),
			pressed:  otherTabDelivery{method: "Input.dispatchKeyEvent", kind: "rawKeyDown", key: "ArrowLeft", code: "ArrowLeft"},
			released: otherTabDelivery{method: "Input.dispatchKeyEvent", kind: "keyUp", key: "ArrowLeft", code: "ArrowLeft"}},
	} {
		t.Run(hold.name, func(t *testing.T) {
			t.Run("then_correct_id", func(t *testing.T) { testOtherTabHeldRelease(t, hold, false) })
			t.Run("then_disconnect", func(t *testing.T) { testOtherTabHeldRelease(t, hold, true) })
		})
	}
}

func testOtherTabHeldRelease(t *testing.T, hold otherTabHold, disconnect bool) {
	t.Helper()
	c, chrome := openOtherTabPanel(t)
	start := chrome.mark()
	hold.pressed.target, hold.released.target = c.aTarget, c.aTarget
	hold.down.TabId = c.aID
	c.gesture(t, hold.down)
	require.Equal(t, []otherTabDelivery{hold.pressed}, chrome.since(start), "%s must really be held in A before releasing", hold.name)

	start = chrome.mark()
	hold.up.TabId = c.bID
	c.gesture(t, hold.up)
	c.fenceNotices(t)
	assert.Empty(t, chrome.since(start), "wrong-tab %s reached the browser and did not leave the hold in A intact", hold.up.Kind)
	// A refused release is silent, the hold stays and is released later.
	c.checkNotices(t, 0, "wrong-tab "+hold.up.Kind)

	start = chrome.mark()
	if disconnect {
		c.disconnect(t)
		assert.Equal(t, []otherTabDelivery{hold.released}, chrome.since(start), "disconnect must release the still-held %s exactly once in A", hold.name)
		return
	}
	hold.up.TabId = c.aID
	c.gesture(t, hold.up)
	c.fenceNotices(t)
	assert.Equal(t, []otherTabDelivery{hold.released}, chrome.since(start), "only the correct-tab release may release the held %s in A", hold.name)
	c.checkNotices(t, 0, "correct-tab "+hold.up.Kind)
	assertOtherTabNoHold(t, c, chrome, "correct-tab release")
}

func testOtherTabReleaseWithoutID(t *testing.T) {
	c, chrome := openOtherTabPanel(t)
	start := chrome.mark()
	press := otherTabMouse("mouse_down", otherTabX, otherTabY)
	press.TabId = c.aID
	c.gesture(t, press)
	require.Equal(t, []otherTabDelivery{{target: c.aTarget, method: "Input.dispatchMouseEvent", kind: "mousePressed", button: "left", buttons: 1, x: otherTabX, y: otherTabY}},
		chrome.since(start), "A must actually hold the button before the release")

	start = chrome.mark()
	up := otherTabMouse("mouse_up", otherTabX, otherTabY)
	c.gesture(t, up)
	c.fenceNotices(t)
	assert.Equal(t, []otherTabDelivery{{target: c.aTarget, method: "Input.dispatchMouseEvent", kind: "mouseReleased", button: "left", x: otherTabX, y: otherTabY}},
		chrome.since(start), "mouse_up must release the held button in A, not B")
	c.checkNotices(t, 0, "mouse_up")
	assertOtherTabNoHold(t, c, chrome, "mouse_up")
}

func otherTabKey(kind string) generated.BrowserInputFrame {
	return generated.BrowserInputFrame{Kind: kind, Key: strPtr("ArrowLeft"), Code: strPtr("ArrowLeft")}
}

func otherTabMouse(kind string, x, y float64) generated.BrowserInputFrame {
	w, h := otherTabWidth, otherTabHeight
	frame := generated.BrowserInputFrame{Kind: kind, X: &x, Y: &y, CaptureWidth: &w, CaptureHeight: &h}
	if kind != "wheel" {
		frame.Button = strPtr("left")
	}
	return frame
}

type otherTabPanel struct {
	ws                       *websocket.Conn
	waitGateway              func()
	reliable                 *pion.DataChannel
	feedback                 <-chan pion.DataChannelMessage
	agentID, offerSDP        string
	aID, bID, aTarget        string
	inputEpoch, controlEpoch int
	seq, barrier, videoOffer int
	attached                 bool
	tabs                     generated.BrowserTabsFrame
	notices                  []generated.BrowserStatusFrame
}

func openOtherTabPanel(t *testing.T) (*otherTabPanel, *otherTabChrome) {
	t.Helper()
	endpoint, chrome := newOtherTabChrome(t)
	token := "omnipus_" + strings.Repeat("3", 64)
	hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.MinCost)
	require.NoError(t, err)
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Gateway.DevModeBypass = false
		cfg.Gateway.ValidateInbound = true
		cfg.Gateway.Users = []config.UserConfig{{Username: "fixture-person", Tokens: []config.TokenEntry{{Hash: config.BcryptHash(hash)}}}}
		cfg.Sandbox.SSRF.AllowInternal = []string{"127.0.0.1"}
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		cfg.Tools.Browser.WebRTCEnabled = false // only the video lane; the input peer below is real
	})
	t.Cleanup(h.Wait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := &otherTabPanel{ws: dialBrowserTestWS(t, srv), waitGateway: h.Wait, agentID: primaryChatAgent(al.GetRegistry()).ID}
	t.Cleanup(func() { _ = c.ws.Close() })
	writeBrowserAuthFrame(t, c.ws, token)
	require.NoError(t, c.ws.WriteJSON(generated.BrowserAttachFrame{
		Type: "browser_attach", AgentId: c.agentID, SessionId: otherTabChat, InputMode: strPtr("dedicated"),
	}))
	c.readVideoUnavailable(t) // consume the unsolicited attach announcement first
	c.awaitTabs(t, 1, "")
	require.True(t, c.attached, "the authenticated person must be attached")
	first := c.tabs.Tabs[c.tabs.ActiveIndex]
	c.aID = requirePanelTabID(t, first)
	c.aTarget = chrome.targetForPage(t, first.Url)

	c.tabAction(t, "open", nil)
	c.awaitTabs(t, 2, "")
	second := c.tabs.Tabs[c.tabs.ActiveIndex]
	c.bID = requirePanelTabID(t, second)
	require.NotEqual(t, c.aID, c.bID, "opening B must give it a separate published ID")
	require.NotEqual(t, c.aTarget, chrome.targetForPage(t, second.Url), "A and B must be distinct browser targets")
	c.tabAction(t, "switch", &c.aID)
	c.awaitTabs(t, 2, c.aID)
	require.ElementsMatch(t, []string{c.aID, c.bID}, []string{c.tabs.Tabs[0].Id, c.tabs.Tabs[1].Id}, "both original tabs must still be open with A shown")
	c.negotiate(t)
	c.checkNotices(t, 0, "fixture setup")
	return c, chrome
}

func (c *otherTabPanel) awaitTabs(t *testing.T, count int, shown string) {
	t.Helper()
	deadline := time.Now().Add(otherTabDeadline)
	for len(c.tabs.Tabs) != count || shown != "" && activePanelInputTabID(t, c.tabs) != shown {
		c.read(t, deadline)
	}
	require.NotNil(t, c.tabs.SessionId)
	require.Equal(t, otherTabChat, *c.tabs.SessionId)
	activePanelInputTabID(t, c.tabs)
}

func (c *otherTabPanel) negotiate(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pc, channel, opened, feedback := newGatewayInputOfferPeer(t, ctx)
	c.offerSDP, c.reliable, c.feedback = pc.LocalDescription().SDP, channel, feedback
	c.inputEpoch = 1
	const offer = 1
	require.NoError(t, c.ws.WriteJSON(generated.BrowserInputOfferFrame{
		Type: "browser_input_offer", SessionId: otherTabChat, AgentId: c.agentID, Sdp: c.offerSDP,
		OfferId: offer, InputEpoch: c.inputEpoch, ControlEpoch: c.controlEpoch,
	}))
	var answer generated.BrowserInputAnswerFrame
	c.readUntil(t, "browser_input_answer", &answer)
	require.Equal(t, otherTabChat, answer.SessionId)
	require.Equal(t, offer, answer.OfferId)
	require.Equal(t, c.inputEpoch, answer.InputEpoch)
	require.Equal(t, c.controlEpoch, answer.ControlEpoch)
	require.NoError(t, pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}))
	var state generated.BrowserInputStateFrame
	c.readUntil(t, "browser_input_state", &state)
	require.Equal(t, generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: otherTabChat,
		State: "ready", OfferId: offer, InputEpoch: c.inputEpoch, ControlEpoch: c.controlEpoch}, state)
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("the person's reliable input channel did not open")
	}
}

func (c *otherTabPanel) read(t *testing.T, deadline time.Time) (string, []byte) {
	t.Helper()
	require.NoError(t, c.ws.SetReadDeadline(deadline))
	_, raw, err := c.ws.ReadMessage()
	require.NoError(t, err, "the same person socket must stay open and reply")
	var header wsTypeOnly
	require.NoError(t, json.Unmarshal(raw, &header))
	switch header.Type {
	case "error":
		t.Fatalf("unexpected protocol error: %s", raw)
	case "browser_status":
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(raw, &status))
		switch status.State {
		case "attached":
			require.False(t, c.attached, "the same attachment must stay open without reattaching")
			require.NotNil(t, status.SessionId)
			require.Equal(t, otherTabChat, *status.SessionId)
			require.False(t, status.WatchOnly != nil && *status.WatchOnly)
			c.attached = true
		case "error":
			c.notices = append(c.notices, status)
		case "detached":
			t.Fatalf("the person was detached: %s", raw)
		}
	case "browser_tabs":
		require.NoError(t, json.Unmarshal(raw, &c.tabs))
	case "browser_input_state":
		var state generated.BrowserInputStateFrame
		require.NoError(t, json.Unmarshal(raw, &state))
		require.Equal(t, "ready", state.State, "the same input connection must not fail: %s", raw)
	}
	return header.Type, raw
}

func (c *otherTabPanel) readUntil(t *testing.T, want string, dst any) {
	t.Helper()
	deadline := time.Now().Add(otherTabDeadline)
	for {
		kind, raw := c.read(t, deadline)
		if kind == want {
			require.NoError(t, json.Unmarshal(raw, dst))
			return
		}
	}
}

func (c *otherTabPanel) checkNotices(t *testing.T, count int, kind string) {
	t.Helper()
	messages := make([]string, 0, len(c.notices))
	for _, status := range c.notices {
		assert.Equal(t, strPtr(otherTabChat), status.SessionId, "%s notice must be scoped to this chat", kind)
		assert.Equal(t, boolPtr(true), status.OperationOnly, "%s may refuse the operation, not the attachment", kind)
		message := ""
		if status.Message != nil {
			message = strings.TrimSpace(*status.Message)
		}
		assert.NotEmpty(t, message, "%s notice must say something to the person", kind)
		messages = append(messages, message)
	}
	assert.Len(t, messages, count, "%s refusal messages: %q", kind, messages)
	c.notices = nil
}

// The video-unavailable reply and input notices use the same ordered WS
// writer. Asking the separate video lane after a binary completion drains
// notices without retiring the input epoch (which could discard a notice).
func (c *otherTabPanel) fenceNotices(t *testing.T) {
	t.Helper()
	c.videoOffer++
	require.NoError(t, c.ws.WriteJSON(generated.BrowserWebRTCOfferFrame{
		Type: "browser_webrtc_offer", SessionId: otherTabChat, AgentId: c.agentID, Sdp: c.offerSDP, OfferId: &c.videoOffer,
	}))
	c.readVideoUnavailable(t)
}

func (c *otherTabPanel) readVideoUnavailable(t *testing.T) {
	t.Helper()
	var video generated.BrowserWebRTCStateFrame
	c.readUntil(t, "browser_webrtc_state", &video)
	require.Equal(t, strPtr(otherTabChat), video.SessionId)
	require.False(t, video.Available, "the video lane is disabled in this fixture")
}

func (c *otherTabPanel) disconnect(t *testing.T) {
	t.Helper()
	require.NoError(t, c.ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(otherTabDeadline)))
	require.NoError(t, c.ws.Close())
	done := make(chan struct{})
	go func() {
		c.waitGateway()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(otherTabDeadline):
		t.Fatal("the gateway did not finish the viewer's disconnect")
	}
}

func (c *otherTabPanel) gesture(t *testing.T, frame generated.BrowserInputFrame) {
	t.Helper()
	seq := c.sendGesture(t, frame)
	c.awaitGesture(t, frame.Kind, seq)
}

func (c *otherTabPanel) sendGesture(t *testing.T, frame generated.BrowserInputFrame) int {
	t.Helper()
	c.seq++
	switch frame.Kind {
	case "mouse_down", "mouse_up", "key_down", "key_up":
		c.barrier++
	}
	frame.Type = "browser_input"
	frame.InputEpoch, frame.ControlEpoch = &c.inputEpoch, &c.controlEpoch
	frame.ReliableSeq, frame.GestureBarrier = &c.seq, &c.barrier
	packet, err := webrtc.EncodeInputPacket(frame)
	require.NoError(t, err)
	const tabPresence = 1 << 20 // binary v2 presence bitmap, not an empty string payload
	require.Equal(t, frame.TabId != "", binary.LittleEndian.Uint32(packet[5:9])&tabPresence != 0, "wire presence of tab_id in %s", frame.Kind)
	require.NoError(t, c.reliable.Send(packet), "send %s on the original peer", frame.Kind)
	return c.seq
}

func (c *otherTabPanel) awaitGesture(t *testing.T, kind string, seq int) {
	t.Helper()
	want, err := webrtc.EncodeInputFinished(generated.BrowserInputFinishedFrame{
		Type: "browser_input_finished", InputEpoch: c.inputEpoch, ControlEpoch: c.controlEpoch, FinishedThroughSeq: seq,
	})
	require.NoError(t, err)
	select {
	case got := <-c.feedback:
		require.False(t, got.IsString)
		require.Equal(t, want, got.Data, "%s did not finish on the original peer", kind)
	case <-time.After(otherTabDeadline):
		t.Fatalf("no completion receipt for %s on the original peer", kind)
	}
}

func (c *otherTabPanel) control(t *testing.T, kind string, send func()) {
	t.Helper()
	c.controlEpoch++
	send()
	var ack generated.BrowserInputControlAckFrame
	c.readUntil(t, "browser_input_control_ack", &ack)
	require.Equal(t, otherTabChat, ack.SessionId, "%s acknowledgement session", kind)
	require.Equal(t, c.inputEpoch, ack.InputEpoch, "%s acknowledgement input epoch", kind)
	require.Equal(t, c.controlEpoch, ack.ControlEpoch, "%s acknowledgement control epoch", kind)
	require.True(t, ack.Ok, "%s must leave the input connection usable, reason: %v", kind, ack.Reason)
	c.seq, c.barrier = 0, 0
}

func (c *otherTabPanel) tabAction(t *testing.T, action string, id *string) {
	t.Helper()
	c.control(t, action, func() {
		require.NoError(t, c.ws.WriteJSON(generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: action,
			TabId: id, InputEpoch: &c.inputEpoch, ControlEpoch: &c.controlEpoch}))
	})
}

func (c *otherTabPanel) release(t *testing.T) {
	t.Helper()
	c.control(t, "release-all", func() {
		require.NoError(t, c.ws.WriteJSON(generated.BrowserControlFrame{Type: "browser_control", Action: "release",
			InputEpoch: &c.inputEpoch, ControlEpoch: &c.controlEpoch}))
	})
}

func (c *otherTabPanel) navigate(t *testing.T, frame generated.BrowserInputFrame) {
	t.Helper()
	c.control(t, "navigate", func() {
		frame.Type, frame.InputEpoch, frame.ControlEpoch = "browser_input", &c.inputEpoch, &c.controlEpoch
		raw, err := json.Marshal(frame)
		require.NoError(t, err)
		if frame.TabId == "" {
			var legacy map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &legacy))
			delete(legacy, "tab_id") // genuinely absent in this legacy navigation frame
			raw, err = json.Marshal(legacy)
			require.NoError(t, err)
		}
		require.NoError(t, c.ws.WriteMessage(websocket.TextMessage, raw))
	})
}

// Only the Chrome process is simulated. The CDP session-to-target mapping is
// independent of the panel's tab IDs, and a Page.navigate changes only the
// addressed target's document. All targets' input commands share one ledger.
type otherTabChrome struct {
	mu      sync.Mutex
	targets map[string]string
	next    int
	events  []otherTabDelivery
	address string
}

type otherTabDelivery struct {
	target, method, kind, button, key, code, text, url string
	x, y, deltaX, deltaY                               float64
	buttons                                            int
}

func (c *otherTabChrome) mark() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

func (c *otherTabChrome) since(mark int) []otherTabDelivery {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]otherTabDelivery(nil), c.events[mark:]...)
}

func (c *otherTabChrome) pages() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	pages := make(map[string]string, len(c.targets))
	for target, page := range c.targets {
		pages[target] = page
	}
	return pages
}

func (c *otherTabChrome) targetForPage(t *testing.T, publishedURL *string) string {
	t.Helper()
	require.NotNil(t, publishedURL, "the panel must publish the fixture page's URL")
	for target, page := range c.pages() {
		if page == *publishedURL {
			return target
		}
	}
	t.Fatalf("no CDP target has the published fixture URL %q", *publishedURL)
	return ""
}

func newOtherTabChrome(t *testing.T) (string, *otherTabChrome) {
	t.Helper()
	chrome := &otherTabChrome{targets: make(map[string]string)}
	var mu sync.Mutex
	var conns []*websocket.Conn
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/destination" {
			w.WriteHeader(http.StatusOK)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		mu.Lock()
		conns = append(conns, conn)
		mu.Unlock()
		chrome.serve(conn)
	}))
	t.Cleanup(func() {
		mu.Lock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		mu.Unlock()
		server.Close()
	})
	chrome.address = server.URL + "/destination"
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/input-tab-fixture", chrome
}

type otherTabCDPCommand struct {
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Session string `json:"sessionId"`
	Params  struct {
		TargetID   string  `json:"targetId"`
		Expression string  `json:"expression"`
		Type       string  `json:"type"`
		Button     string  `json:"button"`
		Buttons    int     `json:"buttons"`
		Key        string  `json:"key"`
		Code       string  `json:"code"`
		Text       string  `json:"text"`
		URL        string  `json:"url"`
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
		DeltaX     float64 `json:"deltaX"`
		DeltaY     float64 `json:"deltaY"`
	} `json:"params"`
}

func (c *otherTabChrome) serve(conn *websocket.Conn) {
	sessions := make(map[string]string)
	for {
		var cmd otherTabCDPCommand
		if err := conn.ReadJSON(&cmd); err != nil {
			return
		}
		response := map[string]any{"id": cmd.ID, "result": c.apply(cmd, sessions)}
		if cmd.Session != "" {
			response["sessionId"] = cmd.Session
		}
		if err := conn.WriteJSON(response); err != nil {
			return
		}
	}
}

func (c *otherTabChrome) apply(cmd otherTabCDPCommand, sessions map[string]string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := cmd.Params
	target := p.TargetID
	if target == "" {
		target = sessions[cmd.Session]
	}
	page := c.targets[target]
	if strings.HasPrefix(cmd.Method, "Input.") || cmd.Method == "Page.navigate" {
		c.events = append(c.events, otherTabDelivery{target: target, method: cmd.Method, kind: p.Type, button: p.Button,
			buttons: p.Buttons, key: p.Key, code: p.Code, text: p.Text, url: p.URL, x: p.X, y: p.Y, deltaX: p.DeltaX, deltaY: p.DeltaY})
	}
	switch cmd.Method {
	case "Target.createTarget":
		c.next++
		target = fmt.Sprintf("fixture-target-%d", c.next)
		c.targets[target] = fmt.Sprintf("https://tab-fixture.test/page-%d", c.next)
		return map[string]any{"targetId": target}
	case "Target.attachToTarget":
		id := fmt.Sprintf("fixture-session-%d", len(sessions)+1)
		sessions[id] = target
		return map[string]any{"sessionId": id}
	case "Target.createBrowserContext":
		return map[string]any{"browserContextId": "fixture-context"}
	case "Target.getTargets":
		return map[string]any{"targetInfos": []any{}}
	case "Target.getTargetInfo":
		return map[string]any{"targetInfo": map[string]any{"targetId": target, "type": "page", "title": page, "url": page, "attached": true}}
	case "Target.closeTarget":
		delete(c.targets, target)
		return map[string]any{"success": page != ""}
	case "Page.addScriptToEvaluateOnNewDocument":
		return map[string]any{"identifier": "fixture-script"}
	case "Page.getFrameTree":
		return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": target, "loaderId": "fixture-loader", "url": page, "mimeType": "text/html"}}}
	case "Page.navigate":
		if page == "" {
			return map[string]any{"errorText": "no such fixture target"}
		}
		c.targets[target] = p.URL
		return map[string]any{"frameId": target, "loaderId": "fixture-navigated"}
	case "DOM.getDocument":
		return map[string]any{"root": map[string]any{"nodeId": 1, "backendNodeId": 1, "nodeType": 9, "nodeName": "#document"}}
	case "Browser.getWindowForTarget":
		return map[string]any{"windowId": 1, "bounds": map[string]any{"windowState": "normal"}}
	case "Page.getLayoutMetrics":
		return map[string]any{"cssLayoutViewport": map[string]any{"clientWidth": otherTabWidth, "clientHeight": otherTabHeight}}
	case "Runtime.evaluate":
		switch p.Expression {
		case "document.title", "document.location.toString()", "document.location.href", "window.location.href":
			return map[string]any{"result": map[string]any{"type": "string", "value": page}}
		default:
			return map[string]any{"result": viewportRuntimeEvaluate(p.Expression, func() (int, int, float64) { return otherTabWidth, otherTabHeight, 1 })}
		}
	}
	return map[string]any{}
}
