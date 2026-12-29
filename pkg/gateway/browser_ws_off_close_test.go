package gateway

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

const offLastMessageNotice = "the browser is switched off in the settings (tools.browser.enabled=false)"

type offOrderScope struct {
	context.Context
	blockAt  int
	mu       sync.Mutex
	calls    int
	held     chan struct{}
	released chan struct{}
	once     sync.Once
}

func newOffOrderScope(blockAt int) *offOrderScope {
	return &offOrderScope{
		Context:  context.Background(),
		blockAt:  blockAt,
		held:     make(chan struct{}),
		released: make(chan struct{}),
	}
}
func (s *offOrderScope) Done() <-chan struct{} {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.mu.Unlock()
	if n == s.blockAt {
		close(s.held)
		<-s.released
	}
	return nil
}
func (s *offOrderScope) release() { s.once.Do(func() { close(s.released) }) }
func waitClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Errorf("%s did not finish after release", what)
	}
}

type signalledContext struct {
	context.Context
	once   sync.Once
	called chan struct{}
}

func (c *signalledContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.called) })
	return c.Context.Done()
}

type cancelAfterErrCalls struct {
	context.Context
	calls atomic.Int64
	after int64
}

func (c *cancelAfterErrCalls) Err() error {
	if c.calls.Add(1) >= c.after {
		return context.Canceled
	}
	return nil
}
func fillBrowserOffQueue(wc *browserWSConn) {
	for len(wc.sendCh) < cap(wc.sendCh) {
		wc.sendCh <- browserOutboundFrame{}
	}
}
func runBounded(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("instrument: %s did not return within 5 s", what)
	}
}
func requireOffNoticeThenClose(t *testing.T, client *websocket.Conn) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatal("instrument: the off notice never arrived")
		}
		frame := readBrowserFrame(t, client, remaining)
		if frame.Type == "browser_status" && frame.State == "error" && frame.Message == offLastMessageNotice {
			break
		}
	}
	requireReadClosed(t, client)
}

// TestBrowserWSCloseAnyway_ViewerRetired protects a retired viewer attachment's close-anyway contract: when the off notice cannot be queued, the connection must really close.
func TestBrowserWSCloseAnyway_ViewerRetired(t *testing.T) {
	t.Parallel()
	wc, client, _ := newBrowserOffWSPairManualStart(t)
	fillBrowserOffQueue(wc)
	onStatus, _, _ := browserAttachCallbacks(wc, context.Background(),
		"sess-close-anyway-retired", "viewer-close-anyway-retired")
	runBounded(t, "the off status callback", func() { onStatus(offLastMessageNotice) })
	requireReadClosed(t, client)
}

// TestBrowserWSCloseAnyway_AttachRefused protects a refused attach's close-anyway contract: when the off notice cannot be queued, the connection must really close.
func TestBrowserWSCloseAnyway_AttachRefused(t *testing.T) {
	t.Parallel()
	wc, client, _ := newBrowserOffWSPairManualStart(t)
	fillBrowserOffQueue(wc)
	state := &browserConnState{
		attachmentCtx:     context.Background(),
		attachmentReady:   make(chan struct{}),
		attachmentPending: true,
	}
	request := state.attachmentRequest()
	runBounded(t, "the off refusal", func() {
		sendBrowserOffRefusal(wc, state, request,
			"sess-close-anyway-refused", "viewer-close-anyway-refused", "attach-refused-close-anyway")
	})
	requireReadClosed(t, client)
}

// TestBrowserWSCloseAnyway_ReplacedWhileWaiting protects a replaced attachment: one replaced while its off send waits on the full queue must neither speak nor close the replacement's connection.
func TestBrowserWSCloseAnyway_ReplacedWhileWaiting(t *testing.T) {
	t.Parallel()
	wc, client, start := newBrowserOffWSPairManualStart(t)
	fillBrowserOffQueue(wc)
	base, cancel := context.WithCancel(context.Background())
	scope := &signalledContext{Context: base, called: make(chan struct{})}
	onStatus, _, _ := browserAttachCallbacks(wc, scope,
		"sess-close-anyway-replaced", "viewer-close-anyway-replaced")
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		onStatus(offLastMessageNotice)
	}()
	select {
	case <-scope.called:
	case <-time.After(5 * time.Second):
		t.Fatal("instrument: the off send never waited on the full queue")
	}
	cancel() // the attachment is replaced while the send is waiting
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("the off send did not return after the attachment was replaced")
	}
	select {
	case <-wc.doneCh:
		t.Fatal("a replaced attachment must not close the replacement's connection")
	default:
	}
	start()
	requireSilentSocketOpen(t, wc, client,
		"a replaced attachment must neither speak nor close over the replacement's connection")
}

func requireSilentSocketOpen(t *testing.T, wc *browserWSConn, client *websocket.Conn, why string) {
	pings := make(chan struct{}, cap(wc.sendCh)+1)
	client.SetPingHandler(func(string) error {
		select {
		case pings <- struct{}{}:
		default:
		}
		return nil
	})
	readDone := make(chan error, 1)
	go func() {
		for {
			mt, data, err := client.ReadMessage()
			if err != nil {
				readDone <- err
				return
			}
			t.Errorf("%s — unexpected message type %d: %q", why, mt, data)
		}
	}()
	select {
	case wc.sendCh <- browserOutboundFrame{}:
	case <-wc.doneCh:
		t.Fatalf("%s — the connection closed instead", why)
	case <-time.After(5 * time.Second):
		t.Fatal("instrument: the ping envelope never entered the send queue")
	}
	timeout := time.After(5 * time.Second)
	for got := 0; got < cap(pings); got++ {
		select {
		case <-pings:
		case err := <-readDone:
			t.Fatalf("%s — the read loop ended before all %d pings: %v", why, cap(pings), err)
		case <-timeout:
			t.Fatalf("%s — only %d of %d pings arrived after the keep-alive envelope", why, got, cap(pings))
		}
	}
	select {
	case <-wc.doneCh:
		t.Fatalf("%s — the connection closed before the final close", why)
	default:
	}
	wc.close()
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatal("instrument: the client read loop did not end after the server side closed")
	}
}

