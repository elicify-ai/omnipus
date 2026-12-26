// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_sockets_test.go — RED tests for #1096 lane C:
// order 13 TestBrowserSessions_EndClosesWebSockets — every way a sign-in ends
//
//	closes its live connections within 15 s (FR-084, C-1 "Ending is
//	ordered" item 5): error frame + close 1008 through the socket's
//	own writer, on the chat socket and the live-browser socket alike.
//
// order 14 TestBrowserSessions_AdmissionAfterEndRefused — a socket
//
//	registration racing the end is refused (FR-095, C-1 item 6); every
//	reconnect of an ended sign-in is upgraded and refused with 1008.
//
// RED on release: there is no End (404) and no socket registry — the tests
// stop at the End call naming the missing behaviour. The close-within-15 s
// assertions below are exercised at GREEN on the same code path.
package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// laneCErrorFrameMessage is the exact message C-1 item 5 pins for the
// established-socket close ("type: error, message \"This browser's sign-in
// has ended.\"").
const laneCErrorFrameMessage = "This browser's sign-in has ended."

// laneCStartGatewayWithWS adds the chat and live-browser WebSocket routes to
// the harness gateway (boot registers them on the same mux). It returns the
// restAPI so the rows can wait for socket registration (laneCWaitRegisteredSockets).
func laneCStartGatewayWithWS(t *testing.T, home string, entries []laneCSignInEntry) (*httptest.Server, *restAPI, map[string]*laneCBrowser) {
	t.Helper()
	// Fresh auth limiters, as laneCStartGatewayCfg does (#598 per-test-limiter convention).
	laneCFreshAuthLimiters(t)
	laneCWriteSessionsFile(t, home, laneCUsername, entries)
	cfg := laneCFixtureConfigWithBearer(home)
	// config.json must be on disk before the gateway starts: login (the
	// eviction cause) and change-password read it (BE report 5a-3).
	laneCWriteConfig(t, home, cfg)
	// The live-browser socket is gated by tools.browser.live_view_enabled
	// (browser_ws.go), whose shipped default is true but whose zero value is
	// false — a hand-built fixture struct carries the zero value, so the
	// fixture must set the shipped default explicitly (BE report 5a-3: the
	// live socket otherwise closed at once with 1006).
	cfg.Tools.Browser.LiveViewEnabled = true
	// Same shipped-default-made-explicit reason: the #1302 browser-enabled
	// gate refuses an authenticated dial whose fixture carries the zero value.
	cfg.Tools.Browser.Enabled = true
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
	wsHandler := newWSHandler(msgBus, al, "")
	browserWS := newBrowserWSHandler(al, "")
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	mux.Handle("/api/v1/chat/ws", wsHandler)
	mux.Handle("/api/v1/browser/ws", browserWS)
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	browsers := make(map[string]*laneCBrowser, len(entries))
	for _, e := range entries {
		browsers[e.ID] = laneCBrowserFromEntry(t, srv, e)
	}
	return srv, api, browsers
}

// laneCDialChatSocket dials the chat WebSocket authenticating with the
// browser's session cookie at upgrade (C-1 asyncapi correction).
func laneCDialChatSocket(t *testing.T, srv *httptest.Server, cookieValue string) *websocket.Conn {
	t.Helper()
	return laneCDial(t, srv, "/api/v1/chat/ws", cookieValue, "chat socket")
}

// laneCDialBrowserSocket dials the live-browser WebSocket with the cookie.
func laneCDialBrowserSocket(t *testing.T, srv *httptest.Server, cookieValue string) *websocket.Conn {
	t.Helper()
	return laneCDial(t, srv, "/api/v1/browser/ws", cookieValue, "live-browser socket")
}

