// cancel_latch_expired_notice_test.go — shared helpers for the cancel-latch
// notice tests, which live in websocket_cancel_test.go (brief 11 W8: the
// honest latch-expiry carrier is the §11.2 system line since D68 — see
// TestHandleCancel_LatchExpiredUnfired_SendsHonestErrorFrame there, and its
// over-signaling guard TestHandleCancel_FiredImmediately_NoLatchExpiredFalse
// Alarm). This file holds the shared fixture user, the frame projection, the
// whole-window frame reader (with the sticky-read-error rationale) and the
// false-alarm phrase constant the over-signaling guard asserts against.
//
// History: through landing 1 the honest expiry rode a stop_notice centre
// entry ("did not take effect", CA ruling on D68 §1.6 Out); landing 2 moved
// it to the chat system line and the centre-entry pins were reconciled.
package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// configureStopNoticeTestUser makes the live socket authenticate a named
// recipient through the real auth path instead of anonymous development bypass.
func configureStopNoticeTestUser(t *testing.T, h *WSHandler) {
	t.Helper()
	h.agentLoop.GetConfig().Gateway.Users = []config.UserConfig{{Username: "stop-notice-test-user", TokenHash: mustBcryptHash(t, "dev-token")}}
	h.notifStore = notifications.NewStore(t.TempDir())
}

// genericWSTestFrame decodes the union of fields this file's assertions need
// across multiple frame types (cancel_stage's "stage", error's "message",
// every frame's "session_id") — replayFrameDecoder (websocket_session_test.go)
// covers everything except "stage", so a dedicated local decoder is simpler
// than extending that shared one for a single field only this file needs.
// not-wire-format: assertion projection, not a product transport type.
type genericWSTestFrame struct {
	Type             string `json:"type"`
	Stage            string `json:"stage,omitempty"`
	Message          string `json:"message,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	Body             string `json:"body,omitempty"`
	NotificationType string `json:"notification_type,omitempty"`
	// Notification is the WP-0/1 centre carrier's nested entry
	// (notification_created/changed frames, §7.2) — the fields the wording
	// guard reads.
	Notification *struct {
		Type  string  `json:"type"`
		Title string  `json:"title"`
		Body  *string `json:"body"`
	} `json:"notification,omitempty"`
}

// readAllWSFramesFor drains every frame conn delivers for exactly one bounded
// window and returns them all, decoded. Used instead of readFrameOfType
// (which returns on the FIRST match) when a test needs to inspect the WHOLE
// set of frames a real timer sequence produces — e.g. proving something is
// ABSENT across a multi-second graceful→hard→detached run.
//
// Deliberately a SINGLE continuous collection call, not several separate
// bounded reads on the same conn: gorilla/websocket's Conn caches its first
// read error and replays that SAME cached error on every later ReadMessage
// call regardless of a fresh deadline (confirmed empirically, see
// cancel_armed_ack_test.go's TestHandleCancel_SecondClickOnAlreadyClaimedTurn_
// SendsNoAckFrame). A second, separate bounded call on a conn that already
// hit a deadline in an EARLIER call would return empty in microseconds no
// matter what the server sent afterward — a vacuous pass. Collecting
// everything relevant in one call (this function is called exactly once per
// conn in this file) avoids that trap without needing a second connection —
// unlike the over-signaling guard in cancel_armed_ack_test.go, there is no
// second click here for a second connection to represent, and no frame in
// this file's tests is delivered anywhere other than the single conn that
// issued the cancel (buildCancelHooks(wc) closes over exactly that
// connection).
func readAllWSFramesFor(conn *websocket.Conn, timeout time.Duration) []genericWSTestFrame {
	deadline := time.Now().Add(timeout)
	var frames []genericWSTestFrame
	for time.Now().Before(deadline) {
		conn.SetReadDeadline(deadline) // errcheck rationale (out of errcheck scope; kept as documentation): test websocket conn deadline; a failure here only affects test timing, not correctness
		_, raw, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var f genericWSTestFrame
		if json.Unmarshal(raw, &f) == nil {
			frames = append(frames, f)
		}
	}
	return frames
}

// cancelLatchExpiredMessageSubstring is the honest-failure substring
// websocket.go's OnLatchExpired wiring sends. Kept as one constant so the
// production string and the test assertion cannot silently drift apart.
const cancelLatchExpiredMessageSubstring = "did not take effect"