// TestBrowserWSCloseAnyway_WaitingMessagesAfterNotice_ViewerRetired protects the notice-then-close order for a retired viewer: a control message and a tab list waiting behind the notice must not go out between notice and close.
func TestBrowserWSCloseAnyway_WaitingMessagesAfterNotice_ViewerRetired(t *testing.T) {
	t.Parallel()
	wc, client, start := newBrowserOffWSPairManualStart(t)
	scope := newOffOrderScope(2)
	t.Cleanup(scope.release)
	onStatus, onControl, onTabs := browserAttachCallbacks(wc, scope,
		"sess-waiting-retired", "viewer-waiting-retired")
	offDone := make(chan struct{})
	go func() {
		defer close(offDone)
		onStatus(offLastMessageNotice)
	}()
	select {
	case <-scope.held:
		runBounded(t, "the waiting viewer messages", func() {
			onControl(true)
			onTabs(nil, 0)
		})
		scope.release()
		waitClosed(t, offDone, "off status callback")
	case <-offDone:
		scope.release()
		runBounded(t, "the waiting viewer messages", func() {
			onControl(true)
			onTabs(nil, 0)
		})
	case <-time.After(5 * time.Second):
		scope.release()
		t.Fatal("instrument: the off callback neither queued nor waited")
	}
	start()
	requireOffNoticeThenClose(t, client)
}

// TestBrowserWSCloseAnyway_WaitingMessagesAfterNotice_AttachRefused protects the notice-then-close order for a refused attach: a control message and a tab list waiting behind the notice must not go out between notice and close.
func TestBrowserWSCloseAnyway_WaitingMessagesAfterNotice_AttachRefused(t *testing.T) {
	t.Parallel()
	wc, client, start := newBrowserOffWSPairManualStart(t)
	scope := newOffOrderScope(2)
	t.Cleanup(scope.release)
	state := &browserConnState{
		attachmentCtx:     scope,
		attachmentReady:   make(chan struct{}),
		attachmentPending: true,
	}
	request := state.attachmentRequest()
	_, onControl, onTabs := browserAttachCallbacks(wc, scope,
		"sess-waiting-refused", "viewer-waiting-refused")
	offDone := make(chan struct{})
	go func() {
		defer close(offDone)
		sendBrowserOffRefusal(wc, state, request,
			"sess-waiting-refused", "viewer-waiting-refused", "waiting-refused")
	}()
	select {
	case <-scope.held:
		runBounded(t, "the waiting refused messages", func() {
			onControl(true)
			onTabs(nil, 0)
		})
		scope.release()
		waitClosed(t, offDone, "off refusal")
	case <-offDone:
		scope.release()
		runBounded(t, "the waiting refused messages", func() {
			onControl(true)
			onTabs(nil, 0)
		})
	case <-time.After(5 * time.Second):
		scope.release()
		t.Fatal("instrument: the off refusal neither queued nor waited")
	}
	start()
	requireOffNoticeThenClose(t, client)
}

// TestBrowserWSCloseAnyway_SourceCancelledDuringNoticeWriteStaysOpen protects the after-write source check: the notice goes out through the real status callback, its source turns cancelled during the write, and the socket must stay open with the successor's message; if a product change changes the number of Err() checks before the write, this row turns red, so look at cancelAfterErrCalls.after (9) against the Err() checks around the notice write.
func TestBrowserWSCloseAnyway_SourceCancelledDuringNoticeWriteStaysOpen(t *testing.T) {
	t.Parallel()
	wc, client, start := newBrowserOffWSPairManualStart(t)
	source := &cancelAfterErrCalls{Context: context.Background(), after: 9}
	onStatus, _, _ := browserAttachCallbacks(wc, source,
		"sess-source-cancelled", "viewer-source-cancelled")
	runBounded(t, "the off status callback", func() { onStatus(offLastMessageNotice) })
	_, successorControl, _ := browserAttachCallbacks(wc, context.Background(),
		"sess-source-successor", "viewer-source-successor")
	runBounded(t, "the successor control message", func() { successorControl(true) })
	start()
	frame := readBrowserFrame(t, client, 5*time.Second)
	require.Equal(t, "browser_status", frame.Type)
	require.Equal(t, "error", frame.State)
	require.Equal(t, offLastMessageNotice, frame.Message,
		"the off notice must be written before the source is cancelled")
	next := readBrowserFrame(t, client, 5*time.Second)
	require.Equal(t, "browser_status", next.Type)
	require.Equal(t, "idle", next.State)
	require.Empty(t, next.Message)
	require.NotNil(t, next.ControlledByOther)
	require.True(t, *next.ControlledByOther)
	requireSocketStillOpen(t, wc, client,
		"a source cancelled during the notice write must not close the successor's connection")
}