// laneCWaitRegisteredSockets waits until the hub has registered at least want
// live sockets for the sign-in id, reading the registry under sockMu with a
// bounded poll, and fails the row with a clear message if the wait times out.
//
// The server answers the WebSocket upgrade first and registers the socket
// afterwards (websocket.go::ServeHTTP), so a row that dials and then fires
// its cause without waiting can race the registration: if the cause wins,
// the just-dialled socket is refused as expired ("Your session expired —
// reload the page to reconnect.") instead of being closed as ended. Every
// row that asserts the close of a dialled socket therefore holds here before
// its cause, so what the row asserts is the close of a REGISTERED socket
// (FR-084, C-1 "Ending is ordered" item 5). The wait is deliberately NOT
// inside the dial helpers: the D-6 row holds registration at its own barrier
// on purpose, and a wait there would hang it.
func laneCWaitRegisteredSockets(t *testing.T, api *restAPI, id string, want int, what string) {
	t.Helper()
	h := api.signIns()
	if h == nil {
		t.Fatalf("%s: the browser sign-in hub is missing — there is no socket registry to wait for", what)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.sockMu.Lock()
		got := len(h.sockets[id])
		h.sockMu.Unlock()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the server registered only %d of the %d expected socket(s) for the "+
				"sign-in within 5 s — the row needs its sockets REGISTERED before the cause, "+
				"otherwise the close it asserts races the registration and the socket is "+
				"refused as expired instead of closed as ended (FR-084, C-1 \"Ending is "+
				"ordered\" item 5)", what, got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func laneCDial(t *testing.T, srv *httptest.Server, path, cookieValue, what string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + path
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	header := http.Header{"Cookie": []string{"omnipus-session=" + cookieValue}}
	conn, resp, err := dialer.Dial(wsURL, header)
	if resp != nil {
		defer resp.Body.Close()
	}
	require.NoError(t, err, "the %s must upgrade with the session cookie", what)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// laneCDrainResult is one drain outcome, with the timeout and the remote
// close kept apart (checker F3): a read deadline firing is NOT a server
// close — a row that proves "the server closed the connection" must fail
// when the server merely keeps a silent connection open.
type laneCDrainResult struct {
	FrameType    string // "error" when an error frame was delivered
	FrameMessage string // the error frame's message
	CloseCode    int    // the close code the server sent (0 when none was delivered)
	ClosedBySrv  bool   // the connection ended by a server close frame or an abnormal transport close
	TimedOut     bool   // the read deadline fired first: the connection was still open
}

// Elapsed reports how long the drain took — the spec's common 15 s bound is
// measured from the end (the cause), so callers pass the moment the cause
// completed and compare this against 15 s.
func (r laneCDrainResult) Elapsed(start time.Time) time.Duration { return time.Since(start) }

// laneCDrainUntilClose reads frames until the connection ends and reports
// what happened: a server close (close frame or abnormal transport close,
// ClosedBySrv) is distinguished from the deadline firing with the
// connection still open (TimedOut, checker F3 — the old helper reported
// both as closed=true, so a kept-open silent connection passed a
// close-required row).
func laneCDrainUntilClose(tb testing.TB, conn *websocket.Conn, within time.Duration) laneCDrainResult {
	tb.Helper()
	var res laneCDrainResult
	deadline := time.Now().Add(within)
	_ = conn.SetReadDeadline(deadline)
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				res.TimedOut = true // the deadline fired: the connection is still open
				return res
			}
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				res.CloseCode = ce.Code
			}
			res.ClosedBySrv = true // close frame or abnormal transport close (1006-shaped)
			return res
		}
		if mt == websocket.TextMessage {
			var m map[string]any
			if jsonErr := json.Unmarshal(data, &m); jsonErr == nil {
				if tp, ok := m["type"].(string); ok && tp == "error" {
					res.FrameType = tp
					res.FrameMessage, _ = m["message"].(string)
				}
			}
		}
	}
}

// laneCRequireServerClose drains conn and requires the server to have
// closed it within the given time of from (the common 15 s bound of C-1
// item 5 / FR-084, measured from the end — not a per-read 18 s allowance),
// with the close code the spec pins.
func laneCRequireServerClose(t *testing.T, conn *websocket.Conn, from time.Time, within time.Duration, code int, what string) laneCDrainResult {
	t.Helper()
	res := laneCDrainUntilClose(t, conn, time.Until(from.Add(within)))
	require.True(t, res.ClosedBySrv, "%s: the server must close the connection within %s of the end; got %s", what, within, res.describe())
	require.LessOrEqual(t, int64(res.Elapsed(from)), int64(within),
		"%s: the close must land within the spec's %s bound (checker F3: one common bound, not sequential allowances)", what, within)
	require.Equal(t, code, res.CloseCode, "%s: the server close carries the spec's close code", what)
	return res
}

