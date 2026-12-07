// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsQ12SocketEnd is test evidence, not a wire carrier.
type bsQ12SocketEnd struct {
	message string
	code    int
	reason  string
	err     error
	at      time.Time
}

type bsQ12SocketObserver struct {
	conn    *websocket.Conn
	pongs   chan struct{}
	end     chan bsQ12SocketEnd
	stopped chan struct{}
}

// bsQ12WatchSocket uses one uninterrupted reader. A read-deadline timeout
// poisons gorilla's reader, so it is never used as a still-open oracle here.
// A real ping/pong is the positive control. Cleanup closes and joins the reader.
func bsQ12WatchSocket(t *testing.T, conn *websocket.Conn) *bsQ12SocketObserver {
	t.Helper()
	o := &bsQ12SocketObserver{conn: conn, pongs: make(chan struct{}, 1), end: make(chan bsQ12SocketEnd, 1), stopped: make(chan struct{})}
	conn.SetPongHandler(func(string) error {
		select {
		case o.pongs <- struct{}{}:
		default:
		}
		return nil
	})
	go func() {
		defer close(o.stopped)
		message := ""
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				ended := bsQ12SocketEnd{message: message, err: err, at: time.Now()}
				if ce, ok := err.(*websocket.CloseError); ok {
					ended.code, ended.reason = ce.Code, ce.Text
				}
				o.end <- ended
				return
			}
			var frame map[string]any
			if json.Unmarshal(raw, &frame) == nil && frame["type"] == "error" {
				message, _ = frame["message"].(string)
			}
		}
	}()
	t.Cleanup(func() {
		_ = conn.Close()
		select {
		case <-o.stopped:
		case <-time.After(bsCloseWindow):
			t.Error("the Q12 socket reader did not stop after its connection closed")
		}
	})
	o.requireOpen(t, "instrument: the socket is registered and exchanges frames before the end")
	return o
}

func (o *bsQ12SocketObserver) requireOpen(t *testing.T, what string) {
	t.Helper()
	require.NoError(t, o.conn.WriteControl(websocket.PingMessage, []byte("q12-liveness"), time.Now().Add(bsCloseWindow)), what)
	select {
	case <-o.pongs:
	case ended := <-o.end:
		t.Fatalf("%s: socket already closed: %+v", what, ended)
	case <-time.After(bsCloseWindow):
		t.Fatalf("%s: no pong within %s", what, bsCloseWindow)
	}
}

func (o *bsQ12SocketObserver) requireEnded(t *testing.T, since time.Time) {
	t.Helper()
	remaining := time.Until(since.Add(bsCloseWindow))
	require.Positive(t, remaining, "FR-084: the common 15-second close budget has not elapsed")
	select {
	case ended := <-o.end:
		require.LessOrEqual(t, ended.at.Sub(since), bsCloseWindow, "FR-084: actual close is within 15 s")
		require.Equal(t, 1008, ended.code, "FR-084: a real policy close, not EOF/timeout: %v", ended.err)
		require.Equal(t, "sign-in ended", ended.reason, "FR-084: fixed close reason")
		require.Equal(t, "This browser's sign-in has ended.", ended.message, "C-1: the terminal ErrorFrame precedes close")
	case <-time.After(remaining):
		t.Fatal("FR-084: the server did not close the socket within 15 s")
	}
}

// bsQ12IdleSocketExpiry is the no-new-request expiry scenario. Both real
// socket kinds are idle; no B request or manual sweep triggers the closure.
func bsQ12IdleSocketExpiry(t *testing.T) {
	issued := time.Now().UTC().Truncate(time.Second)
	clock := bsQ12NewClock(t, issued)
	f := newBSFixture(t)
	bsWireWSHandlers(t, f)
	b := f.login(bsChromeUA)
	clock.set(issued.Add(time.Hour))
	a := f.login(bsSafariUA)
	clock.set(issued.Add(24*time.Hour - 2*time.Second))
	chat := bsQ12WatchSocket(t, bsDialChatWS(t, f, b))
	live := bsQ12WatchSocket(t, bsDialBrowserWS(t, f, b))
	control := bsQ12WatchSocket(t, bsDialChatWS(t, f, a))

	atExpiry := time.Now()
	clock.set(issued.Add(24 * time.Hour))
	chat.requireEnded(t, atExpiry)
	live.requireEnded(t, atExpiry)
	control.requireOpen(t, "younger A's socket remains open after B expires")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "younger A's sign-in survives")
}

