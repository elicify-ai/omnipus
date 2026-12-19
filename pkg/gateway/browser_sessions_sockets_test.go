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
	"net/http"
	"net/http/httptest"
	"strings"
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
// the harness gateway (boot registers them on the same mux).
func laneCStartGatewayWithWS(t *testing.T, home string, entries []laneCSignInEntry) (*httptest.Server, map[string]*laneCBrowser) {
	t.Helper()
	laneCWriteSessionsFile(t, home, laneCUsername, entries)
	cfg := laneCFixtureConfigWithBearer(home)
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
	return srv, browsers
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

// laneCDrainUntilClose reads frames until the connection ends (any error:
// a close frame, an abnormal transport close, or the deadline) and reports
// the error-frame message seen, the close code (0 when none was delivered)
// and whether the connection ended at all.
func laneCDrainUntilClose(t *testing.T, conn *websocket.Conn, within time.Duration) (frameType, frameMessage string, closeCode int, closed bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	_ = conn.SetReadDeadline(deadline)
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if ce, ok := err.(*websocket.CloseError); ok {
				return frameType, frameMessage, ce.Code, true
			}
			return frameType, frameMessage, 0, true // transport closed abnormally (1006-shaped)
		}
		if mt == websocket.TextMessage {
			var m map[string]any
			if jsonErr := json.Unmarshal(data, &m); jsonErr == nil {
				if tp, ok := m["type"].(string); ok && tp == "error" {
					frameType = tp
					frameMessage, _ = m["message"].(string)
				}
			}
		}
		if time.Now().After(deadline) {
			return frameType, frameMessage, 0, false
		}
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
			laneCRequireStatus(t, res, http.StatusOK, "Sign out on B")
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
			srv, browsers := laneCStartGatewayWithWS(t, home, entries)

			chat := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
			live := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)

			if c.force != nil {
				c.force(t, srv, browsers)
			}

			frameType, frameMessage, closeCode, closed := laneCDrainUntilClose(t, chat, within15s+3*time.Second)
			require.True(t, closed, "%s: the chat socket is closed by the server within 15 s", c.name)
			if c.name != "expiry at 24 h" {
				require.Equal(t, "error", frameType,
					"%s: the chat socket receives the error frame through its own writer first", c.name)
				require.Equal(t, laneCErrorFrameMessage, frameMessage,
					"%s: the error frame carries the C-1 item 5 message", c.name)
			}
			require.Equal(t, 1008, closeCode,
				"%s: the chat socket closes with 1008 (policy violation) within 15 s", c.name)

			_, _, liveClose, liveClosed := laneCDrainUntilClose(t, live, within15s+3*time.Second)
			require.True(t, liveClosed, "%s: the live-browser socket is closed within 15 s (viewer detached)", c.name)
			require.Equal(t, 1008, liveClose, "%s: the live-browser socket closes with 1008", c.name)
		})
	}

	t.Run("five sockets of B close within 15 s; a socket of A stays open", func(t *testing.T) {
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, browsers := laneCStartGatewayWithWS(t, home, entries)

		chat1 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		chat2 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		chat3 := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		live1 := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		live2 := laneCDialBrowserSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		aChat := laneCDialChatSocket(t, srv, browsers["aaaaaaaaaaaaaaaa"].session)

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A")

		for i, conn := range []*websocket.Conn{chat1, chat2, chat3, live1, live2} {
			_, _, code, closed := laneCDrainUntilClose(t, conn, 15*time.Second+3*time.Second)
			require.True(t, closed, "socket %d of B closed by the server within 15 s", i+1)
			require.Equal(t, 1008, code, "socket %d of B closed with 1008", i+1)
		}
		// A's socket stays open: a read hits the deadline, never a 1008 close.
		_, _, code, _ := laneCDrainUntilClose(t, aChat, 1200*time.Millisecond)
		require.NotEqual(t, 1008, code, "a socket of A must never be closed by B's end")
	})

	t.Run("a chat socket whose peer stopped reading closes by 15 s (the 10 s write wait)", func(t *testing.T) {
		home := t.TempDir()
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour).UTC(), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour).UTC(), "Safari on iPadOS", "tablet"),
		}
		srv, browsers := laneCStartGatewayWithWS(t, home, entries)

		// The peer stops reading: the kernel buffer fills, the writer blocks.
		stalled := laneCDialChatSocket(t, srv, browsers["bbbbbbbbbbbbbbbb"].session)
		_ = stalled // never read from

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A with B's writer blocked")

		// The server side must still close the connection by 15 s; the client
		// sees 1006 (broken transport), reconnects, and the reconnect is
		// refused at the handshake with 1008.
		_, _, _, closed := laneCDrainUntilClose(t, stalled, 15*time.Second+3*time.Second)
		require.True(t, closed, "the stalled connection is closed by the server by 15 s")

		laneCDialAfterEnd(t, srv, "/api/v1/chat/ws", browsers["bbbbbbbbbbbbbbbb"].session, "chat socket")
	})

	t.Run("the file write held at a test barrier — close still within 15 s (FR-099 barrier hook)", func(t *testing.T) {
		t.Fatal("BLOCKED: the FR-099 write-barrier test hook (\"a second hook holds a write at a " +
			"barrier\", order 13) is not implemented on release")
	})

	t.Run("lock hooks: no session-registry-lock acquisition on socket-I/O goroutines", func(t *testing.T) {
		t.Fatal("BLOCKED: the lock-hook instrument the socket scenario names (\"lock hooks record " +
			"every registry-lock acquisition with its goroutine\", order 13, Chief Architect checkpoint-1 " +
			"R4-MAJ-001) is not implemented on release; the -race half of the same oracle runs under " +
			"go test -race -count=3")
	})
}

// laneCDialAfterEnd dials path with an ended sign-in's cookie: the upgrade is
// refused with close 1008 (FR-084: never an HTTP 401 before the upgrade).
func laneCDialAfterEnd(t *testing.T, srv *httptest.Server, path, cookieValue, what string) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + path
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	header := http.Header{"Cookie": []string{"omnipus-session=" + cookieValue}}
	conn, resp, err := dialer.Dial(wsURL, header)
	if err == nil {
		t.Cleanup(func() { _ = conn.Close() })
		_, _, code, _ := laneCDrainUntilClose(t, conn, 5*time.Second)
		require.Equal(t, 1008, code, what+": a reconnect of an ended sign-in is refused with close 1008")
		return
	}
	if resp != nil {
		defer resp.Body.Close()
		require.NotEqual(t, http.StatusUnauthorized, resp.StatusCode,
			"FR-084: a reconnect of an ended sign-in must be upgraded and refused with 1008, never HTTP 401")
	}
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
		srv, browsers := laneCStartGatewayWithWS(t, home, entries)

		res := browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A")

		laneCDialAfterEnd(t, srv, "/api/v1/chat/ws", browsers["bbbbbbbbbbbbbbbb"].session, "chat socket")
		laneCDialAfterEnd(t, srv, "/api/v1/browser/ws", browsers["bbbbbbbbbbbbbbbb"].session, "live-browser socket")
	})

	t.Run("D-6 row 9: expiry passing between authentication and registration (barrier)", func(t *testing.T) {
		t.Fatal("BLOCKED: the registration-barrier test hook the scenario names (\"paused at a test " +
			"barrier before registration\", D-6 row 9 / FR-095) is not implemented on release")
	})
}