// describe renders a drain result for failure messages.
func (r laneCDrainResult) describe() string {
	switch {
	case r.TimedOut:
		return "the read deadline fired with the connection still open"
	case r.ClosedBySrv:
		return fmt.Sprintf("closed by the server (code %d)", r.CloseCode)
	default:
		return "no outcome"
	}
}

// TestBrowserSessions_EndClosesWebSockets — order 13.
func TestBrowserSessions_EndClosesWebSockets(t *testing.T) {
	const within15s = 15 * time.Second

	causes := []struct {
		name  string
		force func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser)
	}{
		{"End from browser A", func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser) {
			res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusNoContent, "End from A ends B's sign-in")
		}},
		{"Sign out other browsers from A", func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser) {
			res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusOK, "Sign out other browsers from A")
		}},
		{"Sign out on B", func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser) {
			res := browsers["bbbbbbbbbbbbbbbb"].do(http.MethodPost, "/api/v1/auth/logout", nil, true)
			defer res.Body.Close()
			// 204 is the unchanged logout contract (contracts/openapi.yaml
			// /auth/logout; BE report 5b: the row expected 200).
			laneCRequireStatus(t, res, http.StatusNoContent, "Sign out on B")
		}},
		{"password change on A", func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser) {
			res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/auth/change-password",
				map[string]any{"current_password": laneCPassword, "new_password": "NewPass456!"}, true)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusOK, "password change on A")
		}},
		{"eviction by an 11th sign-in", func(t *testing.T, srv *httptest.Server, browsers map[string]*laneCBrowser) {
			// B's mint time is older, so B is the one used longest ago.
			laneCLogin(t, srv)
		}},
		{"expiry at 24 h", nil}, // no route call: the fixture sign-in expires seconds after the start
	}

	for _, c := range causes {
		t.Run("cause: "+c.name, func(t *testing.T) {
			// B's fixture sign-in sits 5 s before its 24-hour mark so the
			// expiry cause fires shortly after the socket opens; the other
			// causes end it earlier than that.
			home := t.TempDir()
			entries := []laneCSignInEntry{
				laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
				laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-24*time.Hour+5*time.Second).UTC(), "Safari on iPadOS", "tablet"),
			}
			srv, api, browsers := laneCStartGatewayWithWS(t, home, entries)

			chat := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
			live := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
			laneCWaitRegisteredSockets(t, api, "bbbbbbbbbbbbbbbb", 2, "B's chat and live-browser sockets")

			if c.force != nil {
				c.force(t, srv, browsers)
			}
			// The common 15 s bound is measured from the moment the cause
			// completed (checker F3): BOTH sockets must be closed within 15 s
			// of the end — not a sequential 18 s allowance per read.
			endAt := time.Now()
			bound := within15s
			if c.force == nil {
				// The expiry cause's "end" is the sign-in crossing its 24-hour
				// mark during the drain (the fixture seeds it 5 s before the
				// mark); the 15 s bound runs from that unobservable moment, so
				// the row's bound carries the 5 s seeding margin on top.
				bound = within15s + 5*time.Second
			}

			// The error frame precedes the close on EVERY cause (C-1 item 5:
			// "error frame + close 1008 through the socket's own writer") —
			// expiry included (checker F3: the expiry row omits it no longer;
			// an expiry is a way a sign-in ends).
			chatRes := laneCRequireServerClose(t, chat, endAt, bound, 1008, c.name+": the chat socket")
			require.Equal(t, "error", chatRes.FrameType,
				"%s: the chat socket receives the error frame through its own writer first", c.name)
			require.Equal(t, laneCErrorFrameMessage, chatRes.FrameMessage,
				"%s: the error frame carries the C-1 item 5 message", c.name)

			laneCRequireServerClose(t, live, endAt, bound, 1008, c.name+": the live-browser socket")
		})
	}

	t.Run("five sockets of B close within 15 s; a socket of A stays open", func(t *testing.T) {
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, api, browsers := laneCStartGatewayWithWS(t, home, entries)

		chat1 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		chat2 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		chat3 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		live1 := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		live2 := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		aChat := laneCDialChatSocket(t, srv, browsers["aaaaaaaaaaaaaaaa"].session)
		laneCWaitRegisteredSockets(t, api, "bbbbbbbbbbbbbbbb", 5, "the five sockets of B")
		laneCWaitRegisteredSockets(t, api, "aaaaaaaaaaaaaaaa", 1, "the socket of A")

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A")
		endAt := time.Now()

		for i, conn := range []*websocket.Conn{chat1, chat2, chat3, live1, live2} {
			laneCRequireServerClose(t, conn, endAt, within15s, 1008,
				fmt.Sprintf("socket %d of B", i+1))
		}
		// A's socket stays open — observed POSITIVELY (checker F3): a control
		// ping A sends after B's end is accepted by the still-open connection,
		// and the next read ends only by the deadline (no close frame, no
		// transport close). The old check (close code != 1008) was also
		// satisfied by an abnormal close of A's own socket.
		require.NoError(t, aChat.WriteControl(websocket.PingMessage, nil, time.Now().Add(2*time.Second)),
			"A's socket must still accept frames after B's end")
		aRes := laneCDrainUntilClose(t, aChat, 1200*time.Millisecond)
		require.True(t, aRes.TimedOut,
			"A's socket is still open after B's end (no close, no transport close): %s", aRes.describe())
		require.NotEqual(t, 1008, aRes.CloseCode, "a socket of A must never be closed by B's end")
	})

	t.Run("a chat socket whose peer never reads — the close lands within 15 s and the client reads the buffered frames (no real write stall is creatable test-side)", func(t *testing.T) {
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, api, browsers := laneCStartGatewayWithWS(t, home, entries)

		// This row does NOT create a stalled or blocked write and claims no
		// such thing: the kernel receive buffer is shrunk best-effort
		// (SetReadBuffer 4096), but Linux rmem_min ≈ 208 KiB still swallows
		// the ~150-byte end frames, so the sender never blocks — a genuinely
		// stalled write is not reachable from the test side without a product
		// seam (named gap in the author's addendum). What the row proves is
		// the spec's externally observable contract for a peer that never
		// reads: the close lands within 15 s of the end (measured), the
		// buffered error frame and 1008 are what the client finally reads,
		// and the reconnect is refused with 1008.
		stalled := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		if tc, ok := stalled.UnderlyingConn().(*net.TCPConn); ok {
			_ = tc.SetReadBuffer(4096)
		}
		laneCWaitRegisteredSockets(t, api, "bbbbbbbbbbbbbbbb", 1, "the stalled connection")

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A with B's peer stalled")
		endAt := time.Now()

		// The buffered frames are the spec's close choreography, delivered
		// when the client finally reads: error frame first, then 1008.
		stalledRes := laneCRequireServerClose(t, stalled, endAt, within15s, 1008, "the stalled connection")
		require.Equal(t, "error", stalledRes.FrameType,
			"the stalled connection's buffered error frame carries the C-1 item 5 message")
		require.Equal(t, laneCErrorFrameMessage, stalledRes.FrameMessage,
			"the stalled connection receives the same error frame a reading peer gets")

		laneCDialAfterEnd(t, srv, "/api/v1/chat/ws", browsers["bbbbbbbbbbbbbbbb"].session, "chat socket")
	})

	t.Run("the file write held at a test barrier — close still within 15 s (FR-099 barrier hook)", func(t *testing.T) {
		if laneCBrowserSessionsWriteBarrierSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-barrier seam for browser_sessions.json not implemented on release - spec FR-099 (a second hook holds a write at a barrier), order 13, Scenario Outline: An established socket is closed through its own writer")
		}
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, api, browsers := laneCStartGatewayWithWS(t, home, entries)
		chat := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		laneCWaitRegisteredSockets(t, api, "bbbbbbbbbbbbbbbb", 1, "the chat socket held at the file-write barrier")

		armed := make(chan struct{})
		resume := make(chan struct{})
		stop := laneCBrowserSessionsWriteBarrierSeam(func() <-chan struct{} {
			close(armed)
			return resume
		})
		t.Cleanup(stop)

		// A ends B; the End reaches its file write and holds at the barrier.
		endStatus := make(chan int, 1)
		go func() {
			res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
			defer res.Body.Close()
			endStatus <- res.StatusCode
		}()
		select {
		case <-armed:
		case <-time.After(10 * time.Second):
			t.Fatal("the End's file write never reached the test barrier")
		}
		endAt := time.Now()

		// The connection is closed by 15 s WHILE the write is still held
		// (resume has not been closed): the close never waits for the write.
		laneCRequireServerClose(t, chat, endAt, within15s, 1008,
			"B's chat socket with the file write held at the barrier")

		// The End answers only after the write: it must not have answered
		// while the barrier held.
		select {
		case code := <-endStatus:
			t.Fatalf("the End answered %d while its file write was still held at the barrier", code)
		default:
		}
		close(resume)

		require.Equal(t, http.StatusNoContent, <-endStatus,
			"the End answers 204 only after the released write completed (order 13)")
	})

	t.Run("lock hooks: no session-registry-lock acquisition on socket-I/O goroutines", func(t *testing.T) {
		if laneCRegistryLockHookSeam == nil {
			t.Fatal("BLOCKED: the FR-091 lock-hook instrument (lock hooks record every registry-lock acquisition with its goroutine) not implemented on release - spec Scenario Outline: An established socket is closed through its own writer, order 13, Chief Architect checkpoint-1 R4-MAJ-001")
		}
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, api, browsers := laneCStartGatewayWithWS(t, home, entries)
		chatB := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		liveB := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		laneCWaitRegisteredSockets(t, api, "bbbbbbbbbbbbbbbb", 2, "B's sockets with the lock hooks recording")

		var mu sync.Mutex
		var goroutines []string
		var sites []string
		stop := laneCRegistryLockHookSeam(func(goroutine, site string) {
			mu.Lock()
			defer mu.Unlock()
			goroutines = append(goroutines, goroutine)
			sites = append(sites, site)
		})
		t.Cleanup(stop)

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A while the hooks record")
		endAt := time.Now()
		for i, conn := range []*websocket.Conn{chatB, liveB} {
			laneCRequireServerClose(t, conn, endAt, within15s, 1008,
				fmt.Sprintf("socket %d of B (hooks recording)", i+1))
		}
		stop()

		// Instrument sanity (the check must be able to see a failure): the end
		// itself takes the registry lock, so the hooks must have recorded
		// something; an empty record would void the oracle below.
		mu.Lock()
		defer mu.Unlock()
		require.NotEmpty(t, goroutines,
			"the lock hooks recorded nothing — the instrument did not run, so the oracle below is void")
		for i, goroutine := range goroutines {
			require.NotEqual(t, "socket-io", goroutine,
				"no registry-lock acquisition may happen on a socket-I/O goroutine (FR-091); site %s", sites[i])
		}
		// The race half of the same oracle (no write to B's connection outside
		// its writer goroutine) runs under the job's go test -race -count=3.
	})
}

