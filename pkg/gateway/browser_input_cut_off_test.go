package gateway

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/stretchr/testify/require"
)

const cutOffSentence = "Something changed on the page while you clicked or typed. Check whether it worked."

const pageAddress = "https://8.8.8.8/" // needs no name lookup; only the test browser sees it

// pageCommands is what each command for the page sends to the browser first.
var pageCommands = map[string]string{
	"navigate": "Page.navigate", "navigate_back": "Page.getNavigationHistory", "reload": "Page.reload", "stop_loading": "Page.stopLoading",
}

func requireArrived(t *testing.T, hold *cdpAnswerHold, method string) {
	t.Helper()
	select {
	case <-hold.Arrived(method):
	default:
		t.Fatalf("%s did not reach the browser", method)
	}
}

// cutOffBrowser is a browser that leaves presses unanswered on demand and knows which
// buttons and keys are down in it.
type cutOffBrowser struct {
	client  *gatewayInputClient
	entered chan string    // a command that stays unanswered has arrived
	page    *cdpAnswerHold // knows which commands for the page have arrived

	mu       sync.Mutex
	hangDown bool
	failDown string // the error that the browser answers a press with
	down     map[string]bool
	presses  int
	targets  int
}

func openCutOffBrowser(t *testing.T) *cutOffBrowser {
	t.Helper()
	b := &cutOffBrowser{entered: make(chan string, 8), down: make(map[string]bool)}
	hook := func(method string, params map[string]json.RawMessage) (bool, string) {
		field := func(name string) string {
			var value string
			_ = json.Unmarshal(params[name], &value)
			return value
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		switch kind := field("type"); {
		case kind == "mousePressed":
			b.down["button "+field("button")] = true
			b.presses++
			if b.hangDown {
				b.entered <- kind
				return true, ""
			}
			return false, b.failDown
		case kind == "mouseReleased":
			delete(b.down, "button "+field("button"))
		case kind == "rawKeyDown" || kind == "keyDown":
			b.down["key "+field("code")] = true
		case kind == "keyUp":
			delete(b.down, "key "+field("code"))
		case method == "Input.insertText" && field("text") == "keeps the browser busy":
			b.entered <- field("text")
			return true, ""
		}
		return false, ""
	}
	target := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.targets++
		if b.targets == 1 {
			return "verified-target"
		}
		return fmt.Sprintf("fixture-target-%d", b.targets)
	}
	url, observe, discovered, queried, page := newViewportCDPEndpointWithTarget(t, false, slices.Collect(maps.Values(pageCommands)), hook, target, func(int, int, float64) {})
	b.page = page
	page.Release() // nothing waits
	f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
	require.NoError(t, f.manager.Live().RefreshCaptureFrameContext(t.Context(), viewport2334Panel, f.capture), "the picture must be that of the open tab")
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	b.client = offerGatewayInputClient(t, f, 1, 1)
	return b
}

func (b *cutOffBrowser) held() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := make([]string, 0, len(b.down))
	for name := range b.down {
		names = append(names, name)
	}
	return names
}

func (b *cutOffBrowser) await(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-b.entered:
		require.Equal(t, want, got)
	case <-b.client.ctx.Done():
		t.Fatalf("%q did not reach the browser", want)
	}
}

// report waits for the next report about an input. The client's own next would throw away
// the messages to the person that come before it.
func (b *cutOffBrowser) report(t *testing.T) []byte {
	t.Helper()
	select {
	case msg := <-b.client.feedback:
		return msg.Data
	case <-b.client.ctx.Done():
		t.Fatal("no report about the input")
		return nil
	}
}

// send puts one input on its way without waiting for its end.
func (b *cutOffBrowser) send(t *testing.T, round, seq, barrier int, kind string) {
	t.Helper()
	x, y, width, height := 30.0, 20.0, 800.0, 600.0
	f := generated.BrowserInputFrame{Type: "browser_input", Kind: kind, InputEpoch: payloadInt(1), ControlEpoch: &round, ReliableSeq: &seq, GestureBarrier: &barrier,
		TabId: activeInputTabID2334(t, b.client.fixture.manager, viewport2334Panel)}
	if kind == "text" {
		f.Text = strPtr("after")
	} else {
		f.X, f.Y, f.CaptureWidth, f.CaptureHeight, f.Button = &x, &y, &width, &height, strPtr("left")
	}
	packet, err := webrtc.EncodeInputPacket(f)
	require.NoError(t, err)
	require.NoError(t, b.client.reliable.Send(packet))
}

