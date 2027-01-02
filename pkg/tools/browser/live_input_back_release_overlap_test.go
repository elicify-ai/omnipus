package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

func TestLiveInputBackWaitsForDroppedSourceRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	const (
		viewer = "viewer"
		tabID  = "t1"
	)
	var commands orderLog
	stalled, releaseEntered, answerRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var answerOnce sync.Once
	finishRelease := func() { answerOnce.Do(func() { close(answerRelease) }) }
	defer finishRelease()
	executor := backReleaseChrome(&commands, stalled, releaseEntered, answerRelease)
	lv := newNavigateTestLiveView(t, func(commandCtx context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if err := action.Do(commandCtx, executor); err != nil {
				return err
			}
		}
		return nil
	})
	lv.mgr.cfg.TakeControlEnabled = true
	lv.viewers[viewer] = struct{}{}
	lv.cssViewportW, lv.cssViewportH = 800, 600
	lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "input-fixture-target", id: tabID}}}
	reg := &LiveViewRegistry{mgr: lv.mgr, views: map[string]*LiveView{lv.sessionID: lv}}

	results := make(chan backReleaseDispatchResult, 5)
	states := make(chan string, 8)
	reliable, feedback := openBackReleaseInputChannel(t, ctx, reg, lv.sessionID, viewer, results, states)
	require.Equal(t, "ready", awaitBackReleaseTest(t, ctx, states, "server input channels ready"))

	send := func(seq, barrier int, frame generated.BrowserInputFrame) {
		inputEpoch, controlEpoch := 1, 0
		frame.Type, frame.InputEpoch, frame.ControlEpoch = "browser_input", &inputEpoch, &controlEpoch
		frame.ReliableSeq, frame.GestureBarrier, frame.TabId = &seq, &barrier, tabID
		packet, err := webrtc.EncodeInputPacket(frame)
		require.NoError(t, err)
		require.NoError(t, reliable.Send(packet))
	}
	mouse := func(kind string, x float64) generated.BrowserInputFrame {
		button, y, width, height := "left", 40.0, 800.0, 600.0
		return generated.BrowserInputFrame{Kind: kind, Button: &button, X: &x, Y: &y, CaptureWidth: &width, CaptureHeight: &height}
	}
	send(1, 1, mouse("mouse_down", 40))
	first := awaitBackReleaseTest(t, ctx, results, "old press dispatch")
	require.Equal(t, 1, first.seq)
	require.NoError(t, first.err)
	stallText, waitingText := "stall", "not replayed"
	send(2, 1, generated.BrowserInputFrame{Kind: "text", Text: &stallText})
	awaitBackReleaseTest(t, ctx, stalled, "input holding the queue")
	send(3, 1, generated.BrowserInputFrame{Kind: "text", Text: &waitingText})
	cutOff := awaitBackReleaseTest(t, ctx, results, "stalled input cutoff")
	require.Equal(t, 2, cutOff.seq)
	require.True(t, first.source == cutOff.source, "both old inputs must share the source that held the button")
	require.True(t, errors.Is(cutOff.err, context.Canceled) || errors.Is(cutOff.err, context.DeadlineExceeded), "the stalled input must be cut off, got %v", cutOff.err)
	awaitBackReleaseTest(t, ctx, releaseEntered, "old mouse release at Chrome")
	require.ErrorIs(t, first.source.Err(), context.Canceled)

	backEntered, backDone := make(chan struct{}), make(chan error, 1)
	go func() {
		backDone <- reg.InputContext(ctx, lv.sessionID, viewer, LiveInput{
			Kind: "navigate_back", TabID: tabID,
			Timing: &LiveInputTimingObserver{Observe: func(stage string) {
				if stage == "tab_gate_wait" {
					close(backEntered)
				}
			}},
		})
	}()
	awaitBackReleaseTest(t, ctx, backEntered, "Back entering the live command path")
	want := []string{"mousePressed:left@40,40", "text:stall", "mouseReleased:left@40,40"}
	require.Equal(t, want, commands.snapshot(), "Back must enter while the old mouse-up is unanswered")
	select {
	case err := <-backDone:
		t.Fatalf("Back completed before the old mouse-up was answered: %v", err)
	default:
	}
	finishRelease()
	require.NoError(t, awaitBackReleaseTest(t, ctx, backDone, "Back completion"))
	require.Equal(t, append(want, "old release answered", "read history", "Back:17"), commands.snapshot(), "one completed old release must precede exactly one Back")

	// The ordered channel reports both finished inputs, then the dropped input.
	// These are the v2 bytes for epoch 1, control 0, sequences 1, 2 and 3.
	for _, receiptHex := range []string{
		"4f4249020800801100000000000000f03f0000000000000000000000000000f03f",
		"4f4249020800801100000000000000f03f00000000000000000000000000000040",
		"4f4249020900806100000000000000f03f0000000000000000000000000000084001",
	} {
		msg := awaitBackReleaseTest(t, ctx, feedback, "settlement of old inputs")
		require.False(t, msg.IsString)
		require.Equal(t, receiptHex, fmt.Sprintf("%x", msg.Data))
	}

	send(4, 2, mouse("mouse_down", 80))
	send(5, 3, mouse("mouse_up", 80))
	press := awaitBackReleaseTest(t, ctx, results, "fresh press dispatch")
	release := awaitBackReleaseTest(t, ctx, results, "fresh release dispatch")
	require.Equal(t, 4, press.seq)
	require.Equal(t, 5, release.seq)
	require.NoError(t, press.err)
	require.NoError(t, release.err)
	require.False(t, first.source == press.source, "click must use a replacement input source")
	require.True(t, press.source == release.source, "both halves of the click must share one source")
	require.NoError(t, press.source.Err())
	require.Equal(t, append(want, "old release answered", "read history", "Back:17", "mousePressed:left@80,40", "mouseReleased:left@80,40"), commands.snapshot())
	require.Empty(t, states, "the connection must not fail")
}

