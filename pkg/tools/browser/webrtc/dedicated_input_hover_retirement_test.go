package webrtc

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestLateHoverStaysSilentAfterControl(t *testing.T) {
	seen := make(chan generated.BrowserInputFrame, 3)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(_ context.Context, frame generated.BrowserInputFrame) { seen <- frame })
	require.Equal(t, "ready", f.state(t))
	select {
	case <-f.hoverOpened:
	case <-f.ctx.Done():
		t.Fatal("hover channel did not open")
	}
	f.advance(t, 1)
	movement := func(epoch, seq int) generated.BrowserInputFrame {
		frame := releaseBudgetFrame("mouse_move", seq, 0)
		frame.Type, frame.Button, frame.ReliableSeq = "browser_input", nil, nil
		frame.ControlEpoch, frame.HoverSeq = &epoch, &seq
		frame.TabId = "t1"
		return frame
	}
	send := func(frame generated.BrowserInputFrame) {
		packet, err := EncodeInputPacket(frame)
		require.NoError(t, err)
		require.NoError(t, f.hover.Send(packet))
	}
	before := f.peer.inbound.Load()
	send(movement(0, 1))
	// The unordered channel may lose a packet. Establish that this one reached
	// the server before checking silence and a positive current-round movement.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for f.peer.inbound.Load() == before {
		select {
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal("late movement did not reach the server")
		}
	}
	want := movement(1, 1)
	send(want)
	select {
	case got := <-seen:
		require.Equal(t, want, got, "only the current movement may reach the browser")
	case state := <-f.states:
		t.Fatalf("late hover failed the peer: %q", state)
	case <-f.ctx.Done():
		t.Fatal("current hover did not reach the browser")
	}
	require.Empty(t, seen)
	require.Empty(t, f.replies, "a late unbuttoned movement must not get a drop report")
	require.Empty(t, f.states)
	require.Equal(t, pion.DataChannelStateOpen, f.hover.ReadyState())
	require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
}
