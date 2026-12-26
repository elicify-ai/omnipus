package gateway

// browser_ws_disabled_attach_test.go — #1302: an already attached live-view
// socket must leave through the same door as a fresh one. When the browser
// family is switched off, the viewer's status sink carries the same refusal
// sentence a fresh connection gets, and the signaling socket is closed — not
// left open with a generic "session ended unexpectedly" banner. The screen
// side shows the notice and its Retry makes a fresh connection; the server
// half under test here is the frame and the close.
//
// The harness is a real WebSocket pair whose server side runs the production
// writePump (mirroring browser_ws_writedeadline_test.go), so the assertions
// cover the actual write path: the status frame must be written before the
// close, and a close must actually arrive — a read timeout must never count
// as "closed".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// browserOffRefusalSentence is the complete machine-significant refusal text.
// It is asserted as a literal, not via the producer's own constant, so a copy
// edit on the producer cannot pass both sides of its own protocol marker
// (the frontend matcher keys on this exact sentence).
const browserOffRefusalSentence = "the browser is switched off in the settings (tools.browser.enabled=false)"

// newBrowserOffWSPair returns a real WebSocket pair whose server side is a
// browserWSConn running the production writePump, plus the client conn.
func newBrowserOffWSPair(t *testing.T) (*browserWSConn, *websocket.Conn) {
	t.Helper()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	connReady := make(chan *browserWSConn, 1)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wc := &browserWSConn{
			conn:   conn,
			sendCh: make(chan browserOutboundFrame, 8),
			doneCh: make(chan struct{}),
		}
		connReady <- wc
		// writePump touches no BrowserWSHandler field — a zero-value receiver
		// keeps this independent of full gateway setup.
		(&BrowserWSHandler{}).writePump(wc)
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/"
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	clientConn, resp, err := dialer.Dial(wsURL, nil)
	require.NoError(t, err, "client dial must succeed")
	if resp != nil {
		_ = resp.Body.Close()
	}

	wc := <-connReady
	t.Cleanup(func() {
		wc.close()
		_ = clientConn.Close()
	})
	return wc, clientConn
}

// isReadTimeout reports whether err is a read-deadline timeout: proof that
// the read bounded a silent socket, never proof of a close.
func isReadTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// requireReadClosed asserts the NEXT read ends in a real close — a close
// frame, a closed transport, or a closed sender — and explicitly rejects a
// read deadline timeout, which proves nothing about the server's intent (a
// silent, open socket must fail this test, not pass it). The one-second
// deadline only bounds a broken run: a real close arrives in milliseconds —
// every green and faulted run of this suite completes far inside it — and
// the assertion classifies the error, so the deadline never decides the
// result.
func requireReadClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	// errcheck rationale (out of errcheck scope): bounds a FAILED test only;
	// correctness comes from the error classification below.
	conn.SetReadDeadline(time.Now().Add(1 * time.Second))
	_, _, err := conn.ReadMessage()
	require.Error(t, err, "the server must close the socket")
	require.False(t, isReadTimeout(err),
		"a read timeout must not count as the server closing the socket — the server left it open")
	require.True(t,
		websocket.IsCloseError(err,
			websocket.CloseNormalClosure, websocket.CloseAbnormalClosure, websocket.CloseGoingAway) ||
			websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure) ||
			errors.Is(err, websocket.ErrCloseSent) ||
			err.Error() == "EOF" ||
			err.Error() == "unexpected EOF" ||
			strings.Contains(err.Error(), "use of closed network connection") ||
			strings.Contains(err.Error(), "broken pipe") ||
			strings.Contains(err.Error(), "connection reset"),
		"the read error must be a real close (got %T: %v)", err, err)
}

