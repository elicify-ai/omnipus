package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/stretchr/testify/require"
)

// tabAfterSize is a panel whose size command and new-tab command come close together.
type tabAfterSize struct {
	client *gatewayInputClient
	hold   *cdpAnswerHold
	log    *lockedLog
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) count(text string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Count(l.buf.Bytes(), []byte(text))
}

const noNewPicture = "no new picture after a tab command"

// openTabAfterSize starts with a window of 800x600. takesSize says whether the window
// follows a size command. The answers of the named methods wait for hold.Release.
func openTabAfterSize(t *testing.T, takesSize bool, holdMethods ...string) *tabAfterSize {
	t.Helper()
	var mu sync.Mutex
	targets := 0
	target := func() string {
		mu.Lock()
		defer mu.Unlock()
		targets++
		if targets == 1 {
			return "verified-target"
		}
		return fmt.Sprintf("fixture-target-%d", targets)
	}
	var follow []func(int, int, float64)
	if takesSize {
		follow = append(follow, func(int, int, float64) {})
	}
	url, observe, discovered, queried, hold := newViewportCDPEndpointWithTarget(t, false, holdMethods, nil, target, follow...)
	f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { hold.Release(); f.state.setDedicatedInput(false) })
	b := &tabAfterSize{client: offerGatewayInputClient(t, f, 1, 1), hold: hold, log: &lockedLog{}}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(b.log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return b
}

// size sends the first size command without waiting for its end.
func (b *tabAfterSize) size(t *testing.T, width, height int) {
	t.Helper()
	raw, err := json.Marshal(generated.BrowserViewportFrame{Type: "browser_viewport", Width: width, Height: height, InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1)})
	require.NoError(t, err)
	f := b.client.fixture
	f.handler.dispatchDedicatedControl(f.conn, f.state, viewport2334Other, raw, "browser_viewport")
}

func (b *tabAfterSize) openTab(t *testing.T, round int) viewport2334Result {
	t.Helper()
	return viewport2334Control(t, b.client, viewport2334Other, "browser_tab_action",
		generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "open", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(round)})
}

// requireTabOpenAndClickArrives checks what the person gets: no refusal, the same input
// connection, the new tab in front, and the next click in it.
func (b *tabAfterSize) requireTabOpenAndClickArrives(t *testing.T, r viewport2334Result, round int) {
	t.Helper()
	require.NotEmpty(t, r.acks)
	require.Equal(t, round, r.acks[len(r.acks)-1].ControlEpoch)
	for _, ack := range r.acks {
		require.True(t, ack.Ok, "command %d was answered as failed: %v", ack.ControlEpoch, ack.Reason)
	}
	require.Empty(t, r.failed)
	require.Empty(t, r.statuses)
	require.NoError(t, viewport2334Peer(b.client).RetiredSource().Err(), "the input connection was dropped")
	tabs, active, err := b.client.fixture.manager.ListTabs(viewport2334Panel)
	require.NoError(t, err)
	require.Len(t, tabs, 2)
	require.Equal(t, 1, active)
	viewport2334Click(t, b.client, round, 1, 1, 30)
}

func (b *tabAfterSize) picture() [2]int {
	frame := b.client.fixture.capture.FrameState()
	return [2]int{frame.Width, frame.Height}
}

func TestNewTabRightAfterASizeCommandIsNotAFailure(t *testing.T) {
	t.Run("the size is on its way", func(t *testing.T) {
		b := openTabAfterSize(t, true, "Browser.getWindowForTarget")
		b.size(t, 640, 480)
		select {
		case <-b.hold.Arrived("Browser.getWindowForTarget"):
		case <-b.client.ctx.Done():
			t.Fatal("the size command did not reach the browser")
		}
		free := make(chan struct{})
		go func() { // the browser answers only after the tab command has come
			defer close(free)
			b.awaitSecondCommand()
			b.hold.Release()
		}()
		result := b.openTab(t, 2)
		<-free
		require.Len(t, result.acks, 2)
		require.Equal(t, [2]int{640, 480}, b.picture(), "the new tab must have the size of the panel")
		require.Zero(t, b.log.count(noNewPicture))
		b.requireTabOpenAndClickArrives(t, result, 2)
	})
	t.Run("the size has not begun", func(t *testing.T) {
		b := openTabAfterSize(t, true)
		f := b.client.fixture
		busy, started := make(chan struct{}), make(chan struct{})
		require.True(t, f.state.commands.submit(&f.handler.activeConns, browserCommand{run: func(context.Context) { close(started); <-busy }}))
		<-started
		b.size(t, 640, 480)
		go func() {
			defer close(busy)
			b.awaitSecondCommand()
		}()
		result := b.openTab(t, 2)
		require.Equal(t, [2]int{640, 480}, b.picture(), "the new tab must have the size of the panel")
		b.requireTabOpenAndClickArrives(t, result, 2)
	})
}

