package webrtc

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func goldenInputPacket(t *testing.T, name string) ([]byte, json.RawMessage) {
	t.Helper()
	var fixture struct {
		Packets []struct {
			Name    string          `json:"name"`
			Length  int             `json:"length"`
			Hex     string          `json:"hex"`
			Message json.RawMessage `json:"message"`
		} `json:"packets"`
	}
	raw, err := os.ReadFile("../../../../contracts/testdata/browser-input-v2-packets.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &fixture))
	for _, row := range fixture.Packets {
		if row.Name == name {
			packet, err := hex.DecodeString(row.Hex)
			require.NoError(t, err)
			require.Len(t, packet, row.Length)
			return packet, row.Message
		}
	}
	t.Fatalf("no golden packet named %q", name)
	return nil, nil
}

func TestInputBinaryRefusesPictureFields(t *testing.T) {
	golden, raw := goldenInputPacket(t, "mouse_down")
	for _, field := range []struct {
		name  string
		bit   uint
		value []byte
	}{
		{"capture_generation", 13, []byte{0, 0, 0, 0, 0, 0, 0xf0, 0x3f}},
		{"capture_id", 14, []byte{1, 0, 'a'}},
	} {
		t.Run(field.name, func(t *testing.T) {
			var want generated.BrowserInputFrame
			require.NoError(t, json.Unmarshal(raw, &want))
			got, err := DecodeInputPacket(golden)
			require.NoError(t, err, "valid v2 packet without the retired field")
			require.Equal(t, want, got)
			// Offset 47 is immediately before input_epoch in the shared fixture.
			bad := append(append([]byte(nil), golden[:47]...), field.value...)
			bad = append(bad, golden[47:]...)
			binary.LittleEndian.PutUint32(bad[5:9], binary.LittleEndian.Uint32(bad[5:9])|1<<field.bit)
			_, err = DecodeInputPacket(bad)
			require.ErrorIs(t, err, errInputBinary, "v2 must reject retired bit %d", field.bit)
		})
	}
}

func TestInputBinaryReadsOnlyExactVersionTwoPacket(t *testing.T) {
	golden, raw := goldenInputPacket(t, "mouse_down")
	var want generated.BrowserInputFrame
	require.NoError(t, json.Unmarshal(raw, &want))
	got, err := DecodeInputPacket(golden)
	require.NoError(t, err, "read the shared v2 fixture")
	require.Equal(t, want, got)
	encoded, err := EncodeInputPacket(want)
	require.NoError(t, err)
	require.Equal(t, golden, encoded)
	for size := 0; size < len(golden); size++ {
		_, decodeErr := DecodeInputPacket(golden[:size])
		require.ErrorIs(t, decodeErr, errInputBinary, "truncated at byte %d", size)
	}
	v1 := append([]byte(nil), golden...)
	v1[3] = 1
	_, err = DecodeInputPacket(v1)
	require.ErrorIs(t, err, errInputBinary, "obsolete version")
	_, err = DecodeInputPacket(append(append([]byte(nil), golden...), 0))
	require.ErrorIs(t, err, errInputBinary, "trailing byte")
}

// Both codecs use the same independently hand-written v2 packets, including
// the one-character and 64-character tab ID boundaries.
func TestInputBinaryMatchesSharedTabGoldens(t *testing.T) {
	for _, name := range []string{
		"mouse_move_tab", "mouse_down_tab", "mouse_up_tab", "wheel_tab",
		"key_down_tab", "key_up_tab", "text_tab",
	} {
		t.Run(name, func(t *testing.T) {
			packet, raw := goldenInputPacket(t, name)
			var want generated.BrowserInputFrame
			require.NoError(t, json.Unmarshal(raw, &want))
			require.NotEmpty(t, want.TabId, "the shared packet must name a tab")
			got, err := DecodeInputPacket(packet)
			require.NoError(t, err, "decode the documented v2 framing")
			require.Equal(t, want, got, "all fields, including the tab after the barrier")
			encoded, err := EncodeInputPacket(want)
			require.NoError(t, err, "encode the shared packet's fields")
			require.Equal(t, packet, encoded, "exact hand-written bytes")
		})
	}
}

type inputFeedbackConnection struct {
	ctx             context.Context
	peer            *DedicatedInputPeer
	reliable, hover *pion.DataChannel
	states          chan string
	replies         chan pion.DataChannelMessage
	opened          chan struct{}
	hoverOpened     chan struct{}
}

func openInputFeedbackConnection(t *testing.T, protocol string, sink func(context.Context, generated.BrowserInputFrame)) *inputFeedbackConnection {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	t.Cleanup(cancel)
	f := &inputFeedbackConnection{ctx: ctx, states: make(chan string, 8), replies: make(chan pion.DataChannelMessage, inputQueueCapacity+8), opened: make(chan struct{}), hoverOpened: make(chan struct{})}
	f.peer = NewDedicatedInputPeer(ctx, Config{}, 1, 0, sink, nil, func(reason string) { f.states <- reason })
	settings := pion.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	client, err := pion.NewAPI(pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	t.Cleanup(func() {
		f.peer.Close()
		select {
		case <-f.peer.Closed():
		case <-time.After(time.Second):
			t.Error("input peer teardown did not join")
		}
		if client != nil {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	require.NoError(t, err)
	f.reliable, err = client.CreateDataChannel("input-reliable", &pion.DataChannelInit{Protocol: &protocol})
	require.NoError(t, err)
	ordered, retries := false, uint16(0)
	f.hover, err = client.CreateDataChannel("input-hover", &pion.DataChannelInit{Protocol: &protocol, Ordered: &ordered, MaxRetransmits: &retries})
	require.NoError(t, err)
	f.reliable.OnOpen(func() { close(f.opened) })
	f.hover.OnOpen(func() { close(f.hoverOpened) })
	f.reliable.OnMessage(func(msg pion.DataChannelMessage) { f.replies <- msg })
	f.hover.OnMessage(func(msg pion.DataChannelMessage) { t.Error("server sent an input receipt on hover") })
	offer, err := client.CreateOffer(nil)
	require.NoError(t, err)
	gathered := pion.GatheringCompletePromise(client)
	require.NoError(t, client.SetLocalDescription(offer))
	select {
	case <-gathered:
	case <-ctx.Done():
		t.Fatal("local input offer did not gather")
	}
	answer, err := f.peer.Answer(ctx, client.LocalDescription().SDP)
	require.NoError(t, err)
	require.NoError(t, client.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))
	return f
}

func (f *inputFeedbackConnection) state(t *testing.T) string {
	t.Helper()
	select {
	case state := <-f.states:
		if state == "ready" {
			select {
			case <-f.opened:
			case <-f.ctx.Done():
				t.Fatal("server announced ready before the client channel opened")
			}
		}
		return state
	case <-f.ctx.Done():
		t.Fatal("server did not send input state")
		return ""
	}
}

func (f *inputFeedbackConnection) send(t *testing.T, frame generated.BrowserInputFrame) {
	t.Helper()
	packet, err := EncodeInputPacket(frame)
	require.NoError(t, err)
	require.NoError(t, f.reliable.Send(packet))
}

// Expected bytes are determined by the packet layout and the scenario's known
// identities, without using the encoder under test.
func feedbackPacket(kind byte, control, seq int, lost bool) []byte {
	packet := []byte{'O', 'B', 'I', 2, kind, 0, 0x80, 0x11, 0}
	if kind == 9 {
		packet[7] = 0x61
	}
	for _, n := range []int{1, control, seq} {
		packet = binary.LittleEndian.AppendUint64(packet, math.Float64bits(float64(n)))
	}
	if kind == 9 {
		if lost {
			return append(packet, 1)
		}
		return append(packet, 0)
	}
	return packet
}

func (f *inputFeedbackConnection) next(t *testing.T, want []byte) {
	t.Helper()
	select {
	case msg := <-f.replies:
		require.False(t, msg.IsString, "input receipt must be binary")
		require.Equal(t, want, msg.Data, "next input receipt must name the exact epoch and sequence")
	case state := <-f.states:
		t.Fatalf("input state %q replaced the ordered receipt %x", state, want)
	case <-f.ctx.Done():
		t.Fatalf("missing ordered input receipt %x; channel state %s", want, f.reliable.ReadyState())
	}
}

func (f *inputFeedbackConnection) advance(t *testing.T, epoch int) {
	t.Helper()
	_, done, err := f.peer.PauseControl(epoch)
	require.NoError(t, err)
	select {
	case <-done:
	case <-f.ctx.Done():
		t.Fatal("control did not retire")
	}
	require.NoError(t, f.peer.ResumeControl(epoch))
}

func TestDedicatedInputOldProtocolRequestsReload(t *testing.T) {
	f := openInputFeedbackConnection(t, "omnipus.input.v1", func(context.Context, generated.BrowserInputFrame) { t.Error("v1 input reached browser") })
	require.Equal(t, "The live browser was updated. Reload the page to use it again.", f.state(t))
}

func TestDedicatedInputFinishedContinuesThroughRefusedPointer(t *testing.T) {
	seen := make(chan generated.BrowserInputFrame, 3)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(_ context.Context, frame generated.BrowserInputFrame) { seen <- frame })
	require.Equal(t, "ready", f.state(t))
	first := progressText(0, 1)
	bad := releaseBudgetFrame("mouse_down", 2, 1)
	bad.Type, bad.CaptureWidth = "browser_input", nil
	good := releaseBudgetFrame("mouse_down", 3, 2)
	good.Type = "browser_input"
	f.send(t, first)
	f.send(t, bad)
	f.send(t, good)
	for _, want := range []generated.BrowserInputFrame{first, good} {
		select {
		case frame := <-seen:
			require.Equal(t, want.Kind, frame.Kind)
			require.Equal(t, *want.ReliableSeq, *frame.ReliableSeq, "only the valid inputs reach the browser")
		case <-f.ctx.Done():
			t.Fatal("valid successor never reached the browser")
		}
	}
	last := 0
	for last < 3 {
		select {
		case msg := <-f.replies:
			require.False(t, msg.IsString)
			require.Len(t, msg.Data, 33)
			seq := int(math.Float64frombits(binary.LittleEndian.Uint64(msg.Data[25:])))
			require.Greater(t, seq, last, "finished cursor must advance without duplicate endings")
			require.LessOrEqual(t, seq, 3)
			require.Equal(t, feedbackPacket(8, 0, seq, false), msg.Data)
			last = seq
		case state := <-f.states:
			t.Fatalf("single pointer refusal failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatalf("finished cursor ended at %d, want 3", last)
		}
	}
	require.Empty(t, seen)
	require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
}

func TestDedicatedInputFinishesRunningThenDropsWaiting(t *testing.T) {
	for _, waiting := range []int{0, 2} {
		name := "running only"
		if waiting > 0 {
			name = "running and waiting"
		}
		t.Run(name, func(t *testing.T) {
			seen := make(chan int, 5)
			f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
				seq := *frame.ReliableSeq
				seen <- seq
				if seq == 1 {
					<-ctx.Done()
				}
			})
			require.Equal(t, "ready", f.state(t))
			f.peer.SetActiveDispatchBudget(3 * time.Second)
			f.send(t, progressText(0, 1))
			select {
			case seq := <-seen:
				require.Equal(t, 1, seq)
			case <-f.ctx.Done():
				t.Fatal("first input never started")
			}
			for seq := 2; seq <= waiting+1; seq++ {
				f.send(t, progressText(0, seq))
			}
			f.next(t, feedbackPacket(8, 0, 1, false))
			f.next(t, feedbackPacket(9, 0, waiting+1, waiting > 0))
			f.send(t, progressText(0, waiting+2))
			f.next(t, feedbackPacket(8, 0, waiting+2, false))
			require.Equal(t, waiting+2, <-seen, "unstarted input must not run or replay")
			require.Empty(t, seen)
			require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
		})
	}
}

func TestDedicatedInputDropsAtCapacityPlusOneWithoutClosing(t *testing.T) {
	seen := make(chan int, inputQueueCapacity+3)
	finish := make(chan struct{}, 1)
	defer close(finish)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		seq := *frame.ReliableSeq
		seen <- seq
		if seq == 1 {
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
	})
	require.Equal(t, "ready", f.state(t))
	f.send(t, progressText(0, 1))
	select {
	case seq := <-seen:
		require.Equal(t, 1, seq)
	case <-f.ctx.Done():
		t.Fatal("first input never started")
	}
	overflow := 1 + inputQueueCapacity + 1
	for seq := 2; seq <= overflow; seq++ {
		f.send(t, progressText(0, seq))
	}
	f.send(t, progressText(0, overflow+1))
	// Use the queue only to synchronize with receipt of the last ordered
	// packet. The timing and content of feedback are checked on the wire.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		f.peer.queue.mu.Lock()
		admitted := f.peer.queue.reliable == overflow+1
		f.peer.queue.mu.Unlock()
		if admitted {
			break
		}
		select {
		case state := <-f.states:
			t.Fatalf("queue overflow failed the connection: %q", state)
		case msg := <-f.replies:
			t.Fatalf("reported work settled while input 1 was running: %x", msg.Data)
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal("the input after the drop did not reach admission")
		}
	}
	require.Empty(t, f.replies, "no receipt may overtake the still-running input")
	require.Empty(t, seen, "the input arriving after the drop must wait for input 1")
	finish <- struct{}{}
	f.next(t, feedbackPacket(8, 0, 1, false))
	f.next(t, feedbackPacket(9, 0, overflow, true))
	f.next(t, feedbackPacket(8, 0, overflow+1, false))
	select {
	case seq := <-seen:
		require.Equal(t, overflow+1, seq)
	case <-f.ctx.Done():
		t.Fatal("same connection did not dispatch the next input")
	}
	require.Empty(t, seen)
	require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
}

func TestDedicatedInputDropsUnmatchedFutureAndLateOldControl(t *testing.T) {
	for _, tc := range []struct {
		name            string
		current, packet int
	}{
		{name: "command never arrives", current: 0, packet: 7},
		{name: "old input after command", current: 1, packet: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan [2]int, 4)
			f := openInputFeedbackConnection(t, InputBinaryProtocol, func(_ context.Context, frame generated.BrowserInputFrame) {
				seen <- [2]int{*frame.ControlEpoch, *frame.ReliableSeq}
			})
			require.Equal(t, "ready", f.state(t))
			if tc.current != 0 {
				f.advance(t, tc.current)
			}
			f.send(t, progressText(tc.packet, 1))
			f.next(t, feedbackPacket(9, tc.packet, 1, true))
			require.Empty(t, seen, "wrong epoch must not reach Chrome")
			f.send(t, progressText(tc.current, 1))
			f.next(t, feedbackPacket(8, tc.current, 1, false))
			require.Equal(t, [2]int{tc.current, 1}, <-seen)
			require.Empty(t, seen)
		})
	}
}