// lostReports sends one more input after the command and counts the reports of lost
// input that come before its end. The channel keeps the order.
func (b *cutOffBrowser) lostReports(t *testing.T, round int) (lost int) {
	t.Helper()
	b.send(t, round, 1, 0, "text")
	finished := gatewayInputReceiptForEpoch(8, 1, 1, false)
	binary.LittleEndian.PutUint64(finished[17:25], math.Float64bits(float64(round)))
	for {
		select {
		case msg := <-b.client.feedback:
			if bytes.Equal(msg.Data, finished) {
				return lost
			}
			if len(msg.Data) == 34 && msg.Data[33] == 1 {
				lost++
			}
		case <-b.client.ctx.Done():
			t.Fatal("the input after the command did not finish")
		}
	}
}

// Each command lets go of everything the person held, and the person reads at most one
// message about the click that it cut off.
func TestCommandDuringAClickLetsGoAndSaysItOnce(t *testing.T) {
	tab := func(action string) func(*testing.T, *cutOffBrowser) (string, map[string]any) {
		return func(t *testing.T, b *cutOffBrowser) (string, map[string]any) {
			frame := map[string]any{"action": action}
			if action != "open" {
				tabs, _, err := b.client.fixture.manager.ListTabs(viewport2334Panel)
				require.NoError(t, err)
				require.Len(t, tabs, 2, "the command needs a second tab")
				index := 0 // switch goes back to the first tab, close closes the one in front
				if action == "close" {
					index = 1
				}
				frame["tab_id"] = tabs[index].ID
			}
			return "browser_tab_action", frame
		}
	}
	plain := func(typ string, frame map[string]any) func(*testing.T, *cutOffBrowser) (string, map[string]any) {
		return func(*testing.T, *cutOffBrowser) (string, map[string]any) { return typ, frame }
	}
	commands := []struct {
		name      string
		secondTab bool
		frame     func(*testing.T, *cutOffBrowser) (string, map[string]any)
	}{
		{"resize", false, plain("browser_viewport", map[string]any{"width": 640, "height": 480})},
		{"open tab", false, tab("open")},
		{"switch tab", true, tab("switch")},
		{"close tab", true, tab("close")},
		{"address", false, plain("browser_input", map[string]any{"kind": "navigate", "url": pageAddress})},
		{"back", false, plain("browser_input", map[string]any{"kind": "navigate_back"})},
		{"reload", false, plain("browser_input", map[string]any{"kind": "reload"})},
		{"stop", false, plain("browser_input", map[string]any{"kind": "stop_loading"})},
		{"release", false, plain("browser_control", map[string]any{"action": "release"})},
	}
	for _, command := range commands {
		for _, click := range []struct {
			name           string
			sentence, lost int
		}{
			{"the browser may have it", 1, 0},
			{"it never went out", 0, 1},
			{"it was finished", 0, 0},
		} {
			t.Run(command.name+"/"+click.name, func(t *testing.T) {
				b := openCutOffBrowser(t)
				c, round := b.client, 0
				if command.secondTab {
					round = 1
					opened := viewport2334Control(t, c, viewport2334Other, "browser_tab_action",
						generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "open", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(round)})
					requireViewport2334Ack(t, c, opened, round)
				}
				viewport2334Send(t, c, round, 1, 1, generated.BrowserInputFrame{Kind: "key_down", Key: strPtr("ArrowLeft"), Code: strPtr("ArrowLeft")})
				require.Equal(t, []string{"key ArrowLeft"}, b.held(), "the key must be down before the command")

				switch click.name {
				case "the browser may have it":
					b.mu.Lock()
					b.hangDown = true
					b.mu.Unlock()
					b.send(t, round, 2, 2, "mouse_down")
					b.await(t, "mousePressed")
					require.Len(t, b.held(), 2, "the button must be down before the command")
				case "it never went out":
					// Something else of this viewer runs, so that the press has to wait for it.
					busy, stop := context.WithCancel(c.ctx)
					defer stop()
					context.AfterFunc(viewport2334Peer(c).RetiredSource(), stop)
					started := make(chan struct{})
					viewport2334Peer(c).SetQueueTimingObserver(func(f generated.BrowserInputFrame, _ webrtc.InputQueueTiming) {
						if f.Kind == "mouse_down" {
							close(started)
						}
					})
					ended := make(chan struct{})
					go func() {
						defer close(ended)
						_ = c.fixture.manager.Live().InputContext(busy, viewport2334Panel, viewport2334Other, browser.LiveInput{Kind: "text", Text: "keeps the browser busy"})
					}()
					defer func() { stop(); <-ended }()
					b.await(t, "keeps the browser busy")
					b.send(t, round, 2, 2, "mouse_down")
					select {
					case <-started:
					case <-c.ctx.Done():
						t.Fatal("the press did not start")
					}
				case "it was finished":
					viewport2334Click(t, c, round, 2, 2, 30)
				}
				if click.name != "it was finished" {
					b.send(t, round, 3, 3, "mouse_up")
				}

				typ, frame := command.frame(t, b)
				if typ == "browser_input" {
					frame["tab_id"] = activeInputTabID2334(t, c.fixture.manager, viewport2334Panel)
				}
				frame["type"], frame["input_epoch"], frame["control_epoch"] = typ, 1, round+1
				result := viewport2334Control(t, c, viewport2334Other, typ, frame)
				require.Empty(t, b.held(), "the command left something held down")
				requireViewport2334Ack(t, c, result, round+1)
				if kind, ok := frame["kind"].(string); ok {
					requireArrived(t, b.page, pageCommands[kind])
				}
				if click.name == "it never went out" {
					require.Zero(t, b.presses, "the press went out after all")
				}
				var told []string
				for _, status := range result.statuses {
					if status.State == "error" {
						require.NotNil(t, status.Message)
						require.True(t, status.OperationOnly != nil && *status.OperationOnly, "the message must not end the live view")
						told = append(told, *status.Message)
					}
				}
				want := []string(nil)
				if click.sentence > 0 {
					want = []string{cutOffSentence}
				}
				require.Equal(t, want, told)
				require.Equal(t, click.lost, b.lostReports(t, round+1), "times the person reads that input was not carried out")
			})
		}
	}
}

