package gateway

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Stop outcome sentences (notifications spec §11.2, §13.2; landing-2 spec
// FR-L2-1). Each Stop outcome is one warning line in the chat where Stop
// was pressed, never a centre entry or a pop-up (§6/D68).
const (
	stopLinePartial = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
	stopLineSettled = "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage."
	stopLineLatch   = "I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again."
	stopLineFailed  = "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team."
)

// stopLineApproved is the outcome sentence for n tool requests Stop could
// not withdraw because they were already approved.
func stopLineApproved(n int) string {
	return fmt.Sprintf("Stop couldn't withdraw tool requests you had already approved: %d of them may already have run. Check their results in this chat.", n)
}

// stopLineSubtype is the TranscriptEntry.SystemSubtype of a saved system
// line (notifications spec §7.5).
const stopLineSubtype = "system_line"

// publishStopLine reports a Stop outcome as one warning system line in the
// chat where Stop was pressed (notifications spec §7.5, §11.2; FR-L2-1…3).
// The line is saved to that chat's transcript first, then published through
// the chat's hub, so every tab on the chat sees it in order and a reload
// shows it. A save failure leaves one ERROR naming the session, the line and
// the outcome class, and the live line still goes out (FR-L2-2). The line
// belongs to the chat, not to a person: it is sent with or without a
// signed-in user. A Stop with no session has no chat to tell: nothing is
// stored or sent, and one ERROR names who pressed Stop and the class.
func (h *WSHandler) publishStopLine(wc *wsConn, sessionID, class, text string) {
	recipient := ""
	if wc != nil {
		recipient = wc.userID
	}
	if sessionID == "" {
		logsafeError("ws: Stop outcome has no chat to show it in; no line sent",
			"recipient", recipient, "class", class)
		return
	}
	line := generated.SystemLine{
		LineId:    uuid.New().String(),
		LineType:  "warning",
		Text:      text,
		MinLevel:  "normal",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	h.saveStopLine(sessionID, class, line)
	h.hubPublishFrame(sessionID, string(generated.WsFrameTypeSystemLine), generated.SystemLineFrame{
		Type:      string(generated.WsFrameTypeSystemLine),
		SessionId: sessionID,
		Line:      line,
	}, nil)
}

// saveStopLine appends line to the chat's transcript. A missing store or a
// failed append is logged once at ERROR; it never withholds the live line.
func (h *WSHandler) saveStopLine(sessionID, class string, line generated.SystemLine) {
	var store *session.UnifiedStore
	if h.agentLoop != nil {
		store = h.agentLoop.ResolveSessionStore(sessionID)
	}
	if store == nil {
		logsafeError("ws: Stop line not saved: no transcript for the chat",
			"session_id", sessionID, "line_id", line.LineId, "class", class)
		return
	}
	saved := line
	if err := store.AppendTranscriptStrict(sessionID, session.TranscriptEntry{
		ID:            line.LineId,
		Type:          session.EntryTypeSystem,
		SystemSubtype: stopLineSubtype,
		Role:          "system",
		Content:       line.Text,
		Timestamp:     time.Now().UTC(),
		SystemLine:    &saved,
	}); err != nil {
		logsafeError("ws: Stop line not saved to the chat transcript",
			"session_id", sessionID, "line_id", line.LineId, "class", class, "error", err)
	}
}

// savedSystemLineFrame turns a saved system line back into the frame that
// was sent live, with the same line_id and content, so history and a reload
// show the line once with its live content (notifications spec §7.5, S-55).
func savedSystemLineFrame(sessionID string, entry session.TranscriptEntry) (generated.SystemLineFrame, bool) {
	if entry.Type != session.EntryTypeSystem || entry.SystemSubtype != stopLineSubtype || entry.SystemLine == nil {
		return generated.SystemLineFrame{}, false
	}
	return generated.SystemLineFrame{
		Type:      string(generated.WsFrameTypeSystemLine),
		SessionId: sessionID,
		Line:      *entry.SystemLine,
	}, true
}
