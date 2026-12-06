// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — orders 13 and 14:
// TestBrowserSessions_EndClosesWebSockets (-race -count=3) and
// TestBrowserSessions_AdmissionAfterEndRefused.
//
// RED author: qa-lead. Oracles: the scenario outline "An established socket
// is closed through its own writer, within 15 s" (time zero is the moment
// B's id is marked ended; the ErrorFrame has `type: error` and the message
// "This browser's sign-in has ended."; close 1008 reason "sign-in ended";
// "closed within 15 s" everywhere per CA checkpoint 1), the scenario outline
// "Every way a sign-in ends closes its live connections" (six causes),
// "Ending a sign-in closes its live connection" (the reconnect is upgraded
// and refused with 1008 again), the scenario "A socket registration racing
// the end is refused", FR-084, FR-095. Expected outcomes come from the
// scenarios, never from the code.
//
// Wiring: the two handlers are constructed and registered exactly as
// gateway_boot.go wires them (newWSHandler at /api/v1/chat/ws,
// newBrowserWSHandler at /api/v1/browser/ws). How the session store's end
// path reaches their registries is the GREEN implementation's own wiring
// decision — this test deliberately does not guess it, so on the pre-#1096
// base nothing links and an ended sign-in's socket stays open: that
// staying-open is this file's RED.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// bsCloseWindow is the checkpoint-1 promise: the server closes every socket
// of the ended sign-in within 15 s of the moment of ending (10 s write wait
// + the 1 s expiry check, with margin). Every wait in this file uses it —
// never a sleep as the only oracle.
const bsCloseWindow = 15 * time.Second

// bsWireWSHandlers constructs and registers the two production WS handlers
// the way gateway_boot.go registers them.
func bsWireWSHandlers(t *testing.T, f *bsFixture) {
	t.Helper()
	ws := newWSHandler(bus.NewMessageBus(), f.api.agentLoop, f.api.allowedOrigin)
	ws.home = f.home
	bw := newBrowserWSHandler(f.api.agentLoop, f.api.allowedOrigin)
	f.mux.Handle("/api/v1/chat/ws", ws)
	f.mux.Handle("/api/v1/browser/ws", bw)
}

// bsDialChatWS opens a chat WebSocket with jar's cookie through the live
// server, requiring the upgrade to succeed.
func bsDialChatWS(t *testing.T, f *bsFixture, jar *bsJar) *websocket.Conn {
	t.Helper()
	base := f.serve()
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	hdr := http.Header{}
	hdr.Set("Origin", f.api.allowedOrigin)
	hdr.Set("Cookie", jar.cookieHeader())
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/v1/chat/ws", hdr)
	if resp != nil {
		defer resp.Body.Close()
	}
	require.NoError(t, err, "the chat WebSocket upgrade must succeed")
	return conn
}

// bsDialBrowserWS opens the live-browser WebSocket with jar's cookie.
func bsDialBrowserWS(t *testing.T, f *bsFixture, jar *bsJar) *websocket.Conn {
	t.Helper()
	base := f.serve()
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	hdr := http.Header{}
	hdr.Set("Origin", f.api.allowedOrigin)
	hdr.Set("Cookie", jar.cookieHeader())
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/v1/browser/ws", hdr)
	if resp != nil {
		defer resp.Body.Close()
	}
	require.NoError(t, err, "the live-browser WebSocket upgrade must succeed")
	return conn
}

// bsReadUntilClose reads frames until the connection closes and returns the
// error-frame message (empty when none arrived) and the close code. Fails
// the test when the close does not arrive within deadline.
func bsReadUntilClose(t *testing.T, conn *websocket.Conn, deadline time.Duration) (string, int) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(deadline))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	errMessage := ""
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if ce, ok := err.(*websocket.CloseError); ok {
				return errMessage, ce.Code
			}
			require.Fail(t, "the socket closed without a WebSocket close frame",
				"error: %v (wanted a close frame with code 1008 within %s)", err, deadline)
		}
		var frame struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &frame) == nil && frame.Type == "error" {
			errMessage = frame.Message
		}
	}
}

