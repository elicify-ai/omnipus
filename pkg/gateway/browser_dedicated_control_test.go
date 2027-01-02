package gateway

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/stretchr/testify/require"
)

func TestDedicatedControlAcknowledgesOnlyActualSuccess(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	a := f.state.commandAttachment()
	for _, tc := range []struct {
		name, kind, raw string
		success         bool
	}{
		{"release", "control", `{"type":"browser_control","action":"release"}`, true},
		{"invalid-tab", "tab", `{"type":"browser_tab_action","action":"switch","tab_id":"closed-tab"}`, false},
		{"resize", "viewport", `{"type":"browser_viewport","width":640,"height":480}`, true},
		{"bad-navigation", "input", `{"type":"browser_input","kind":"navigate","url":"javascript:alert(1)"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runBrowserInputControl(a.ctx, func(ctx context.Context) {
				switch tc.kind {
				case "control":
					f.handler.handleControlContext(ctx, f.conn, f.state, a, "fixture-viewer", []byte(tc.raw))
				case "tab":
					f.handler.handleTabActionContext(ctx, f.conn, f.state, a, "fixture-viewer", []byte(tc.raw))
				case "viewport":
					f.handler.handleViewportContext(ctx, f.conn, f.state, a, "fixture-viewer", []byte(tc.raw))
				case "input":
					f.handler.handleInputContext(ctx, f.conn, f.state, a, "fixture-viewer",
						inputWithTestTab2334(t, tc.raw, activeInputTabID2334(t, f.manager, "panel")))
				}
			})
			if got != tc.success {
				t.Fatalf("control success=%v want=%v", got, tc.success)
			}
		})
	}
}

// A person picks a tab whose page has another size, while the page that films is
// reconnecting. Its next connection asks for the picture, so the choice succeeds and
// the person's input connection stays open.
func TestDedicatedTabActionDuringCaptureReconnectKeepsInput(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	f.manager.ClearCaptureSession(f.capture)
	var starts int32
	cs, err := browser.NewCaptureSessionWithDeps(nil, f.agentID, &wireIngestRelay{token: 60}, fakeEncoderStarter(&starts, nil), nil)
	require.NoError(t, err)
	t.Cleanup(cs.Stop)
	_, err = cs.BeginFrameTransition("verified-target", 800, 600, 1)
	require.NoError(t, err)
	_, err = f.manager.EnsureCaptureSessionForPanel("panel", func() (*browser.CaptureSession, error) { return cs, nil })
	require.NoError(t, err)
	_, connection, err := cs.BindIngestRecaptureContext(context.Background(),
		func(string, *string, int, int, int) error { return nil },
		func(context.Context, browser.CaptureFrameState, func() bool) error { return nil }, func() {})
	require.NoError(t, err)
	cs.UnbindIngest(connection)
	f.observeViewport(640, 480, 1)

	f.state.setDedicatedInput(true)
	ctx, cancel := context.WithCancel(f.original)
	peer := webrtc.NewDedicatedInputPeer(ctx, webrtc.Config{}, 1, 0,
		func(context.Context, generated.BrowserInputFrame) {}, func([]byte) error { return nil }, func(string) {})
	t.Cleanup(func() {
		cancel()
		f.state.setDedicatedInput(false)
		peer.Close()
		<-peer.Closed()
	})
	d := f.state.dedicatedInput()
	d.mu.Lock()
	d.epoch, d.offer, d.peer, d.cancel = 1, 1, peer, cancel
	d.mu.Unlock()

	tabs, _, err := f.manager.ListTabs("panel")
	require.NoError(t, err)
	require.NotEmpty(t, tabs)
	require.NotEmpty(t, tabs[0].ID, "the tab previously selected by index has a stable ID")
	raw, err := json.Marshal(generated.BrowserTabActionFrame{
		Type: "browser_tab_action", Action: "switch", TabId: strPtr(tabs[0].ID), InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1),
	})
	require.NoError(t, err)
	f.handler.dispatchDedicatedControl(f.conn, f.state, "fixture-viewer", raw, "browser_tab_action")
	f.handler.Wait()

	frame := cs.FrameState()
	require.Equal(t, []int{640, 480}, []int{frame.Width, frame.Height}, "premise: the page was measured again")
	var acks []generated.BrowserInputControlAckFrame
	for len(f.conn.sendCh) > 0 {
		envelope := <-f.conn.sendCh
		var ack generated.BrowserInputControlAckFrame
		require.NoError(t, json.Unmarshal(envelope.data, &ack))
		if ack.Type == "browser_input_control_ack" {
			acks = append(acks, ack)
		}
	}
	require.Len(t, acks, 1)
	require.True(t, acks[0].Ok, "the choice of the tab was refused")
	require.NoError(t, ctx.Err(), "the input connection was closed")
	require.NoError(t, peer.RetiredSource().Err(), "the input connection takes no input any more")
}