// laneCDialAfterEnd dials path with an ended sign-in's cookie: the upgrade
// MUST succeed and the upgraded connection MUST then be closed with 1008
// (FR-084: every reconnect of an ended sign-in is upgraded and refused with
// 1008, never an HTTP refusal before the upgrade). A dial error, a non-101
// answer (401, 500) or a transport failure fails the row — checker F4: the
// old helper returned successfully on a dial error with a nil response and
// accepted any non-401 HTTP answer.
func laneCDialAfterEnd(t *testing.T, srv *httptest.Server, path, cookieValue, what string) {
	t.Helper()
	require.NoError(t, laneCTryDialAfterEnd(t, srv, path, cookieValue),
		what+": a reconnect of an ended sign-in must upgrade and then close with 1008 (FR-084)")
}

// laneCTryDialAfterEnd is laneCDialAfterEnd's outcome-returning form, so the
// failure controls can prove the check rejects 500s and transport failures
// without failing a passing row (checker F4).
func laneCTryDialAfterEnd(tb testing.TB, srv *httptest.Server, path, cookieValue string) error {
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + path
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	header := http.Header{"Cookie": []string{"omnipus-session=" + cookieValue}}
	conn, resp, err := dialer.Dial(wsURL, header)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		return fmt.Errorf("the upgrade must succeed (FR-084: never an HTTP refusal before the upgrade); got a dial error, HTTP %d", status)
	}
	defer func() { _ = conn.Close() }()
	res := laneCDrainUntilClose(tb, conn, 5*time.Second)
	if !res.ClosedBySrv {
		return fmt.Errorf("the upgraded connection must be closed by the server (FR-084); got %s", res.describe())
	}
	if res.CloseCode != 1008 {
		return fmt.Errorf("the refusal must close with 1008 (FR-084); got %d", res.CloseCode)
	}
	return nil
}