// bsAssertStillOpen proves a socket is STILL open: within 2 s the socket
// either delivers a frame (open) or hits the read deadline (open, quiet).
// A socket closed by the peer errors AT ONCE with a close/EOF error, never a
// timeout — so a timeout is the pass.
func bsAssertStillOpen(t *testing.T, conn *websocket.Conn, what string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err := conn.ReadMessage()
	if err == nil {
		return // a frame arrived: the socket is open
	}
	require.Contains(t, err.Error(), "i/o timeout",
		"%s closed unexpectedly (a closed socket answers at once, a live quiet one times out)", what)
	_ = conn.SetReadDeadline(time.Time{}) // clear the deadline for later reads
}

// TestBrowserSessions_EndClosesWebSockets drives every cause that ends B's
// sign-in and requires B's open sockets to close within 15 s, each with the
// error frame and 1008 written by its own writer, while A's socket stays
// open. Run with `-race -count=3` (the writer-ownership oracle: no write to
// B's connection happens outside its writer goroutine).
func TestBrowserSessions_EndClosesWebSockets(t *testing.T) {
	newWiredFixture := func(t *testing.T) (*bsFixture, *bsJar, *websocket.Conn, *websocket.Conn, *bsJar, *websocket.Conn) {
		t.Helper()
		f := newBSFixture(t)
		bsWireWSHandlers(t, f)
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		// Precondition sockets: B's chat + live-browser sockets, A's chat.
		bChat := bsDialChatWS(t, f, b)
		bLive := bsDialBrowserWS(t, f, b)
		aChat := bsDialChatWS(t, f, a)
		return f, a, bChat, bLive, b, aChat
	}

	endB := func(t *testing.T, f *bsFixture, a, b *bsJar) {
		t.Helper()
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code,
			"A ends B (204)")
	}

	causes := []struct {
		name string
		fire func(t *testing.T, f *bsFixture, a, b *bsJar)
	}{
		{
			name: "End from browser A",
			fire: endB,
		},
		{
			name: "Sign out other browsers from A",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar) {
				require.Equal(t, http.StatusOK,
					f.do(http.MethodPost, bsOthersPath, a, "", nil, true).Code)
			},
		},
		{
			name: "Sign out on B",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar) {
				require.Equal(t, http.StatusNoContent,
					f.do(http.MethodPost, "/api/v1/auth/logout", b, "", nil, true).Code)
			},
		},
		{
			name: "password change on A",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar) {
				t.Cleanup(config.SetEdition(config.EditionCore)) // local mode, pinned
				require.Equal(t, http.StatusOK,
					f.do(http.MethodPost, "/api/v1/auth/change-password", a,
						`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true).Code)
			},
		},
		{
			name: "eviction by an 11th sign-in",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar) {
				// B signed in before A, so B holds the oldest use; the 11th
				// sign-in evicts exactly B.
				for i := 0; i < 9; i++ {
					rec := f.tryLogin(bsUsername, bsPassword, "evict-filler/1.0")
					require.Equal(t, http.StatusOK, rec.Code)
				}
				eleventh := f.login("")
				bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false),
					"the 11th sign-in is live")
			},
		},
	}

	for _, cause := range causes {
		t.Run(cause.name, func(t *testing.T) {
			f, a, bChat, bLive, b, aChat := newWiredFixture(t)
			bsAssertStillOpen(t, bChat, "instrument: B's chat socket before the end")

			cause.fire(t, f, a, b) // time zero is inside: the moment B's id is marked ended

			// Both of B's sockets close within 15 s, each with the error frame
			// and 1008 sent by its own writer.
			msg, code := bsReadUntilClose(t, bChat, bsCloseWindow)
			require.Equal(t, 1008, code, "the chat socket closes with 1008 (reason \"sign-in ended\")")
			require.Equal(t, "This browser's sign-in has ended.", msg,
				"the ErrorFrame carries the spec's message (C-1 item 5)")
			_, code = bsReadUntilClose(t, bLive, bsCloseWindow)
			require.Equal(t, 1008, code, "the live-browser socket closes with 1008 too")

			// A's socket stays open (the five-sockets example, control side).
			bsAssertStillOpen(t, aChat, "A's chat socket after B's end")

			// B's reconnect is upgraded and refused with 1008 again.
			reconnect := bsDialChatWS(t, f, b)
			_, code = bsReadUntilClose(t, reconnect, bsCloseWindow)
			require.Equal(t, 1008, code, "the reconnect is refused at the handshake with 1008")
		})
	}

	// The remaining example rows need seams nothing on origin provides. Each
	// stays loud: required by the scenario outline's examples / order 13.
	t.Run("a chat socket whose peer stopped reading", func(t *testing.T) {
		t.Fatal("BLOCKED: controllable large-reply seam (fill the socket buffer deterministically) not implemented — " +
			"required by the blocked-writer row of 'An established socket is closed through its own writer' (order 13)")
	})
	t.Run("the file write held at a test barrier for 30 s", func(t *testing.T) {
		t.Fatal("BLOCKED: write-failure/barrier seam holding browser_sessions.json's write for 30 s not implemented — " +
			"required by the file-write-barrier row (the connection closes by 15 s while the write is held; order 13)")
	})
	t.Run("a chat socket with a ping in progress", func(t *testing.T) {
		t.Fatal("BLOCKED: ping-timing seam (hold a ping mid-flight) not implemented — " +
			"required by the ping-in-progress row (order 13)")
	})
	t.Run("a live-browser socket with a full 64-frame send buffer", func(t *testing.T) {
		t.Fatal("BLOCKED: controllable frame-source seam (queue 64 frames while the reader pauses) not implemented — " +
			"required by the full-buffer row (the terminal request still goes first; order 13)")
	})
	t.Run("expiry at 24 h closes an idle socket", func(t *testing.T) {
		t.Fatal("BLOCKED: controlled-clock seam for the sign-in store not implemented — " +
			"required by the expiry cause and 'Expiry closes an idle socket without a new request' (order 13)")
	})
	// The checkpoint-1 lock oracle, via the seam the backend announced:
	// middleware.SetBrowserSessionRegistryLockHookForTest(fn func()) (restore func())
	// records every registry-lock acquisition with its goroutine; the
	// assertion is that no socket-I/O goroutine holds or acquires it, on this
	// file's whole close matrix.
	t.Run("lock hooks: no registry-lock acquisition on socket-I/O goroutines", func(t *testing.T) {
		t.Fatal("BLOCKED: middleware.SetBrowserSessionRegistryLockHookForTest not implemented (announced by team-lead, not on origin) — " +
			"required by 'no write to B's connection happened outside its writer goroutine' and the lock-hooks oracle (order 13)")
	})
	t.Run("an agent's running turn continues when its viewer is ended", func(t *testing.T) {
		t.Fatal("BLOCKED: controllable mid-turn agent seam (a real streaming turn in the fixture) not implemented — " +
			"required by the scenario 'An agent's running turn continues when its viewer is ended' (order 13)")
	})
}

// TestBrowserSessions_AdmissionAfterEndRefused is order 14: a socket
// registration racing the end is refused. The scenario's Given pauses the
// upgrade AFTER authentication and BEFORE registration — a barrier inside
// the handler no HTTP-level lever can produce.
func TestBrowserSessions_AdmissionAfterEndRefused(t *testing.T) {
	t.Fatal("BLOCKED: registration barrier seam (pause a WS upgrade between authentication and registration) not implemented — " +
		"required by the scenario 'A socket registration racing the end is refused' / FR-095 (order 14)")
}