// The panel sends its release also after the input connection has failed.
func TestReleaseAfterTheConnectionEndedLetsGoAndSaysItOnce(t *testing.T) {
	b := openCutOffBrowser(t)
	c := b.client
	viewport2334Send(t, c, 0, 1, 1, generated.BrowserInputFrame{Kind: "key_down", Key: strPtr("ArrowLeft"), Code: strPtr("ArrowLeft")})
	b.mu.Lock()
	b.hangDown = true
	b.mu.Unlock()
	b.send(t, 0, 2, 2, "mouse_down")
	b.await(t, "mousePressed")
	require.Len(t, b.held(), 2, "both must be down before the connection ends")

	viewport2334Peer(c).Close()
	frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1)}
	result := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	require.Empty(t, b.held(), "the release left something held down")
	requireViewport2334Status(t, result, cutOffSentence, true)
}

// A click that hangs in the browser until the time limit still brings the usual message,
// once, although only its release was waiting.
func TestClickHangingUntilTheTimeLimitSaysTheUsualMessageOnce(t *testing.T) {
	b := openCutOffBrowser(t)
	c := b.client
	b.mu.Lock()
	b.hangDown = true
	b.mu.Unlock()
	started := time.Now()
	b.send(t, 0, 1, 1, "mouse_down")
	b.await(t, "mousePressed")
	b.send(t, 0, 2, 2, "mouse_up")
	require.Equal(t, gatewayInputReceipt(8, 1, false), c.next(t))
	require.Equal(t, gatewayInputReceipt(9, 2, true), c.next(t))
	require.GreaterOrEqual(t, time.Since(started), webrtc.InputLimit-100*time.Millisecond, "the limit was not reached")
	b.send(t, 0, 3, 2, "text")
	require.Equal(t, gatewayInputReceipt(8, 3, false), c.next(t), "the message must come once")
	require.Empty(t, b.held())
}

