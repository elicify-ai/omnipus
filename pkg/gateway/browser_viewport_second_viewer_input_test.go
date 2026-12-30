package gateway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

const (
	viewport2334Driver = "first-connection"
	viewport2334Other  = "fixture-viewer"
	viewport2334Panel  = "panel"
	viewport2334Chat   = "chat"
	viewport2334Notice = "Another viewer is driving this browser, so the shared tab keeps their window size. " +
		"The picture will fit your panel once they release control."
)

func TestSecondViewerViewportRefusalKeepsInputAndDriverSize2334(t *testing.T) {
	c := openViewport2334Client(t, nil)
	addViewport2334Driver(t, c.fixture)
	live := c.fixture.manager.Live()
	const width, height = 1000, 700
	applied, err := live.SetViewportContext(c.ctx, viewport2334Panel, width, height, 1)
	require.NoError(t, err)
	require.True(t, applied, "the starting window size was not applied")
	w, h, measured := live.CSSViewport(viewport2334Panel)
	require.True(t, measured, "the starting tab size was not measured")
	require.Equal(t, [2]int{width, height}, [2]int{w, h})
	peer := viewport2334Peer(c)
	require.NotNil(t, peer, "the input offer did not install a peer")

	r := refuseViewport2334(t, c, 1, 900, 600)
	requireViewport2334Status(t, r, viewport2334Notice, true)
	requireViewport2334Open(t, c, peer, r, 1)
	w, h, measured = live.CSSViewport(viewport2334Panel)
	require.True(t, measured, "the refusal invalidated the shared tab's measured size")
	require.Equal(t, [2]int{width, height}, [2]int{w, h}, "the refused size changed the shared tab")
	size := c.fixture.capture.FrameState()
	require.Equal(t, [2]int{width, height}, [2]int{size.Width, size.Height}, "the refused size changed the shared picture")
	require.Equal(t, viewport2334Driver, live.Controller(viewport2334Panel))
}

type viewport2334Input struct{ kind, x, text string }

func TestSecondViewerInputResumesAfterDriverLetsGo2334(t *testing.T) {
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
			r := refuseViewport2334(t, other, round, 900, 600)
			requireViewport2334Status(t, r, viewport2334Notice, true)
			requireViewport2334Open(t, other, peer, r, round)
			source := peer.RetiredSource()

			viewport2334Click(t, driver, 0, 1, 1, 10)
			viewport2334Send(t, driver, 0, 3, 2, generated.BrowserInputFrame{Kind: "text", Text: strPtr("amber")})
			requireViewport2334Inputs(t, commands, []viewport2334Input{
				{kind: `"mousePressed"`, x: "10"}, {kind: `"mouseReleased"`, x: "10"}, {kind: "Input.insertText", text: `"amber"`},
			})

			// Finished receipts join the browser dispatch attempt, even for an
			// input the ownership lock drops. Absence at CDP is measured only then.
			viewport2334Click(t, other, round, 1, 1, 30)
			viewport2334Send(t, other, round, 3, 2, generated.BrowserInputFrame{Kind: "text", Text: strPtr("cobalt")})
			require.Empty(t, commands, "the second viewer's input reached the tab while the driver still held control")
			live := other.fixture.manager.Live()
			require.Equal(t, viewport2334Driver, live.Controller(viewport2334Panel))
			requireViewport2334Open(t, other, peer, r, round)

			if ending == "release" {
				frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release",
					InputEpoch: payloadInt(driver.inputEpoch), ControlEpoch: payloadInt(1)}
				released := viewport2334Control(t, driver, viewport2334Driver, frame.Type, frame)
				requireViewport2334Ack(t, driver, released, 1)
				require.Len(t, released.statuses, 1)
				require.Equal(t, "released", released.statuses[0].State)
			} else {
				f := driver.fixture
				f.handler.handleDetach(f.conn, f.state, viewport2334Driver, viewport2334Driver)
				f.handler.detachWebRTCViewer(f.state, viewport2334Driver)
				detached := readWCFrame(t, f.conn, 2*time.Second)
				require.Equal(t, "browser_status", detached.Type)
				require.Equal(t, "detached", detached.State)
			}
			require.Empty(t, live.Controller(viewport2334Panel), "the tab is still controlled after the driver left the wheel")
			require.True(t, source == peer.RetiredSource(), "the second viewer's input source was replaced")

			viewport2334Click(t, other, round, 4, 3, 30)
			want := []viewport2334Input{{kind: `"mousePressed"`, x: "30"}, {kind: `"mouseReleased"`, x: "30"}}
			if ending == "release" {
				viewport2334Send(t, other, round, 6, 4, generated.BrowserInputFrame{Kind: "text", Text: strPtr("indigo")})
				want = append(want, viewport2334Input{kind: "Input.insertText", text: `"indigo"`})
			}
			requireViewport2334Inputs(t, commands, want)
			require.Equal(t, viewport2334Other, live.Controller(viewport2334Panel))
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
	frame.ReliableSeq, frame.GestureBarrier = &seq, &barrier
	packet, err := webrtc.EncodeInputPacket(frame)
	require.NoError(t, err)
	require.NoError(t, c.reliable.Send(packet), "could not send %s in control round %d", frame.Kind, round)
	finished := gatewayInputReceiptForEpoch(8, c.inputEpoch, seq, false)
	binary.LittleEndian.PutUint64(finished[17:25], math.Float64bits(float64(round)))
	require.Equal(t, finished, c.next(t), "input %s did not finish in control round %d", frame.Kind, round)
}

