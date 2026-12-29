package webrtc

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

// A stalled key and waiting release retire their source, not its native peer.
// This sink observes key dispatch, not Chrome's separate held-key cleanup.
func TestDedicatedInputPeerExpiryRecoversOnSameNativeChannels(t *testing.T) {
	type delivery struct {
		frame  generated.BrowserInputFrame
		source context.Context
	}
	seen := make(chan delivery, 5)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		seen <- delivery{frame, ctx}
		if *frame.ReliableSeq == 1 {
			<-ctx.Done()
		}
	})
	require.Equal(t, "ready", f.state(t))
	f.peer.SetActiveDispatchBudget(3 * time.Second)
	nativePeer := f.peer.pc
	next := func(want generated.BrowserInputFrame) context.Context {
		t.Helper()
		select {
		case got := <-seen:
			require.Equal(t, want, got.frame)
			return got.source
		case <-f.ctx.Done():
			t.Fatal("expected key command did not run")
			return nil
		}
	}
	key := func(kind string, seq int) generated.BrowserInputFrame {
		frame := releaseBudgetFrame(kind, seq, seq)
		frame.Type = "browser_input"
		frame.TabId = "t1"
		return frame
	}
	first := key("key_down", 1)
	f.send(t, first)
	retired := next(first)
	f.send(t, key("key_up", 2))
	f.next(t, feedbackPacket(8, 0, 1, false))
	f.next(t, feedbackPacket(9, 0, 2, true))
	require.Error(t, retired.Err(), "expired dispatch retained its old source")
	fresh := key("key_down", 3)
	f.send(t, fresh)
	newSource := next(fresh)
	require.NotSame(t, retired, newSource)
	f.next(t, feedbackPacket(8, 0, 3, false))
	up := key("key_up", 4)
	f.send(t, up)
	next(up)
	f.next(t, feedbackPacket(8, 0, 4, false))
	require.Same(t, nativePeer, f.peer.pc)
	require.Equal(t, pion.PeerConnectionStateConnected, nativePeer.ConnectionState())
	require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
	require.Equal(t, pion.DataChannelStateOpen, f.hover.ReadyState())
	require.Empty(t, seen, "old or duplicate key command replayed")
	require.Empty(t, f.states)
}