// bsQ12HeldWrite is the explicit 30-second file-write row, not a widened
// deadline. The 15-second socket budget is unchanged and expires while End
// is still blocked. An EXIT path releases the hook and joins the HTTP worker.
func bsQ12HeldWrite(t *testing.T) {
	f := newBSFixture(t)
	bsWireWSHandlers(t, f)
	a := f.login(bsChromeUA)
	b := f.login(bsSafariUA)
	chat := bsQ12WatchSocket(t, bsDialChatWS(t, f, b))
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	held, restore := middleware.SetBrowserSessionWriteHoldForTest(release)
	done := make(chan *httptest.ResponseRecorder, 1)
	joined := make(chan struct{})
	authDone := make(chan *httptest.ResponseRecorder, 1)
	authJoined := make(chan struct{})
	authStarted := false
	t.Cleanup(func() {
		unblock()
		select {
		case <-joined:
		case <-time.After(bsCloseWindow):
			t.Error("the held End request did not stop after release")
		}
		if authStarted {
			select {
			case <-authJoined:
			case <-time.After(bsCloseWindow):
				t.Error("the authentication request did not stop after release")
			}
		}
		restore()
	})
	since := time.Now() // conservative: before authentication and the moment of ending
	go func() {
		defer close(joined)
		done <- f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true)
	}()
	select {
	case <-held:
	case <-time.After(bsCloseWindow):
		t.Fatal("instrument: End never reached the sign-in-file write hold")
	}
	holdUntil := time.Now().Add(30 * time.Second) // scenario's exact 30-second hold
	chat.requireEnded(t, since)
	select {
	case rec := <-done:
		t.Fatalf("End answered %d before the held file write was released", rec.Code)
	default:
	}
	// Authentication must read the published state without taking the held lock.
	// Bound this probe too: if it blocks, cleanup releases the write and joins it.
	authStarted = true
	go func() {
		defer close(authJoined)
		authDone <- f.do(http.MethodGet, bsValidatePath, b, "", nil, false)
	}()
	select {
	case rec := <-authDone:
		bsRequireRefused(t, rec, "B is already ended while disk is held")
	case <-time.After(bsCloseWindow):
		t.Fatal("FR-095: authentication waited for the held session registry lock")
	}
	timer := time.NewTimer(time.Until(holdUntil))
	defer timer.Stop()
	select {
	case rec := <-done:
		t.Fatalf("End answered %d before the required 30-second file hold ended", rec.Code)
	case <-timer.C:
	}
	unblock()
	select {
	case rec := <-done:
		require.Equal(t, http.StatusNoContent, rec.Code, "End answers only after the write completes: %s", rec.Body.String())
	case <-time.After(bsCloseWindow):
		t.Fatal("End did not finish after releasing its file write")
	}
}

// bsQ12SocketIOStack recognizes the server's reader/writer/ping loops, not
// the test client's reader. Positive/negative controls below test this filter.
func bsQ12SocketIOStack(stack string) bool {
	for _, owner := range []string{"(*WSHandler).", "(*BrowserWSHandler)."} {
		for _, loop := range []string{"readLoop(", "writePump(", "pingPump("} {
			if strings.Contains(stack, owner+loop) {
				return true
			}
		}
	}
	return false
}