// TestBrowserWS_OffRefusalCarriesCompleteSentenceAndCloses pins the terminal
// off notice a viewer's status sink delivers: the exact sentence, then a
// real close of the signaling socket. The control pins
// the sibling behaviour the off notice must not break: an ordinary status
// message leaves the socket open and flowing.
func TestBrowserWS_OffRefusalCarriesCompleteSentenceAndCloses(t *testing.T) {
	const genericDeathMessage = "browser session ended unexpectedly (the browser was restarted or shut down) — re-attach to resume watching"

	t.Run("the off sentence is written in full and the socket closes", func(t *testing.T) {
		wc, client := newBrowserOffWSPair(t)
		onStatus, _, _ := browserAttachCallbacks(wc, context.Background(), "session-off", "viewer-off")

		onStatus(browserOffRefusalSentence)

		frame := readBrowserFrame(t, client, 5*time.Second)
		assert.Equal(t, string(generated.WsFrameTypeBrowserStatus), frame.Type)
		assert.Equal(t, "error", frame.State)
		assert.Equal(t, browserOffRefusalSentence, frame.Message,
			"the client matcher keys on the COMPLETE sentence — a dropped suffix (=false) must fail here")

		// The off notice is terminal: the status frame is followed by a real
		// close of the signaling socket, so the panel's Retry makes a fresh
		// connection instead of reusing a retired attachment.
		requireReadClosed(t, client)
	})

	t.Run("an ordinary status message does not close the socket", func(t *testing.T) {
		wc, client := newBrowserOffWSPair(t)
		onStatus, _, _ := browserAttachCallbacks(wc, context.Background(), "session-ordinary", "viewer-ordinary")

		onStatus(genericDeathMessage)
		frame := readBrowserFrame(t, client, 5*time.Second)
		assert.Equal(t, genericDeathMessage, frame.Message,
			"instrument: the generic status path must deliver its own message unchanged")

		// Barrier, not a wait: prove the connection is still open and flowing
		// by pushing a keep-alive envelope through the same queue and seeing
		// it processed. The client's ping handler fires only when its read
		// loop is alive on an OPEN socket.
		pingSeen := make(chan struct{}, 1)
		client.SetPingHandler(func(string) error {
			pingSeen <- struct{}{}
			return nil
		})
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			// A reader must be running for control frames to be delivered.
			for {
				if _, _, err := client.ReadMessage(); err != nil {
					return
				}
			}
		}()
		select {
		case wc.sendCh <- browserOutboundFrame{}: // nil data = ping envelope in writePump
		case <-wc.doneCh:
			t.Fatal("the connection must stay open for an ordinary status message")
		case <-time.After(5 * time.Second):
			t.Fatal("instrument: the ping envelope never entered the send queue")
		}
		select {
		case <-pingSeen:
		case <-time.After(5 * time.Second):
			t.Fatal("the socket must survive an ordinary status message — it closed instead")
		}
		// Stop the reader goroutine deterministically: the server side closes
		// in cleanup, which ends the read loop.
		wc.close()
		select {
		case <-readDone:
		case <-time.After(5 * time.Second):
			t.Fatal("instrument: the client read loop did not end after the server side closed")
		}
	})
}

// newBrowserOffWSPairManualStart is newBrowserOffWSPair with the writer not
// started: the test decides when queued envelopes reach admission, so a
// cancellation can land between queueing and writing — the ordering a plain
// pair cannot produce deterministically.
func newBrowserOffWSPairManualStart(t *testing.T) (*browserWSConn, *websocket.Conn, func()) {
	t.Helper()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	connReady := make(chan *browserWSConn, 1)
	startPump := make(chan struct{})
	var once sync.Once
	start := func() { once.Do(func() { close(startPump) }) }
	// The handler goroutine parks on startPump; release it on cleanup too, or
	// the server close in cleanup waits forever.
	t.Cleanup(start)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wc := &browserWSConn{
			conn:   conn,
			sendCh: make(chan browserOutboundFrame, 8),
			doneCh: make(chan struct{}),
		}
		connReady <- wc
		<-startPump
		(&BrowserWSHandler{}).writePump(wc)
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/"
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	clientConn, resp, err := dialer.Dial(wsURL, nil)
	require.NoError(t, err, "client dial must succeed")
	if resp != nil {
		_ = resp.Body.Close()
	}

	wc := <-connReady
	t.Cleanup(func() {
		wc.close()
		_ = clientConn.Close()
	})
	return wc, clientConn, start
}

