package gateway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

const (
	viewport2334Driver = "first-connection"
	viewport2334Other  = "fixture-viewer"
	viewport2334Panel  = "panel"
	viewport2334Chat   = "chat"
)

type viewport2334Input struct{ kind, x, text string }

func TestBothViewersInputArrivesBeforeAndAfterReleaseOrDetach2334(t *testing.T) {
	for _, ending := range []string{"release", "detach"} {
		t.Run(ending, func(t *testing.T) {
			commands := make(chan viewport2334Input, 16)
			other := openViewport2334Client(t, func(method string, params map[string]json.RawMessage) (bool, string) {
				switch method {
				case "Input.dispatchMouseEvent":
					commands <- viewport2334Input{kind: string(params["type"]), x: string(params["x"])}
				case "Input.insertText":
					commands <- viewport2334Input{kind: method, text: string(params["text"])}
				}
				return false, ""
			})
			addViewport2334Driver(t, other.fixture)
			driver := openViewport2334DriverInput(t, other.fixture)
			peer := viewport2334Peer(other)
			require.NotNil(t, peer)
			const round = 1
			r := resizeViewport2334(t, other, viewport2334Other, round, 800, 600)
			require.Empty(t, r.statuses, "a valid size does not warn because another viewer is attached")
			requireViewport2334Open(t, other, peer, r, round)
			source := peer.RetiredSource()

			viewport2334Click(t, driver, 0, 1, 1, 10)
			viewport2334Send(t, driver, 0, 3, 2, generated.BrowserInputFrame{Kind: "text", Text: strPtr("amber")})
			requireViewport2334Inputs(t, commands, []viewport2334Input{
				{kind: `"mousePressed"`, x: "10"}, {kind: `"mouseReleased"`, x: "10"}, {kind: "Input.insertText", text: `"amber"`},
			})

			// Check the browser commands, not just the input receipts.
			viewport2334Click(t, other, round, 1, 1, 30)
			viewport2334Send(t, other, round, 3, 2, generated.BrowserInputFrame{Kind: "text", Text: strPtr("cobalt")})
			requireViewport2334Inputs(t, commands, []viewport2334Input{
				{kind: `"mousePressed"`, x: "30"}, {kind: `"mouseReleased"`, x: "30"}, {kind: "Input.insertText", text: `"cobalt"`},
			})
			requireViewport2334Open(t, other, peer, r, round)

			if ending == "release" {
				frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release",
					InputEpoch: payloadInt(driver.inputEpoch), ControlEpoch: payloadInt(1)}
				released := viewport2334Control(t, driver, viewport2334Driver, frame.Type, frame)
				requireViewport2334Ack(t, driver, released, 1)
				require.Empty(t, released.statuses, "successful release has no status frame")
			} else {
				f := driver.fixture
				f.handler.handleDetach(f.conn, f.state, viewport2334Driver)
				f.handler.detachWebRTCViewer(f.state, viewport2334Driver)
				detached := readWCFrame(t, f.conn, 2*time.Second)
				require.Equal(t, "browser_status", detached.Type)
				require.Equal(t, "detached", detached.State)
			}
			require.True(t, source == peer.RetiredSource(), "the second viewer's input source was replaced")

			viewport2334Click(t, other, round, 4, 3, 30)
			want := []viewport2334Input{{kind: `"mousePressed"`, x: "30"}, {kind: `"mouseReleased"`, x: "30"}}
			if ending == "release" {
				viewport2334Send(t, other, round, 6, 4, generated.BrowserInputFrame{Kind: "text", Text: strPtr("indigo")})
				want = append(want, viewport2334Input{kind: "Input.insertText", text: `"indigo"`})
			}
			requireViewport2334Inputs(t, commands, want)
			requireViewport2334Open(t, other, peer, r, round)
			require.True(t, source == peer.RetiredSource(), "the second viewer's input recovered by reopening its source")
		})
	}
}