// bsQ12SocketLocks records real registry acquisitions across all six end
// causes, with three chat sockets and two live-browser sockets of B. The
// hook records goroutine stacks; it does not replace the mutex or socket I/O.
func bsQ12SocketLocks(t *testing.T) {
	require.True(t, bsQ12SocketIOStack("gateway.(*WSHandler).writePump("), "instrument: the filter detects writer acquisition")
	require.True(t, bsQ12SocketIOStack("gateway.(*BrowserWSHandler).readLoop("), "instrument: the filter detects live-browser reader acquisition")
	require.False(t, bsQ12SocketIOStack("gateway.bsQ12SocketLocks("), "instrument: a test acquisition is not socket I/O")
	for _, cause := range []string{"end", "sign_out_others", "sign_out", "password_change", "eviction", "expiry"} {
		t.Run(cause, func(t *testing.T) {
			t.Cleanup(config.SetEdition(config.EditionCore))
			issued := time.Now().UTC().Truncate(time.Second)
			clock := bsQ12NewClock(t, issued)
			f := newBSFixture(t)
			bsWireWSHandlers(t, f)
			b := f.login(bsChromeUA)
			clock.set(issued.Add(time.Hour))
			a := f.login(bsSafariUA)
			var mu sync.Mutex
			var traces []string
			restore := middleware.SetBrowserSessionRegistryLockHookForTest(func() {
				buf := make([]byte, 16*1024)
				n := runtime.Stack(buf, false)
				mu.Lock()
				traces = append(traces, string(buf[:n]))
				mu.Unlock()
			})
			t.Cleanup(restore)
			clock.set(issued.Add(2 * time.Hour))
			var viewers []*bsQ12SocketObserver
			for i := 0; i < 3; i++ {
				viewers = append(viewers, bsQ12WatchSocket(t, bsDialChatWS(t, f, b)))
			}
			for i := 0; i < 2; i++ {
				viewers = append(viewers, bsQ12WatchSocket(t, bsDialBrowserWS(t, f, b)))
			}
			clock.set(issued.Add(2*time.Hour + time.Minute))
			control := bsQ12WatchSocket(t, bsDialChatWS(t, f, a))
			// These later uses leave B oldest when the eviction case signs in.
			for i := 0; i < 8; i++ {
				clock.set(issued.Add(3*time.Hour + time.Duration(i)*time.Minute))
				f.login("")
			}
			since := time.Now()
			switch cause {
			case "end":
				require.Equal(t, http.StatusNoContent, f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code)
			case "sign_out_others":
				require.Equal(t, http.StatusOK, f.do(http.MethodPost, bsOthersPath, a, "", nil, true).Code)
			case "sign_out":
				require.Equal(t, http.StatusNoContent, f.do(http.MethodPost, "/api/v1/auth/logout", b, "", nil, true).Code)
			case "password_change":
				require.Equal(t, http.StatusOK, f.do(http.MethodPost, "/api/v1/auth/change-password", a,
					`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true).Code)
			case "eviction":
				clock.set(issued.Add(4 * time.Hour))
				f.login("")
			case "expiry":
				clock.set(issued.Add(24 * time.Hour))
			}
			for _, viewer := range viewers {
				viewer.requireEnded(t, since)
			}
			if cause == "password_change" {
				control.requireEnded(t, since)
			} else {
				control.requireOpen(t, "A's control socket remains live")
				// Close the last live socket through the real end path before
				// freezing the acquisition trace.
				require.Equal(t, http.StatusNoContent, f.do(http.MethodPost, "/api/v1/auth/logout", a, "", nil, true).Code)
				control.requireEnded(t, time.Now())
			}
			mu.Lock()
			recorded := append([]string(nil), traces...)
			mu.Unlock()
			require.NotEmpty(t, recorded, "instrument: the hook saw real registry acquisitions")
			for _, trace := range recorded {
				require.False(t, bsQ12SocketIOStack(trace), "FR-084: socket-I/O goroutine acquired the registry lock:\n%s", trace)
			}
		})
	}
}
