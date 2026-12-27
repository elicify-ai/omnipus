package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOldBrowserInputProtocolPublishesScopedReloadState(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	ctx, cancel := context.WithTimeout(f.original, 5*time.Second)
	defer cancel()
	settings := pion.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	client, err := pion.NewAPI(pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	protocol := "omnipus.input.v1"
	_, err = client.CreateDataChannel("input-reliable", &pion.DataChannelInit{Protocol: &protocol})
	require.NoError(t, err)
	ordered, retries := false, uint16(0)
	_, err = client.CreateDataChannel("input-hover", &pion.DataChannelInit{Protocol: &protocol, Ordered: &ordered, MaxRetransmits: &retries})
	require.NoError(t, err)
	offer, err := client.CreateOffer(nil)
	require.NoError(t, err)
	gathered := pion.GatheringCompletePromise(client)
	require.NoError(t, client.SetLocalDescription(offer))
	select {
	case <-gathered:
	case <-ctx.Done():
		t.Fatal("old client offer did not gather")
	}
	const inputEpoch, offerID = 5, 6
	raw, err := json.Marshal(generated.BrowserInputOfferFrame{Type: "browser_input_offer", SessionId: "chat", AgentId: f.agentID, OfferId: offerID, InputEpoch: inputEpoch, ControlEpoch: 0, Sdp: client.LocalDescription().SDP})
	require.NoError(t, err)
	f.handler.dispatchDedicatedInputOffer(f.conn, f.state, "fixture-viewer", raw, f.cfg)
	select {
	case out := <-f.conn.sendCh:
		require.True(t, f.conn.canSendFrame(out))
		var answer generated.BrowserInputAnswerFrame
		require.NoError(t, json.Unmarshal(out.data, &answer))
		require.Equal(t, "browser_input_answer", answer.Type, "%s", out.data)
		require.NoError(t, client.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}))
	case <-ctx.Done():
		t.Fatal("old client offer did not receive an answer")
	}
	select {
	case out := <-f.conn.sendCh:
		require.True(t, f.conn.canSendFrame(out))
		var got generated.BrowserInputStateFrame
		require.NoError(t, json.Unmarshal(out.data, &got))
		reload := "The live browser was updated. Reload the page to use it again."
		want := generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: "chat", OfferId: offerID, InputEpoch: inputEpoch, ControlEpoch: 0, State: "failed", Reason: &reload}
		assert.Equal(t, want, got, "the failure must tell the old page to reload")
	case <-ctx.Done():
		t.Fatal("old protocol failed silently: no scoped reload state")
	}

	f.handler.dispatchDedicatedControl(f.conn, f.state, "fixture-viewer", "user",
		[]byte(`{"type":"browser_control","action":"release","input_epoch":5,"control_epoch":1}`), "browser_control", f.cfg)
	for {
		select {
		case out := <-f.conn.sendCh:
			if !f.conn.canSendFrame(out) {
				continue
			}
			var header struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(out.data, &header))
			switch header.Type {
			case "browser_input_state":
				t.Errorf("ordinary control replaced the reload message: %s", out.data)
			case "browser_input_control_ack":
				var ack generated.BrowserInputControlAckFrame
				require.NoError(t, json.Unmarshal(out.data, &ack))
				require.True(t, ack.Ok)
				require.Nil(t, ack.Reason)
				require.Equal(t, "chat", ack.SessionId)
				require.Equal(t, inputEpoch, ack.InputEpoch)
				require.Equal(t, 1, ack.ControlEpoch)
				return
			}
		case <-ctx.Done():
			t.Fatal("old page's next control was not acknowledged")
		}
	}
}