// barrier counts presses and releases only; typed text does not advance it.
func viewport2334Click(t *testing.T, c *gatewayInputClient, round, seq, barrier int, x float64) {
	t.Helper()
	y, width, height := 20.0, 800.0, 600.0
	frame := generated.BrowserInputFrame{Kind: "mouse_down", X: &x, Y: &y, CaptureWidth: &width, CaptureHeight: &height, Button: strPtr("left")}
	viewport2334Send(t, c, round, seq, barrier, frame)
	frame.Kind = "mouse_up"
	viewport2334Send(t, c, round, seq+1, barrier+1, frame)
}

func viewport2334Send(t *testing.T, c *gatewayInputClient, round, seq, barrier int, frame generated.BrowserInputFrame) {
	t.Helper()
	frame.Type, frame.InputEpoch, frame.ControlEpoch = "browser_input", payloadInt(c.inputEpoch), &round
	frame.TabId = activeInputTabID2334(t, c.fixture.manager, viewport2334Panel)
	frame.ReliableSeq, frame.GestureBarrier = &seq, &barrier
	packet, err := webrtc.EncodeInputPacket(frame)
	require.NoError(t, err)
	require.NoError(t, c.reliable.Send(packet), "could not send %s in control round %d", frame.Kind, round)
	finished := gatewayInputReceiptForEpoch(8, c.inputEpoch, seq, false)
	binary.LittleEndian.PutUint64(finished[17:25], math.Float64bits(float64(round)))
	require.Equal(t, finished, c.next(t), "input %s did not finish in control round %d", frame.Kind, round)
}

func activeInputTabID2334(t *testing.T, manager *browser.BrowserManager, panel string) string {
	t.Helper()
	tabs, active, err := manager.ListTabs(panel)
	require.NoError(t, err)
	// Use a separate output queue so obtaining the published tab list does
	// not consume frames that are part of the test's own assertions.
	out := newTestBrowserWSConn()
	_, publishTabs := browserAttachCallbacks(out, context.Background(), "fixture-chat", "fixture-reader")
	publishTabs(tabs, active)
	data, ok := out.takeLatest()
	require.True(t, ok, "server must publish the tab list")
	var published generated.BrowserTabsFrame
	require.NoError(t, json.Unmarshal(data, &published))
	require.Equal(t, string(generated.WsFrameTypeBrowserTabs), published.Type)
	require.GreaterOrEqual(t, published.ActiveIndex, 0, "the panel must have a selected tab")
	require.Less(t, published.ActiveIndex, len(published.Tabs))
	require.NotEmpty(t, published.Tabs[published.ActiveIndex].Id)
	return published.Tabs[published.ActiveIndex].Id
}

// A valid tab ID for input sent to a different, deliberately unattached route.
func independentInputTabID2334(t *testing.T) string {
	t.Helper()
	f := newHandlerContextFixture(t, false)
	return activeInputTabID2334(t, f.manager, "panel")
}

func inputWithTestTab2334(t *testing.T, raw string, tabID string) []byte {
	t.Helper()
	var frame map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &frame))
	id, err := json.Marshal(tabID)
	require.NoError(t, err)
	frame["tab_id"] = id
	data, err := json.Marshal(frame)
	require.NoError(t, err)
	return data
}

func requireViewport2334Inputs(t *testing.T, commands <-chan viewport2334Input, want []viewport2334Input) {
	t.Helper()
	var got []viewport2334Input
	for len(commands) > 0 {
		got = append(got, <-commands)
	}
	require.Equal(t, want, got, "tab input in dispatch order")
}

