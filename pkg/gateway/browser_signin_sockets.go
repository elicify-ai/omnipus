package gateway

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// Socket side of an ended browser sign-in (#1096, signed-in-browsers-spec.md
// C-1 "Ending is ordered" item 5, FR-084).

const (
	// signInEndedMessage is the ErrorFrame text when a sign-in ends.
	signInEndedMessage = "This browser's sign-in has ended."
	// signInEndedCloseReason is the 1008 close reason.
	signInEndedCloseReason = "sign-in ended"
	// signInCloseBound is the latest moment, after the end, the writer may
	// still write (15 s promise of FR-084).
	signInCloseBound = 15 * time.Second
)

// signInEndedRefusal refuses a handshake whose sign-in ended between
// authentication and registration (FR-095): upgraded, then ErrorFrame and
// 1008 through refuseWSAuth, never an HTTP 401.
var signInEndedRefusal = wsAuthRefusal{
	userMessage: signInEndedMessage,
	closeReason: signInEndedCloseReason,
	code:        "browser_sign_in_ended",
}

// writeSignInEnded is run by a socket's own writer goroutine when it reads
// its terminal request: the generated ErrorFrame, then close 1008, each
// with the usual per-write deadline but never later than 15 s after the
// moment of ending; then the network connection is closed.
func writeSignInEnded(conn *websocket.Conn, endedAt time.Time) {
	deadline := time.Now().Add(wsWriteWait)
	if bound := endedAt.Add(signInCloseBound); bound.Before(deadline) {
		deadline = bound
	}
	defer func() {
		if err := conn.Close(); err != nil {
			slog.Debug("ws: close after sign-in end failed", "error", err)
		}
	}()
	data, err := json.Marshal(generated.ErrorFrame{
		Type:    string(generated.WsFrameTypeError),
		Message: signInEndedMessage,
	})
	if err != nil {
		slog.Error("ws: marshal sign-in ended frame failed", "error", err)
		return
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return
	}
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		slog.Debug("ws: sign-in ended frame not delivered", "error", err)
		return
	}
	if err := conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, signInEndedCloseReason), deadline); err != nil {
		slog.Debug("ws: sign-in ended close not delivered", "error", err)
	}
}

// signInCookieRefused reports a handshake whose well-formed browser sign-in
// cookie did not authenticate (ended, expired or unknown). FR-084: every
// reconnect of an ended sign-in is upgraded and refused with 1008 at once,
// not held for an auth frame. A legacy-shaped cookie keeps the old path.
func signInCookieRefused(r *http.Request) bool {
	c, err := r.Cookie(middleware.SessionCookieName)
	if err != nil {
		return false
	}
	_, _, ok := browsersession.SplitCookie(c.Value)
	return ok
}