func backReleaseChrome(commands *orderLog, stalled, releaseEntered chan<- struct{}, answerRelease <-chan struct{}) liveInputExecutor {
	var signalStall, signalRelease sync.Once
	return func(ctx context.Context, method string, params, result any) error {
		switch method {
		case "Input.dispatchMouseEvent":
			mouse := fixtureValue[input.DispatchMouseEventParams](params)
			commands.add(fmt.Sprintf("%s:%s@%g,%g", mouse.Type, mouse.Button, mouse.X, mouse.Y))
			if mouse.Type == input.DispatchMouseEventTypeMouseReleased && mouse.X == 40 {
				signalRelease.Do(func() { close(releaseEntered) })
				select {
				case <-answerRelease:
					commands.add("old release answered")
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		case "Input.insertText":
			text := fixtureValue[input.InsertTextParams](params).Text
			commands.add("text:" + text)
			if text == "stall" {
				signalStall.Do(func() { close(stalled) })
				<-ctx.Done()
				return ctx.Err()
			}
		case "Page.getNavigationHistory":
			commands.add("read history")
			history := fixtureValue[*page.GetNavigationHistoryResult](result)
			history.CurrentIndex = 1
			history.Entries = []*page.NavigationEntry{{ID: 17}, {ID: 23}}
		case "Page.navigateToHistoryEntry":
			commands.add(fmt.Sprintf("Back:%d", fixtureValue[page.NavigateToHistoryEntryParams](params).EntryID))
		default:
			commands.add("unexpected:" + method)
			return fmt.Errorf("unexpected Chrome command %q", method)
		}
		return nil
	}
}

func awaitBackReleaseTest[T any](t *testing.T, ctx context.Context, ch <-chan T, stage string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-ctx.Done():
		t.Fatalf("%s did not occur: %v", stage, ctx.Err())
		var zero T
		return zero
	}
}

type backReleaseDispatchResult struct {
	seq    int
	source context.Context
	err    error
}

func openBackReleaseInputChannel(t *testing.T, ctx context.Context, reg *LiveViewRegistry, sessionID, viewer string, results chan<- backReleaseDispatchResult, states chan<- string) (*pion.DataChannel, <-chan pion.DataChannelMessage) {
	t.Helper()
	// Use the original admitted source for both dispatch and registry cleanup,
	// just as the live gateway does. Only the Chrome endpoint is faked.
	peer := webrtc.NewDedicatedInputPeer(ctx, webrtc.Config{}, 1, 0, func(source context.Context, frame generated.BrowserInputFrame) {
		in := LiveInput{Kind: frame.Kind, TabID: frame.TabId, SourceContext: source}
		if frame.X != nil && frame.Y != nil {
			in.HasXY, in.X, in.Y = true, *frame.X, *frame.Y
			in.CaptureWidth, in.CaptureHeight, in.Button = *frame.CaptureWidth, *frame.CaptureHeight, *frame.Button
		}
		if frame.Text != nil {
			in.Text = *frame.Text
		}
		err := reg.InputContext(source, sessionID, viewer, in)
		results <- backReleaseDispatchResult{seq: *frame.ReliableSeq, source: source, err: err}
	}, nil, func(state string) { states <- state })
	peer.SetActiveDispatchBudget(InteractiveInputDispatchBudget)
	peer.SetHeldRelease(func(release, retired context.Context) error {
		return reg.ReleaseInputSourceContext(release, sessionID, retired)
	})

	settings := pion.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	client, err := pion.NewAPI(pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	t.Cleanup(func() {
		peer.Close()
		if client != nil {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		awaitBackReleaseTest(t, ctx, peer.Closed(), "native peer teardown")
	})
	require.NoError(t, err)
	protocol := webrtc.InputBinaryProtocol
	reliable, err := client.CreateDataChannel("input-reliable", &pion.DataChannelInit{Protocol: &protocol})
	require.NoError(t, err)
	ordered, retries := false, uint16(0)
	_, err = client.CreateDataChannel("input-hover", &pion.DataChannelInit{Protocol: &protocol, Ordered: &ordered, MaxRetransmits: &retries})
	require.NoError(t, err)
	opened := make(chan struct{})
	feedback := make(chan pion.DataChannelMessage, 8)
	reliable.OnOpen(func() { close(opened) })
	reliable.OnMessage(func(msg pion.DataChannelMessage) { feedback <- msg })
	offer, err := client.CreateOffer(nil)
	require.NoError(t, err)
	gathered := pion.GatheringCompletePromise(client)
	require.NoError(t, client.SetLocalDescription(offer))
	awaitBackReleaseTest(t, ctx, gathered, "local input offer")
	answer, err := peer.Answer(ctx, client.LocalDescription().SDP)
	require.NoError(t, err)
	require.NoError(t, client.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))
	awaitBackReleaseTest(t, ctx, opened, "ordered input channel")
	return reliable, feedback
}