func TestRefusedViewportKeepsInputAimedAtTheShownPicture2334(t *testing.T) {
	chrome := heldWireChrome(t)
	old, next := [2]int{800, 600}, [2]int{960, 720}
	c, page := openViewportRefusalPage2334(t, chrome, old)
	peer := viewport2334Peer(c)
	require.NotNil(t, peer)
	assertGeometry := func(want [2]int) {
		t.Helper()
		actual := viewportRefusalPageSize2334(t, page)
		require.Equal(t, want, actual, "Chrome page size")
		picture := c.fixture.capture.FrameState()
		require.Equal(t, want, [2]int{picture.Width, picture.Height}, "size of the shared picture")
	}
	assertGeometry(old)

	// These dimensions are valid on the wire, but together at 2× they
	// exceed the browser's physical-pixel budget.
	scale := 2.0
	frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: 4096, Height: 3072,
		DeviceScaleFactor: &scale, InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(1)}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	validation, unavailable := ValidateInboundFrameJSON("BrowserViewportFrame", raw)
	require.False(t, unavailable)
	require.Empty(t, validation, "must reach viewport execution rather than fail wire admission")
	r := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	requireViewport2334Open(t, c, peer, r, 1)
	requireViewport2334Status(t, r, "could not resize the browser viewport", true)
	assertGeometry(old)
	frame.ControlEpoch = payloadInt(2)
	r = viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	requireViewport2334Open(t, c, peer, r, 2)
	require.Empty(t, r.statuses, "the same refusal is reported only once")
	assertGeometry(old)

	// Place a small target at the chosen point in the retained picture.
	// Count clicks on the surrounding page too so a mis-aimed click is not
	// mistaken for an input that never ran.
	installed, err := chromedp.Run(page, chromedp.Evaluate[bool](`(() => {
		const marker = document.createElement('button');
		marker.id = 'retained-picture-target';
		marker.style.cssText = 'position:fixed;left:190px;top:290px;width:20px;height:20px;padding:0';
		document.body.append(marker);
		window.viewportClicks = [];
		document.addEventListener('click', e => window.viewportClicks.push({id:e.target.id, x:e.clientX, y:e.clientY}), true);
		return true;
	})()`))
	require.NoError(t, err)
	require.True(t, installed)
	x, y := 200.0, 300.0
	picture := c.fixture.capture.FrameState()
	width, height := float64(picture.Width), float64(picture.Height)
	click := generated.BrowserInputFrame{Kind: "mouse_down", X: &x, Y: &y, CaptureWidth: &width, CaptureHeight: &height, Button: strPtr("left")}
	viewport2334Send(t, c, 2, 1, 1, click)
	click.Kind = "mouse_up"
	viewport2334Send(t, c, 2, 2, 2, click)
	type pageClick struct {
		ID string `json:"id"`
		X  int    `json:"x"`
		Y  int    `json:"y"`
	}
	clicks, err := chromedp.Run(page, chromedp.Evaluate[[]pageClick](`window.viewportClicks`))
	require.NoError(t, err)
	require.Equal(t, []pageClick{{ID: "retained-picture-target", X: int(x), Y: int(y)}}, clicks,
		"the real page click must land on the target in the retained picture")

	r = resizeViewport2334(t, c, viewport2334Other, 3, next[0], next[1])
	requireViewport2334Open(t, c, peer, r, 3)
	require.Empty(t, r.statuses, "a valid resize after refusal does not warn")
	assertGeometry(next)
}