// The panel builds a new input connection, for example with Retry, while a click hangs.
func TestNewConnectionDuringAClickSaysItOnce(t *testing.T) {
	b := openCutOffBrowser(t)
	c := b.client
	b.mu.Lock()
	b.hangDown = true
	b.mu.Unlock()
	b.send(t, 0, 1, 1, "mouse_down")
	b.await(t, "mousePressed")
	f := c.fixture
	raw, err := json.Marshal(generated.BrowserInputOfferFrame{Type: "browser_input_offer", SessionId: "chat", AgentId: f.agentID, OfferId: 2, InputEpoch: 2, ControlEpoch: 0, Sdp: "no connection comes of this"})
	require.NoError(t, err)
	f.handler.dispatchDedicatedInputOffer(f.conn, f.state, "fixture-viewer", raw, f.cfg)
	var told []string
	for {
		select {
		case out := <-f.conn.sendCh:
			if !f.conn.canSendFrame(out) {
				continue
			}
			var got struct {
				Type    string `json:"type"`
				State   string `json:"state"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(out.data, &got))
			if got.Type == "browser_status" {
				told = append(told, got.Message)
			}
			if got.Type == "browser_input_state" { // the old connection has ended before this
				require.Equal(t, "failed", got.State)
				require.Equal(t, []string{cutOffSentence}, told)
				require.Empty(t, b.held(), "the click must be let go")
				return
			}
		case <-c.ctx.Done():
			t.Fatal("the new connection got no answer")
		}
	}
}

// endsAtTheLook is a source that a command ends exactly when somebody looks for the nth
// time whether it has ended, counted from when the input has come back from the browser.
type endsAtTheLook struct {
	context.Context
	left *int // 0 means never
	end  func()
}

func (s endsAtTheLook) Err() error {
	if *s.left > 0 {
		if *s.left--; *s.left == 0 {
			s.end()
		}
	}
	return s.Context.Err()
}

// A command can end the source of a click while the click comes back with an error. The
// person reads one message, whenever that happens.
func TestCommandAtTheMomentAClickFailsIsNotSilent(t *testing.T) {
	failed := errors.New("no answer from the page")
	for look := 0; look <= 4; look++ {
		t.Run(fmt.Sprintf("look %d", look), func(t *testing.T) {
			var told []error
			route, err := withWebRTCInputRoute(t.Context(), webRTCInputRouteManager(t), "panel", func(_ context.Context, _ string, err error) { told = append(told, err) })
			require.NoError(t, err)
			peer := webrtc.NewDedicatedInputPeer(route, webrtc.Config{}, 1, 0, func(context.Context, generated.BrowserInputFrame) {}, nil, nil)
			defer peer.Close()
			source := endsAtTheLook{peer.RetiredSource(), new(int), func() { _, _, _ = peer.PauseControl(1) }}
			sink := newWebRTCContextInputSinkWithDispatch(false, func(_ context.Context, _ *browser.BrowserManager, _, _ string, in browser.LiveInput) error {
				*in.Reached = true
				*source.left = look
				return failed
			})
			sink(source, "viewer", []byte(`{"type":"browser_input","kind":"mouse_down","button":"left","x":1,"y":1,"capture_width":640,"capture_height":480}`))
			want := failed
			if look == 1 {
				want = errInputMayHaveArrived
			}
			require.Equal(t, []error{want}, told)
		})
	}
}

// The message about a click that failed before the command still has to be sent when the
// command comes.
func TestMessageAboutAFailedClickOutlivesTheNextCommand(t *testing.T) {
	b := openCutOffBrowser(t)
	c := b.client
	b.mu.Lock()
	b.failDown = "the page has gone"
	b.mu.Unlock()
	b.send(t, 0, 1, 1, "mouse_down")
	require.Equal(t, gatewayInputReceipt(8, 1, false), b.report(t), "the click must have come back")
	frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1)}
	result := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	requireViewport2334Ack(t, c, result, 1)
	require.Len(t, result.statuses, 1, "the person must read once that the click failed")
	require.NotNil(t, result.statuses[0].Message)
	require.Contains(t, *result.statuses[0].Message, "the page has gone")
}

// A new input connection takes the place of the old one while a click there still waits for
// the browser to be free. When the old one fails, the panel first lets go of everything.
func TestNewConnectionSaysOnceThatAWaitingClickNeverWentOut(t *testing.T) {
	const notCarriedOut = "The browser didn't respond. Your last clicks and keys were not carried out."
	for _, tc := range []struct {
		waits  string
		failed bool
		want   []string
	}{
		{waits: "mouse_down", want: []string{notCarriedOut}},
		{waits: "mouse_up"},
		{},
		{waits: "mouse_down", failed: true, want: []string{notCarriedOut}},
		{waits: "mouse_up", failed: true},
		{failed: true},
	} {
		kind, want := tc.waits, tc.want
		t.Run(fmt.Sprintf("waits: %s, failed: %t", kind, tc.failed), func(t *testing.T) {
			b := openCutOffBrowser(t)
			f := b.client.fixture
			busy, stop := context.WithCancel(b.client.ctx)
			ended := make(chan struct{})
			go func() { // something else of this viewer runs
				defer close(ended)
				_ = f.manager.Live().InputContext(busy, viewport2334Panel, viewport2334Other, browser.LiveInput{Kind: "text", Text: "keeps the browser busy"})
			}()
			defer func() { stop(); <-ended }()
			b.await(t, "keeps the browser busy")
			if kind != "" {
				started := make(chan struct{})
				viewport2334Peer(b.client).SetQueueTimingObserver(func(generated.BrowserInputFrame, webrtc.InputQueueTiming) { close(started) })
				b.send(t, 0, 1, 1, kind)
				select {
				case <-started:
				case <-b.client.ctx.Done():
					t.Fatal("the input did not start")
				}
			}
			var told []string
			round := 0
			if tc.failed {
				peer := viewport2334Peer(b.client)
				require.NoError(t, b.client.reliable.Close())
				select {
				case <-peer.Closed():
				case <-b.client.ctx.Done():
					t.Fatal("the connection did not end")
				}
				stop() // the browser is free again, so letting go works
				<-ended
				round = 1
				result := viewport2334Control(t, b.client, viewport2334Other, "browser_control",
					generated.BrowserControlFrame{Type: "browser_control", Action: "release", InputEpoch: payloadInt(1), ControlEpoch: &round})
				require.Len(t, result.acks, 1)
				require.True(t, result.acks[0].Ok, "letting go works without the connection")
				for _, status := range result.statuses {
					told = append(told, *status.Message)
				}
			}
			raw, err := json.Marshal(generated.BrowserInputOfferFrame{Type: "browser_input_offer", SessionId: "chat", AgentId: f.agentID, OfferId: 2, InputEpoch: 2, ControlEpoch: round, Sdp: "no connection comes of this"})
			require.NoError(t, err)
			f.handler.dispatchDedicatedInputOffer(f.conn, f.state, "fixture-viewer", raw, f.cfg)
			for {
				select {
				case out := <-f.conn.sendCh:
					if !f.conn.canSendFrame(out) {
						continue
					}
					var got struct {
						Type    string `json:"type"`
						Message string `json:"message"`
						Epoch   int    `json:"input_epoch"`
					}
					require.NoError(t, json.Unmarshal(out.data, &got))
					if got.Type == "browser_status" {
						told = append(told, got.Message)
					}
					if got.Type == "browser_input_state" && got.Epoch == 2 { // the old connection has ended before this
						require.Equal(t, want, told)
						require.Zero(t, b.presses, "the press went out after all")
						return
					}
				case <-b.client.ctx.Done():
					t.Fatal("the new connection got no answer")
				}
			}
		})
	}
}