// TestBrowserSessions_AdmissionAfterEndRefused — order 14, FR-095: a socket
// registration that authenticated before the end re-checks the published set
// under the socket registry's own lock and is refused if the id is ended.
func TestBrowserSessions_AdmissionAfterEndRefused(t *testing.T) {
	t.Run("a socket opened after the end is upgraded and refused with 1008", func(t *testing.T) {
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, _, browsers := laneCStartGatewayWithWS(t, home, entries)

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A")

		laneCDialAfterEnd(t, srv, "/api/v1/chat/ws", browsers["bbbbbbbbbbbbbbbb"].session, "chat socket")
		laneCDialAfterEnd(t, srv, "/api/v1/browser/ws", browsers["bbbbbbbbbbbbbbbb"].session, "live-browser socket")
	})

	t.Run("D-6 row 9: expiry passing between authentication and registration (barrier)", func(t *testing.T) {
		if laneCSocketRegistrationBarrierSeam == nil {
			t.Fatal("BLOCKED: the socket registration-barrier seam (paused after authentication, before registration) not implemented on release - spec D-6 row 9 / FR-095")
		}
		home := t.TempDir()
		// B's sign-in is 24 h minus 1.2 s old: it passes authentication, and
		// the 1.2 s the barrier holds it crosses the 24-hour mark before the
		// registration resumes (the row's "23 h 59 m 59 s at auth start, 24 h
		// at registration (barrier)").
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-(24*time.Hour - 1200*time.Millisecond)).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, _, browsers := laneCStartGatewayWithWS(t, home, entries)

		armed := make(chan struct{})
		resume := make(chan struct{})
		stop := laneCSocketRegistrationBarrierSeam("/api/v1/chat/ws", func() <-chan struct{} {
			close(armed)
			return resume
		})
		t.Cleanup(stop)

		chat := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		select {
		case <-armed:
		case <-time.After(10 * time.Second):
			t.Fatal("the chat upgrade never reached the registration barrier")
		}

		// The clock passes 24 h while the registration is paused.
		time.AfterFunc(1200*time.Millisecond, func() { close(resume) })

		res := laneCDrainUntilClose(t, chat, 10*time.Second)
		require.True(t, res.ClosedBySrv,
			"D-6 row 9: the sign-in that expired between authentication and registration is refused at registration (the row pins the refusal, not the close code); got %s", res.describe())
	})

	t.Run("failure controls: a 500 and dead transports fail the reconnect check (checker F4)", func(t *testing.T) {
		// A socket path that answers 500: the upgrade never happens, so the
		// check must fail naming the HTTP status — the old helper accepted
		// any non-401 answer.
		srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv500.Close)
		err500 := laneCTryDialAfterEnd(t, srv500, "/api/v1/chat/ws", "irrelevant-cookie")
		require.Error(t, err500, "a 500 instead of the upgrade must fail the reconnect check")
		require.Contains(t, err500.Error(), "HTTP 500")

		// A server that accepts the TCP connection and drops it without any
		// WebSocket handshake: the transport failure must fail the check.
		srvDrop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
		}))
		t.Cleanup(srvDrop.Close)
		require.Error(t, laneCTryDialAfterEnd(t, srvDrop, "/api/v1/chat/ws", "irrelevant-cookie"),
			"a dropped connection instead of the upgrade must fail the reconnect check")

		// A refused transport (no server listening) fails too.
		srvGone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		srvGone.Close()
		require.Error(t, laneCTryDialAfterEnd(t, srvGone, "/api/v1/chat/ws", "irrelevant-cookie"),
			"a refused transport must fail the reconnect check")
	})
}