// A real page and real input channel make the click observable after Chrome
// handles it. The capture object carries geometry without starting an encoder.
func openViewportRefusalPage2334(t *testing.T, chrome string, size [2]int) (*gatewayInputClient, context.Context) {
	t.Helper()
	require.NotEmpty(t, chrome)
	var (
		h       *BrowserWSHandler
		al      *agent.AgentLoop
		agentID string
		mgr     *browser.BrowserManager
	)
	for attempt := range 2 {
		h, al = newBrowserWSTestHandler(t, func(cfg *config.Config) {
			b := &cfg.Tools.Browser
			// Chrome's workspace profile is created beside this path.
			b.ExecPath, b.ProfileDir, b.StartPageURL = chrome, filepath.Join(t.TempDir(), "profile"), "about:blank"
			b.Headless, b.TrustPathChrome, b.WebRTCEnabled = true, true, true
		})
		agentID = primaryChatAgent(al.GetRegistry()).ID
		var outcome agent.BrowserResolveOutcome
		mgr, outcome = al.BrowserManagerForAgent(context.Background(), agentID, "")
		require.Equal(t, agent.BrowserResolveOK, outcome)
		require.NotNil(t, mgr)

		// Let Chrome's own 20-second limit fire and the failed process finish
		// shutting down before the test stops waiting for the startup error.
		startup, cancelStartup := context.WithTimeout(context.Background(), 30*time.Second)
		err := mgr.Live().AttachContext(startup, viewport2334Panel, viewport2334Other, nil, nil)
		cancelStartup()
		if attempt == 0 && errors.Is(err, context.DeadlineExceeded) {
			mgr.Shutdown()
			if pool := al.BrowserPool(); pool != nil {
				pool.Shutdown()
			}
			t.Logf("Chrome did not start in time; trying once more: %v", err)
			if os.Getenv("GITHUB_ACTIONS") == "true" {
				_, writeErr := fmt.Printf("::warning::Chrome needed longer than 20 seconds to start, started a second time (%s)\n", t.Name())
				require.NoError(t, writeErr)
			}
			continue
		}
		t.Cleanup(mgr.Shutdown)
		require.NoError(t, err)
		break
	}

	// Setting up and checking the page should not spend the startup budget.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	live := mgr.Live()
	t.Cleanup(func() { live.Detach(viewport2334Panel, viewport2334Other) })
	changed, err := live.SetViewportContext(ctx, viewport2334Panel, size[0], size[1], 1)
	require.NoError(t, err, "establish the initial real viewport")
	require.True(t, changed)
	page, err := mgr.SessionContext(ctx, viewport2334Panel)
	require.NoError(t, err)
	require.Equal(t, size, viewportRefusalPageSize2334(t, page))

	relay := &handlerContextRelay{}
	var starts int32
	capture, err := browser.NewCaptureSessionWithDeps(nil, agentID, relay, fakeEncoderStarter(&starts, nil), nil)
	require.NoError(t, err)
	t.Cleanup(capture.Stop)
	target := chromedp.FromContext(page).Target
	require.NotNil(t, target, "Chrome established the page's DevTools target")
	_, err = capture.BeginFrameTransition(string(target.TargetID), size[0], size[1], 1)
	require.NoError(t, err)
	_, err = mgr.EnsureCaptureSessionForPanel(viewport2334Panel, func() (*browser.CaptureSession, error) { return capture, nil })
	require.NoError(t, err)
	h.captures.set(mgr.BrowsingKey().String(), capture)
	state := &browserConnState{}
	require.True(t, state.bindAttachment(state.beginAttach(), mgr, viewport2334Chat, viewport2334Panel))
	state.setDedicatedInput(true)
	t.Cleanup(func() { state.setDedicatedInput(false); state.clearAttachment(); h.Wait() })
	f := handlerContextFixture{handler: h, cfg: al.GetConfig(), manager: mgr, capture: capture, relay: relay,
		state: state, conn: newTestBrowserWSConn(), agentID: agentID, original: state.attachmentRequest().ctx}
	return offerGatewayInputClient(t, f, 1, 1), page
}

func viewportRefusalPageSize2334(t *testing.T, page context.Context) [2]int {
	t.Helper()
	size, err := chromedp.Run(page, chromedp.Evaluate[[2]int](`[window.innerWidth,window.innerHeight]`))
	require.NoError(t, err)
	return size
}