// awaitSecondCommand returns when the server has accepted command 2.
func (b *tabAfterSize) awaitSecondCommand() {
	d := b.client.fixture.state.dedicatedInput()
	for b.client.ctx.Err() == nil {
		d.mu.Lock()
		control := d.control
		d.mu.Unlock()
		if control >= 2 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// The window never takes the size, so the picture of the new tab fails each time.
func TestNewTabWithoutAPictureStillTakesInput(t *testing.T) {
	b := openTabAfterSize(t, false)
	resizeViewport2334(t, b.client, viewport2334Other, 1, 640, 480)
	result := b.openTab(t, 2)
	b.requireTabOpenAndClickArrives(t, result, 2)
	require.Eventually(t, func() bool { return b.log.count(noNewPicture) == 2 }, commandTime, 10*time.Millisecond, "one refresh, and one more after the answer")
	require.Equal(t, 2, b.log.count("still settling"), "the log must name the cause")
}

// newFeedOfTheFirstTab replaces the picture feed of the panel. The new one shows the
// first tab, and work for the old one that still runs cannot change it.
func (b *tabAfterSize) newFeedOfTheFirstTab(t *testing.T) *browser.CaptureSession {
	t.Helper()
	f := b.client.fixture
	f.manager.ClearCaptureSession(f.capture)
	var starts int32
	capture, err := browser.NewCaptureSessionWithDeps(nil, f.agentID, &wireIngestRelay{token: 60}, fakeEncoderStarter(&starts, nil), nil)
	require.NoError(t, err)
	t.Cleanup(capture.Stop)
	_, err = capture.BeginFrameTransition("verified-target", 800, 600, 1)
	require.NoError(t, err)
	_, err = f.manager.EnsureCaptureSessionForPanel(viewport2334Panel, func() (*browser.CaptureSession, error) { return capture, nil })
	require.NoError(t, err)
	return capture
}

// Another picture begins between measuring the new tab and asking for its picture, each
// time until that has made the tab command's own request fail. The panel has a size, so
// the command waits for the new tab to get it, and no other request runs next to its own.
func TestNewTabWithANewerPictureMeanwhileStillTakesInput(t *testing.T) {
	b := openTabAfterSize(t, true)
	requireViewport2334Ack(t, b.client, resizeViewport2334(t, b.client, viewport2334Other, 1, 640, 480), 1)
	capture := b.newFeedOfTheFirstTab(t)
	var mu sync.Mutex
	newer := 0
	_, _, err := capture.BindIngestRecaptureContext(context.Background(), func(string, *string, int, int, int) error { return nil },
		func(_ context.Context, frame browser.CaptureFrameState, _ func() bool) error {
			if b.log.count(noNewPicture) > 0 {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			newer++
			_, overtaken := capture.BeginFrameTransition(frame.TargetID, frame.Width+newer, frame.Height, frame.Scale)
			return overtaken
		}, func() {})
	require.NoError(t, err)
	result := b.openTab(t, 2)
	b.requireTabOpenAndClickArrives(t, result, 2)
	require.Equal(t, 1, b.log.count(noNewPicture), "the command's own request must have failed once")
	require.Equal(t, 1, b.log.count("measured recapture was not admitted"), "the log must name the cause")
	requireSizeOfTheTab(t, capture)
}

// requireSizeOfTheTab waits for the one more refresh, which runs after the answer.
func requireSizeOfTheTab(t *testing.T, capture *browser.CaptureSession) {
	t.Helper()
	require.Eventually(t, func() bool { return capture.FrameState().Width == 640 && capture.FrameState().Height == 480 },
		commandTime, 10*time.Millisecond, "the one more refresh must end with the size of the tab")
}

// commandTime is how long a command of the panel may take, counted from when it came.
const commandTime = 5 * time.Second

// The request for the picture can use up the time of the tab command. The second one has a
// time of its own. Before the command, the view asks while it gives the new tab the size of
// the panel. That request has more time than a command, and gets a newer picture in between.
func TestNewTabWhosePictureUsedUpTheTimeGetsOneMore(t *testing.T) {
	b := openTabAfterSize(t, true)
	requireViewport2334Ack(t, b.client, resizeViewport2334(t, b.client, viewport2334Other, 1, 640, 480), 1)
	capture := b.newFeedOfTheFirstTab(t)
	newer := func(frame browser.CaptureFrameState) error {
		_, err := capture.BeginFrameTransition(frame.TargetID, frame.Width+1, frame.Height, frame.Scale)
		return err
	}
	_, _, err := capture.BindIngestRecaptureContext(context.Background(), func(string, *string, int, int, int) error { return nil },
		func(ctx context.Context, frame browser.CaptureFrameState, _ func() bool) error {
			if b.log.count(noNewPicture) > 0 {
				return nil
			}
			if until, limited := ctx.Deadline(); limited && time.Until(until) <= commandTime {
				<-ctx.Done()
				time.Sleep(200 * time.Millisecond) // the command has a timer of its own for the same moment
			}
			return newer(frame)
		}, func() {})
	require.NoError(t, err)
	started := time.Now()
	result := b.openTab(t, 2)
	require.GreaterOrEqual(t, time.Since(started), commandTime-100*time.Millisecond, "the command did not use up its time")
	b.requireTabOpenAndClickArrives(t, result, 2)
	require.Equal(t, 1, b.log.count(noNewPicture), "the command's own request must have failed once")
	requireSizeOfTheTab(t, capture)
}

// The time of a command runs from when it came. So one that comes while the picture of a new
// tab uses up the time of the tab command must not wait for the second attempt as well.
func TestCommandAfterANewTabDoesNotWaitForItsSecondPicture(t *testing.T) {
	b := openTabAfterSize(t, true)
	requireViewport2334Ack(t, b.client, resizeViewport2334(t, b.client, viewport2334Other, 1, 640, 480), 1)
	capture := b.newFeedOfTheFirstTab(t)
	asked := make(chan struct{}, 8)
	_, _, err := capture.BindIngestRecaptureContext(context.Background(), func(string, *string, int, int, int) error { return nil },
		func(ctx context.Context, frame browser.CaptureFrameState, _ func() bool) error {
			if until, limited := ctx.Deadline(); limited && time.Until(until) <= commandTime {
				asked <- struct{}{}
				<-ctx.Done()
			}
			_, err := capture.BeginFrameTransition(frame.TargetID, frame.Width+1, frame.Height, frame.Scale)
			return err
		}, func() {})
	require.NoError(t, err)
	f := b.client.fixture
	raw, err := json.Marshal(generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "open", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(2)})
	require.NoError(t, err)
	f.handler.dispatchDedicatedControl(f.conn, f.state, viewport2334Other, raw, "browser_tab_action")
	select {
	case <-asked:
	case <-b.client.ctx.Done():
		t.Fatal("the tab command did not ask for its picture")
	}
	time.Sleep(3 * tabPictureLimit / 4) // the next one has less time left after this than the second attempt takes
	result := viewport2334Control(t, b.client, viewport2334Other, "browser_control",
		generated.BrowserControlFrame{Type: "browser_control", Action: "release", InputEpoch: payloadInt(1), ControlEpoch: payloadInt(3)})
	require.Len(t, result.acks, 2)
	for _, ack := range result.acks {
		require.True(t, ack.Ok, "command %d was answered as failed: %v", ack.ControlEpoch, ack.Reason)
	}
	require.Empty(t, result.failed)
	require.Empty(t, result.statuses)
}

func TestTabCommandThatFailedIsStillAnsweredAsFailed(t *testing.T) {
	b := openTabAfterSize(t, true)
	peer := viewport2334Peer(b.client)
	result := viewport2334Control(t, b.client, viewport2334Other, "browser_tab_action",
		generated.BrowserTabActionFrame{Type: "browser_tab_action", Action: "switch", TabId: strPtr("closed-tab"), InputEpoch: payloadInt(1), ControlEpoch: payloadInt(1)})
	requireViewport2334Denied(t, b.client, result)
	requireViewport2334Status(t, result, "That tab is no longer open.", true)
	require.Error(t, peer.RetiredSource().Err())
	require.Equal(t, 1, b.log.count("a command did not end well"))
}

// Right after a tab command the picture can still be that of the tab that was left. A
// command for the new page is carried out all the same, and the panel keeps its input. A
// click on the old picture names the old tab, and never reaches the new page.
func TestPageCommandWhileThePictureIsStillOfAnotherTab(t *testing.T) {
	const click = "Input.dispatchMouseEvent"
	for kind, method := range pageCommands {
		t.Run(kind, func(t *testing.T) {
			b := openTabAfterSize(t, true, method, click)
			b.hold.Release() // nothing waits, but the browser tells what arrived
			f := b.client.fixture
			left := activeInputTabID2334(t, f.manager, viewport2334Panel)
			opened := b.openTab(t, 1)
			requireViewport2334Ack(t, b.client, opened, 1)
			shown := activeInputTabID2334(t, f.manager, viewport2334Panel)
			require.NotEqual(t, left, shown)
			b.newFeedOfTheFirstTab(t)

			logged := filepath.Join(t.TempDir(), "log")
			require.NoError(t, logger.EnableFileLogging(logged))
			t.Cleanup(logger.DisableFileLogging)
			frame := generated.BrowserInputFrame{Type: "browser_input", Kind: kind, TabId: shown, InputEpoch: payloadInt(1), ControlEpoch: payloadInt(2)}
			if kind == "navigate" {
				frame.Url = strPtr(pageAddress)
			}
			result := viewport2334Control(t, b.client, viewport2334Other, frame.Type, frame)
			requireArrived(t, b.hold, method)
			requireViewport2334Ack(t, b.client, result, 2)
			require.Empty(t, result.statuses)
			require.NoError(t, viewport2334Peer(b.client).RetiredSource().Err(), "the input connection was dropped")
			lines, err := os.ReadFile(logged)
			require.NoError(t, err)
			require.Equal(t, 1, bytes.Count(lines, []byte("could not be marked as out of date")), "the log must name the cause")

			b.clickOnThePictureOf(t, left, 2)
			viewport2334Click(t, b.client, 2, 3, 3, 30)
			requireArrived(t, b.hold, click)
		})
	}
}

// clickOnThePictureOf sends the inputs 1 and 2, a click for tab. It must not reach the
// browser, and the person must be told that it did not arrive.
func (b *tabAfterSize) clickOnThePictureOf(t *testing.T, tab string, round int) {
	t.Helper()
	x, y, width, height := 30.0, 20.0, 800.0, 600.0
	for i, kind := range []string{"mouse_down", "mouse_up"} {
		packet, err := webrtc.EncodeInputPacket(generated.BrowserInputFrame{
			Type: "browser_input", Kind: kind, TabId: tab, X: &x, Y: &y, CaptureWidth: &width, CaptureHeight: &height, Button: strPtr("left"),
			InputEpoch: payloadInt(1), ControlEpoch: &round, ReliableSeq: payloadInt(i + 1), GestureBarrier: payloadInt(i + 1),
		})
		require.NoError(t, err)
		require.NoError(t, b.client.reliable.Send(packet))
		select {
		case <-b.client.feedback:
		case <-b.client.ctx.Done():
			t.Fatalf("%s was never finished", kind)
		}
	}
	select {
	case <-b.hold.Arrived("Input.dispatchMouseEvent"):
		t.Fatal("a click on the old picture reached the new page")
	default:
	}
	for {
		select {
		case out := <-b.client.fixture.conn.sendCh:
			if bytes.Contains(out.data, []byte(tabInputLossPrefix)) {
				return
			}
		case <-b.client.ctx.Done():
			t.Fatal("the person was not told that the click did not arrive")
		}
	}
}

// The second attempt at a picture is for the tab of its own command. It must end when the
// person opens or chooses another one, also when that command came before it began.
func TestSecondPictureEndsWithTheNextTabCommand(t *testing.T) {
	d := &browserDedicatedInput{}
	next := func(typ string) context.Context {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.nextTabLocked(t.Context(), typ)
	}
	first := next("browser_tab_action")
	for _, other := range []string{"browser_control", "browser_viewport", "browser_input"} {
		next(other)
		require.NoError(t, first.Err(), "%s leaves the tab where it is", other)
	}
	second := next("browser_tab_action")
	require.ErrorIs(t, first.Err(), context.Canceled)
	require.NoError(t, second.Err())
}
