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

type gatewayInputClient struct {
	ctx        context.Context
	fixture    handlerContextFixture
	inputEpoch int
	reliable   *pion.DataChannel
	feedback   chan pion.DataChannelMessage
}

func openGatewayInputClient(t *testing.T, hook fixtureCDPInputHook) *gatewayInputClient {
	t.Helper()
	url, observe, discovered, queried, _ := newViewportCDPEndpointWithInput(t, false, nil, hook)
	f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	return offerGatewayInputClient(t, f, 1, 1)
}

func newGatewayInputOfferPeer(t *testing.T, ctx context.Context) (*pion.PeerConnection, *pion.DataChannel, <-chan struct{}, chan pion.DataChannelMessage) {
	t.Helper()
	settings := pion.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	pc, err := pion.NewAPI(pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = pc.Close() })
	protocol := webrtc.InputBinaryProtocol
	reliable, err := pc.CreateDataChannel("input-reliable", &pion.DataChannelInit{Protocol: &protocol})
	require.NoError(t, err)
	ordered, retries := false, uint16(0)
	_, err = pc.CreateDataChannel("input-hover", &pion.DataChannelInit{Protocol: &protocol, Ordered: &ordered, MaxRetransmits: &retries})
	require.NoError(t, err)
	opened := make(chan struct{})
	reliable.OnOpen(func() { close(opened) })
	feedback := make(chan pion.DataChannelMessage, 128)
	reliable.OnMessage(func(msg pion.DataChannelMessage) { feedback <- msg })
	offer, err := pc.CreateOffer(nil)
	require.NoError(t, err)
	gathered := pion.GatheringCompletePromise(pc)
	require.NoError(t, pc.SetLocalDescription(offer))
	select {
	case <-gathered:
	case <-ctx.Done():
		t.Fatal("local input offer did not gather")
	}
	return pc, reliable, opened, feedback
}

func offerGatewayInputClient(t *testing.T, f handlerContextFixture, inputEpoch, offerID int, beforeAnswer ...generated.BrowserStatusFrame) *gatewayInputClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.original, 8*time.Second)
	t.Cleanup(cancel)
	pc, reliable, opened, feedback := newGatewayInputOfferPeer(t, ctx)
	raw, err := json.Marshal(generated.BrowserInputOfferFrame{Type: "browser_input_offer", SessionId: "chat", AgentId: f.agentID, OfferId: offerID, InputEpoch: inputEpoch, ControlEpoch: 0, Sdp: pc.LocalDescription().SDP})
	require.NoError(t, err)
	f.handler.dispatchDedicatedInputOffer(f.conn, f.state, "fixture-viewer", raw, f.cfg)
	for _, want := range beforeAnswer {
		select {
		case out := <-f.conn.sendCh:
			require.True(t, f.conn.canSendFrame(out))
			var notice generated.BrowserStatusFrame
			require.NoError(t, json.Unmarshal(out.data, &notice))
			require.Equal(t, want.Type, notice.Type, "missing the expected input notice before the answer")
			require.Equal(t, want, notice, "input notice before the answer")
		case <-ctx.Done():
			t.Fatal("no input notice arrived before the answer")
		}
	}
	select {
	case out := <-f.conn.sendCh:
		require.True(t, f.conn.canSendFrame(out))
		var answer generated.BrowserInputAnswerFrame
		require.NoError(t, json.Unmarshal(out.data, &answer))
		require.Equal(t, "browser_input_answer", answer.Type, "unexpected frame before the input answer: %s", out.data)
		require.Equal(t, "chat", answer.SessionId)
		require.Equal(t, inputEpoch, answer.InputEpoch)
		require.Equal(t, offerID, answer.OfferId)
		require.Zero(t, answer.ControlEpoch)
		require.NoError(t, pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}))
	case <-ctx.Done():
		t.Fatal("gateway did not answer the input offer")
	}
	select {
	case out := <-f.conn.sendCh:
		require.True(t, f.conn.canSendFrame(out))
		var state generated.BrowserInputStateFrame
		require.NoError(t, json.Unmarshal(out.data, &state))
		require.Equal(t, generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: "chat", State: "ready", OfferId: offerID, InputEpoch: inputEpoch}, state)
	case <-ctx.Done():
		t.Fatal("gateway did not announce the input connection ready")
	}
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("input channel did not open")
	}
	return &gatewayInputClient{ctx: ctx, fixture: f, inputEpoch: inputEpoch, reliable: reliable, feedback: feedback}
}

func (c *gatewayInputClient) send(t *testing.T, seq, barrier int, raw string) {
	t.Helper()
	var frame generated.BrowserInputFrame
	require.NoError(t, json.Unmarshal([]byte(raw), &frame))
	if frame.TabId == "" {
		attachment := c.fixture.state.commandAttachment()
		require.NotNil(t, attachment.mgr, "the input fixture must have an attached browser")
		frame.TabId = activeInputTabID2334(t, attachment.mgr, attachment.panelSessionID)
	}
	frame.Type, frame.InputEpoch, frame.ControlEpoch = "browser_input", payloadInt(c.inputEpoch), payloadInt(0)
	frame.ReliableSeq, frame.GestureBarrier = &seq, &barrier
	packet, err := webrtc.EncodeInputPacket(frame)
	require.NoError(t, err)
	require.NoError(t, c.reliable.Send(packet))
}

func gatewayInputReceipt(kind byte, seq int, lost bool) []byte {
	return gatewayInputReceiptForEpoch(kind, 1, seq, lost)
}

func gatewayInputReceiptForEpoch(kind byte, inputEpoch, seq int, lost bool) []byte {
	bytes := []byte{'O', 'B', 'I', 2, kind, 0, 0x80, 0x11, 0}
	if kind == 9 {
		bytes[7] = 0x61
	}
	for _, n := range []int{inputEpoch, 0, seq} {
		bytes = binary.LittleEndian.AppendUint64(bytes, math.Float64bits(float64(n)))
	}
	if kind == 9 {
		if lost {
			return append(bytes, 1)
		}
		return append(bytes, 0)
	}
	return bytes
}

func (c *gatewayInputClient) next(t *testing.T) []byte {
	t.Helper()
	for {
		select {
		case msg := <-c.feedback:
			require.False(t, msg.IsString, "input feedback must be binary")
			return msg.Data
		case out := <-c.fixture.conn.sendCh:
			if !c.fixture.conn.canSendFrame(out) {
				continue
			}
			var header struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(out.data, &header))
			if header.Type == "browser_input_state" {
				t.Fatalf("input ended with a connection state instead of feedback: %s", out.data)
			}
		case <-c.ctx.Done():
			t.Fatal("no ordered feedback on the current gateway input connection")
			return nil
		}
	}
}