func TestReleaseDispatchErrorKeepsNegativeInputAck2334(t *testing.T) {
	attempts := make(chan string, 1)
	c := openViewport2334Client(t, func(method string, params map[string]json.RawMessage) (bool, string) {
		if method == "Input.dispatchKeyEvent" && string(params["type"]) == `"keyUp"` {
			select {
			case attempts <- string(params["code"]):
			default:
			}
			return false, "cannot release key"
		}
		return false, ""
	})
	// Seed a hold outside the dedicated input source so the failing key-up
	// comes from the explicit viewer release, not source retirement.
	require.NoError(t, c.fixture.manager.Live().Input(viewport2334Panel, viewport2334Other,
		browser.LiveInput{Kind: "key_down", Key: "a", Code: "KeyA"}))
	frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release",
		InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(1)}
	r := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	select {
	case code := <-attempts:
		require.Equal(t, `"KeyA"`, code, "the browser rejected the held key's release")
	default:
		t.Fatal("the release never reached the browser")
	}
	require.Len(t, r.statuses, 1, "the real release failure is surfaced")
	require.Equal(t, "error", r.statuses[0].State)
	require.Equal(t, strPtr(viewport2334Chat), r.statuses[0].SessionId)
	require.Equal(t, boolPtr(true), r.statuses[0].OperationOnly)
	require.NotNil(t, r.statuses[0].Message)
	require.NotEmpty(t, *r.statuses[0].Message)
	requireViewport2334Denied(t, c, r)
}

func TestUnreadableViewportRefusesDedicatedInput2334(t *testing.T) {
	c := openViewport2334Client(t, nil)
	peer := viewport2334Peer(c)
	require.NotNil(t, peer)
	raw := json.RawMessage(`{"type":"browser_viewport","width":"unreadable","height":600,"input_epoch":1,"control_epoch":1}`)
	var frame generated.BrowserViewportFrame
	require.Error(t, json.Unmarshal(raw, &frame), "the viewport payload must not decode")
	var identity generated.BrowserInputFrame
	require.NoError(t, json.Unmarshal(raw, &identity), "the dedicated control identity must still decode")
	r := viewport2334Control(t, c, viewport2334Other, "browser_viewport", raw)
	require.Equal(t, []generated.BrowserInputControlAckFrame{{Type: "browser_input_control_ack",
		SessionId: viewport2334Chat, InputEpoch: c.inputEpoch, ControlEpoch: 1, Ok: false,
		Reason: strPtr("Invalid browser control message.")}}, r.acks)
	select {
	case <-peer.Closed():
	case <-c.ctx.Done():
		t.Fatal("an unreadable viewport did not close the dedicated input peer")
	}
}

func TestViewportWithoutBrowserOrSessionDoesNotSucceed2334(t *testing.T) {
	// An incomplete route is rejected by attachment admission before the
	// dedicated dispatcher runs the viewport handler. Test its local result,
	// not an ACK that the public route cannot produce from this branch.
	wc, state := newControlTestFixtures(t)
	h := &BrowserWSHandler{}
	raw := marshalViewportFrame(t, 900, 600)
	valid := state.commandAttachment()
	apply := func(a browserAttachmentSnapshot) bool {
		return runBrowserInputControl(a.ctx, func(ctx context.Context) {
			h.handleViewportContext(ctx, wc, state, a, viewport2334Other, raw)
		})
	}
	require.True(t, apply(valid), "the same valid frame must succeed with a complete attachment")
	withoutBrowser, withoutSession := valid, valid
	withoutBrowser.mgr = nil
	withoutSession.sessionID = ""
	require.False(t, apply(withoutBrowser), "a viewport without a browser is not successful")
	require.False(t, apply(withoutSession), "a viewport without a session is not successful")
}

func TestRepeatedViewportRefusalThrottlesOperationNotice2334(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	bad := oversizedViewportFrame2334(t)
	f.handler.handleViewport(f.conn, f.state, viewport2334Other, bad)
	var status generated.BrowserStatusFrame
	require.NoError(t, json.Unmarshal(drainOneFrame(t, f.conn), &status))
	requireViewport2334Status(t, viewport2334Result{statuses: []generated.BrowserStatusFrame{status}}, "could not resize the browser viewport", true)
	f.handler.handleViewport(f.conn, f.state, viewport2334Other, bad)
	require.Empty(t, f.conn.sendCh, "a second identical resize error must not warn immediately")
}