// requireSocketStillOpen proves the connection is still open and flowing by
// pushing a keep-alive envelope through the same queue and seeing it
// processed — the client's ping handler fires only when its read loop is
// alive on an OPEN socket. A close already written makes the envelope push or
// the ping receipt fail, which is the assertion.
func requireSocketStillOpen(t *testing.T, wc *browserWSConn, client *websocket.Conn, why string) {
	t.Helper()
	pingSeen := make(chan struct{}, 1)
	client.SetPingHandler(func(string) error {
		pingSeen <- struct{}{}
		return nil
	})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		// A reader must be running for control frames to be delivered.
		for {
			if _, _, err := client.ReadMessage(); err != nil {
				return
			}
		}
	}()
	select {
	case wc.sendCh <- browserOutboundFrame{}: // nil data = ping envelope in writePump
	case <-wc.doneCh:
		t.Fatalf("%s — the connection closed instead", why)
	case <-time.After(5 * time.Second):
		t.Fatal("instrument: the ping envelope never entered the send queue")
	}
	select {
	case <-pingSeen:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s — the socket closed instead", why)
	}
	// Stop the reader goroutine deterministically: the server side closes in
	// cleanup, which ends the read loop.
	wc.close()
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatal("instrument: the client read loop did not end after the server side closed")
	}
}

// TestBrowserAttachCallbacks_TerminalCloseCarriesAttachmentScope pins the
// terminal close's lifetime: it is queued only behind an admitted notice and
// carries the notice's own attachment scope, so an attachment that was
// replaced can never end the replacement's connection.
func TestBrowserAttachCallbacks_TerminalCloseCarriesAttachmentScope(t *testing.T) {
	t.Run("a cancelled attachment queues no notice and no close", func(t *testing.T) {
		wc, client, start := newBrowserOffWSPairManualStart(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // the attachment is replaced before the off callback runs
		onStatus, _, _ := browserAttachCallbacks(wc, ctx, "session-scope-a", "viewer-scope-a")

		onStatus(browserOffRefusalSentence)
		start()

		requireSocketStillOpen(t, wc, client,
			"a replaced attachment must neither speak nor close over the connection that replaced it")
	})

	t.Run("a queued close is dropped when the attachment is cancelled before it is written", func(t *testing.T) {
		wc, client, start := newBrowserOffWSPairManualStart(t)
		ctx, cancel := context.WithCancel(context.Background())
		onStatus, _, _ := browserAttachCallbacks(wc, ctx, "session-scope-b", "viewer-scope-b")

		onStatus(browserOffRefusalSentence) // notice and close queued while the attachment lived
		cancel()                            // replaced before the writer admits them
		start()

		requireSocketStillOpen(t, wc, client,
			"the terminal close must not outlive the attachment it belongs to")
	})
}

// TestBrowserWS_AttachAfterFamilyOff_SendsNoticeAndCloses drives the real
// attach dispatch on a connection that opened while browsing was on, then
// switches the family off underneath it: the panel's attach must get the
// exact refusal sentence and a real close — never a registration or launch
// failure, and never a silently open socket.
func TestBrowserWS_AttachAfterFamilyOff_SendsNoticeAndCloses(t *testing.T) {
	handler, al := newBrowserWSTestHandler(t, nil)
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)

	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off))

	attach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   "mia",
		SessionId: "sess-family-off",
	}
	data, err := json.Marshal(attach)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	resp := readBrowserFrame(t, conn, 5*time.Second)
	assert.Equal(t, string(generated.WsFrameTypeBrowserStatus), resp.Type)
	assert.Equal(t, "error", resp.State)
	assert.Equal(t, browserOffRefusalSentence, resp.Message,
		"the panel must see the family-off refusal, not a registration or launch failure")
	requireReadClosed(t, conn)
}

// TestBrowserAttachFailureMessage_PreservesOffNotice pins the failure-text
// mapper: the typed family-off refusal passes through unchanged, even when it
// arrives wrapped by a lower layer — never reworded into the generic
// start-failure text that sends the operator to disk space and permissions.
func TestBrowserAttachFailureMessage_PreservesOffNotice(t *testing.T) {
	wrapped := fmt.Errorf("browser live: cannot resolve session %q: %w", "sess-off", browser.ErrBrowsingDisabled)
	assert.Equal(t, browserOffRefusalSentence, browserAttachFailureMessage(wrapped),
		"the typed refusal must reach the panel unchanged")
}