func requireViewport2334Inputs(t *testing.T, commands <-chan viewport2334Input, want []viewport2334Input) {
	t.Helper()
	var got []viewport2334Input
	for len(commands) > 0 {
		got = append(got, <-commands)
	}
	require.Equal(t, want, got, "tab input in dispatch order")
}

func TestDriverViewportErrorKeepsNegativeInputAck2334(t *testing.T) {
	c := openViewport2334Client(t, nil)
	f := c.fixture
	require.True(t, f.manager.Live().TakeControl(viewport2334Panel, viewport2334Other))
	require.Equal(t, viewport2334Other, f.manager.Live().Controller(viewport2334Panel))
	// The frame is wire-valid, but the combined size exceeds the tab's physical-pixel limit.
	scale := 2.0
	frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: 4096, Height: 3072,
		DeviceScaleFactor: &scale, InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(1)}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	validation, unavailable := ValidateInboundFrameJSON("BrowserViewportFrame", raw)
	require.False(t, unavailable)
	require.Empty(t, validation, "must reach SetViewportContext rather than fail wire admission")
	r := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	requireViewport2334Status(t, r, "could not resize the browser viewport", true)
	requireViewport2334Denied(t, c, r)
}

func TestSecondViewerReleaseKeepsNegativeInputAck2334(t *testing.T) {
	c := openViewport2334Client(t, nil)
	addViewport2334Driver(t, c.fixture)
	frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release",
		InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(1)}
	r := viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
	requireViewport2334Status(t, r, "another viewer is driving — only they can release control", false)
	requireViewport2334Denied(t, c, r)
	require.Equal(t, viewport2334Driver, c.fixture.manager.Live().Controller(viewport2334Panel), "refused release changed ownership")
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

func TestRepeatedSecondViewerViewportRefusalSilencesNoticeNotInput2334(t *testing.T) {
	c := openViewport2334Client(t, nil)
	addViewport2334Driver(t, c.fixture)
	peer := viewport2334Peer(c)
	require.NotNil(t, peer)

	first := refuseViewport2334(t, c, 1, 900, 600)
	firstPeer, firstOpen := viewport2334Peer(c), c.reliable.ReadyState()
	firstSourceErr := peer.RetiredSource().Err()
	second := refuseViewport2334(t, c, 2, 920, 600)

	requireViewport2334Status(t, first, viewport2334Notice, true)
	require.Same(t, peer, firstPeer, "the first refusal replaced the peer")
	require.NoError(t, firstSourceErr, "the first refusal retired the input source")
	require.Equal(t, pion.DataChannelStateOpen, firstOpen, "the first refusal closed the data channel")
	requireViewport2334Ack(t, c, first, 1)
	require.Empty(t, second.statuses, "the identical refusal message should be suppressed")
	requireViewport2334Open(t, c, peer, second, 2)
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
	_, err := live.AttachContext(ctx, viewport2334Panel, viewport2334Driver, nil, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { live.Detach(viewport2334Panel, viewport2334Driver) })
	require.True(t, live.TakeControl(viewport2334Panel, viewport2334Driver))
	require.Equal(t, viewport2334Driver, live.Controller(viewport2334Panel))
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

func refuseViewport2334(t *testing.T, c *gatewayInputClient, epoch, width, height int) viewport2334Result {
	t.Helper()
	frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: width, Height: height,
		InputEpoch: payloadInt(c.inputEpoch), ControlEpoch: payloadInt(epoch)}
	return viewport2334Control(t, c, viewport2334Other, frame.Type, frame)
}

func viewport2334Control(t *testing.T, c *gatewayInputClient, viewer, typ string, frame any) viewport2334Result {
	t.Helper()
	f := c.fixture
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	f.handler.dispatchDedicatedControl(f.conn, f.state, viewer, viewer, raw, typ, f.cfg)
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
		require.True(t, ack.Ok, "the sizing refusal failed input control round %d", epoch)
	}
	require.Len(t, r.acks, 1)
	require.Empty(t, r.failed, "the sizing refusal announced an input failure")
}

func requireViewport2334Open(t *testing.T, c *gatewayInputClient, peer *webrtc.DedicatedInputPeer, r viewport2334Result, epoch int) {
	t.Helper()
	requireViewport2334Ack(t, c, r, epoch)
	require.Same(t, peer, viewport2334Peer(c), "the sizing refusal replaced the input peer")
	require.NoError(t, peer.RetiredSource().Err(), "the sizing refusal retired the input source")
	require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState(), "the sizing refusal closed the input channel")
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