func openViewport2334Client(t *testing.T, hook fixtureCDPInputHook) *gatewayInputClient {
	t.Helper()
	url, observe, discovered, queried, _ := newViewportCDPEndpointWithInput(t, false, nil, hook, func(int, int, float64) {})
	f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	return offerGatewayInputClient(t, f, 1, 1)
}

func addViewport2334Driver(t *testing.T, f handlerContextFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.original, 5*time.Second)
	defer cancel()
	live := f.manager.Live()
	err := live.AttachContext(ctx, viewport2334Panel, viewport2334Driver, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { live.Detach(viewport2334Panel, viewport2334Driver) })
}

func openViewport2334DriverInput(t *testing.T, f handlerContextFixture) *gatewayInputClient {
	t.Helper()
	state, conn := &browserConnState{}, newTestBrowserWSConn()
	require.True(t, state.bindAttachment(state.beginAttach(), f.manager, viewport2334Chat, viewport2334Panel))
	state.setDedicatedInput(true)
	t.Cleanup(func() { state.setDedicatedInput(false); state.clearAttachment() })
	ctx, cancel := context.WithTimeout(state.attachmentRequest().ctx, 8*time.Second)
	t.Cleanup(cancel)
	pc, channel, opened, feedback := newGatewayInputOfferPeer(t, ctx)
	raw, err := json.Marshal(generated.BrowserInputOfferFrame{Type: "browser_input_offer", SessionId: viewport2334Chat,
		AgentId: f.agentID, OfferId: 1, InputEpoch: 1, Sdp: pc.LocalDescription().SDP})
	require.NoError(t, err)
	f.handler.dispatchDedicatedInputOffer(conn, state, viewport2334Driver, raw, f.cfg)
	select {
	case out := <-conn.sendCh:
		require.True(t, conn.canSendFrame(out))
		var answer generated.BrowserInputAnswerFrame
		require.NoError(t, json.Unmarshal(out.data, &answer))
		require.Equal(t, "browser_input_answer", answer.Type)
		require.Equal(t, viewport2334Chat, answer.SessionId)
		require.Equal(t, [3]int{1, 1, 0}, [3]int{answer.InputEpoch, answer.OfferId, answer.ControlEpoch})
		require.NoError(t, pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}))
	case <-ctx.Done():
		t.Fatal("the first input offer received no answer")
	}
	select {
	case out := <-conn.sendCh:
		require.True(t, conn.canSendFrame(out))
		var ready generated.BrowserInputStateFrame
		require.NoError(t, json.Unmarshal(out.data, &ready))
		require.Equal(t, generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: viewport2334Chat, State: "ready", OfferId: 1, InputEpoch: 1}, ready)
	case <-ctx.Done():
		t.Fatal("the first input connection did not report ready")
	}
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("the first input channel did not open")
	}
	f.state, f.conn = state, conn
	return &gatewayInputClient{ctx: ctx, fixture: f, inputEpoch: 1, reliable: channel, feedback: feedback}
}

type viewport2334Result struct {
	acks     []generated.BrowserInputControlAckFrame
	statuses []generated.BrowserStatusFrame
	failed   []generated.BrowserInputStateFrame
}

func resizeViewport2334(t *testing.T, c *gatewayInputClient, viewer string, epoch, width, height int) viewport2334Result {
	t.Helper()
	frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: width, Height: height,
		InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(epoch)}
	return viewport2334Control(t, c, viewer, frame.Type, frame)
}

func viewport2334Control(t *testing.T, c *gatewayInputClient, viewer, typ string, frame any) viewport2334Result {
	t.Helper()
	f := c.fixture
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	f.handler.dispatchDedicatedControl(f.conn, f.state, viewer, raw, typ)
	// An ACK alone can arrive before failure cleanup. A trailing job proves
	// the entire control operation has returned before the frames are read.
	done := make(chan struct{})
	require.True(t, f.state.commands.submit(&f.handler.activeConns, browserCommand{run: func(context.Context) { close(done) }}))
	select {
	case <-done:
	case <-c.ctx.Done():
		t.Fatal("dedicated control did not finish")
	}
	var r viewport2334Result
	for {
		select {
		case out := <-f.conn.sendCh:
			if !f.conn.canSendFrame(out) {
				continue
			}
			var tag struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(out.data, &tag))
			switch tag.Type {
			case "browser_input_control_ack":
				var ack generated.BrowserInputControlAckFrame
				require.NoError(t, json.Unmarshal(out.data, &ack))
				r.acks = append(r.acks, ack)
			case "browser_status":
				var status generated.BrowserStatusFrame
				require.NoError(t, json.Unmarshal(out.data, &status))
				r.statuses = append(r.statuses, status)
			case "browser_input_state":
				var state generated.BrowserInputStateFrame
				require.NoError(t, json.Unmarshal(out.data, &state))
				if state.State == "failed" {
					r.failed = append(r.failed, state)
				}
			}
		default:
			return r
		}
	}
}

func viewport2334Peer(c *gatewayInputClient) *webrtc.DedicatedInputPeer {
	d := c.fixture.state.dedicatedInput()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.peer
}

func requireViewport2334Status(t *testing.T, r viewport2334Result, message string, operationOnly bool) {
	t.Helper()
	require.Len(t, r.statuses, 1)
	s := r.statuses[0]
	require.Equal(t, "error", s.State)
	require.Equal(t, strPtr(viewport2334Chat), s.SessionId)
	require.Equal(t, strPtr(message), s.Message)
	require.Equal(t, operationOnly, s.OperationOnly != nil && *s.OperationOnly, "wrong refusal scope")
}

func requireViewport2334Ack(t *testing.T, c *gatewayInputClient, r viewport2334Result, epoch int) {
	t.Helper()
	require.NotEmpty(t, r.acks, "missing acknowledgement for control round %d", epoch)
	for _, ack := range r.acks {
		require.Equal(t, viewport2334Chat, ack.SessionId)
		require.Equal(t, c.inputEpoch, ack.InputEpoch)
		require.Equal(t, epoch, ack.ControlEpoch)
		require.True(t, ack.Ok, "input control round %d was negatively acknowledged", epoch)
	}
	require.Len(t, r.acks, 1)
	require.Empty(t, r.failed, "successful operation announced an input failure")
}

func requireViewport2334Open(t *testing.T, c *gatewayInputClient, peer *webrtc.DedicatedInputPeer, r viewport2334Result, epoch int) {
	t.Helper()
	requireViewport2334Ack(t, c, r, epoch)
	require.Same(t, peer, viewport2334Peer(c), "the operation replaced the input peer")
	require.NoError(t, peer.RetiredSource().Err(), "the operation retired the input source")
	require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState(), "the operation closed the input channel")
}

func requireViewport2334Denied(t *testing.T, c *gatewayInputClient, r viewport2334Result) {
	t.Helper()
	require.NotEmpty(t, r.acks, "missing negative acknowledgement")
	for _, ack := range r.acks {
		require.Equal(t, viewport2334Chat, ack.SessionId)
		require.Equal(t, c.inputEpoch, ack.InputEpoch)
		require.Equal(t, 1, ack.ControlEpoch)
		require.False(t, ack.Ok, "a real control failure was acknowledged as success")
	}
}

func oversizedViewportFrame2334(t *testing.T) []byte {
	t.Helper()
	scale := 2.0
	frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: 4096, Height: 3072, DeviceScaleFactor: &scale}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	validation, unavailable := ValidateInboundFrameJSON("BrowserViewportFrame", raw)
	require.False(t, unavailable)
	require.Empty(t, validation, "must reach viewport execution rather than fail wire admission")
	return raw
}
