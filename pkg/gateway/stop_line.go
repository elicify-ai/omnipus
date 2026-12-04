package gateway

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Stop outcome classes (notifications spec §13.2, Stop-line sentences).
const (
	stopClassPartial  = "partial"
	stopClassSettled  = "settled"
	stopClassLatch    = "latch"
	stopClassFailed   = "failed"
	stopClassApproved = "approved"
)

// stopLineTexts are the frozen §13.2 Stop-line sentences, one per outcome
// class (Chief Architect landing-2 spec check, 2026-12-02). approved takes
// the number of already-approved requests.
var stopLineTexts = map[string]string{
	stopClassPartial:  "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
	stopClassSettled:  "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage.",
	stopClassLatch:    "I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again.",
	stopClassFailed:   "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team.",
	stopClassApproved: "Stop couldn't withdraw tool requests you had already approved: %d of them may already have run. Check their results in this chat.",
}

// stopLineText returns the class's sentence; n fills the approved count.
func stopLineText(class string, n int) string {
	text := stopLineTexts[class]
	if class == stopClassApproved {
		return fmt.Sprintf(text, n)
	}
	return text
}

// publishStopLine reports a Stop operation, never the end of a chat turn, as
// one warning system line in the chat where Stop was pressed (notifications
// spec §11.2, D68): no centre entry and no pop-up. The line is saved to that
// chat's transcript, then published through the chat's session hub only: every
// copy is sequenced, so it satisfies the SystemLineFrame rule (seq or
// history_origin). A tab not bound to that chat sees the line when it opens
// the chat (Chief Architect ruling 2026-12-02 18:42Z, I-b: hub only).
// Every Stop appends its own line (no coalescing, CA ruling 12:33Z). A line
// that cannot be saved is still sent live, with one ERROR naming the chat,
// the line and the outcome class (T-57); nothing is retried.
func (h *WSHandler) publishStopLine(wc *wsConn, sessionID, class string, n int) {
	if wc == nil || wc.userID == "" {
		// No authenticated recipient: do not replace it with a broadcast or
		// widen the audience of this Stop. Its original outcome still returns
		// through the calling Stop path; keep the operational trace.
		slog.Warn("ws: Stop line has no recipient", "session_id", sessionID, "class", class)
		return
	}
	if sessionID == "" {
		// A Stop with no session (a latch expiry with no session) has no chat
		// to show the line in: push nothing, and leave one ERROR naming who
		// would have been told and which Stop outcome it was (Chief Architect
		// ruling 2026-12-02 14:13Z).
		slog.Error("ws: Stop line has no session; nothing shown",
			"recipient", wc.userID, "class", class, "text", stopLineText(class, n))
		return
	}
	line := agent.NewSystemLine(agent.SystemLineWarning, agent.SystemLineLevelNormal, stopLineText(class, n), time.Now())
	if h.agentLoop == nil {
		slog.Error("ws: Stop line not saved: no agent loop; sent live only",
			"session_id", sessionID, "line_id", line.LineId, "class", class)
	} else if err := h.agentLoop.SaveSystemLine(sessionID, line); err != nil {
		slog.Error("ws: Stop line not saved; sent live only",
			"session_id", sessionID, "line_id", line.LineId, "class", class, "error", err)
	}
	h.publishSystemLine(sessionID, line)
}

// publishSystemLine sends one sequenced system_line frame for sessionID
// through its session hub, to the tabs bound to that chat.
func (h *WSHandler) publishSystemLine(sessionID string, line generated.SystemLine) {
	frame := generated.SystemLineFrame{
		Type:      string(generated.WsFrameTypeSystemLine),
		SessionId: sessionID,
		Line:      line,
	}
	data, err := json.Marshal(frame)
	if err != nil {
		logsafeError("ws: marshal system_line for hub failed", "session_id", sessionID, "line_id", line.LineId, "error", err)
		return
	}
	h.hubPublishAndDeliver(sessionID, string(generated.WsFrameTypeSystemLine), data)
}

// hubSystemLine forwards an agent-produced system line (the retry-outcome
// record line, §11.3) to the chat's session hub.
func (h *WSHandler) hubSystemLine(evt agent.Event) {
	p, ok := evt.Payload.(agent.SystemLinePayload)
	if !ok || p.SessionID == "" {
		return
	}
	h.publishSystemLine(p.SessionID, p.Line)
}

// systemLineOfEntry returns the SystemLine a saved system_line entry carries
// (§7.5). An entry stamped system_line without its typed content keeps its
// text: line_id is the entry id, created_at its timestamp, and the type and
// level take info / normal, with a WARN naming the entry.
func systemLineOfEntry(sessionID string, entry session.TranscriptEntry) generated.SystemLine {
	if entry.SystemLine != nil {
		return *entry.SystemLine
	}
	slog.Warn("replay: system_line entry carries no line content; replayed as an info line",
		"session_id", sessionID, "entry_id", entry.ID)
	return generated.SystemLine{
		LineId:    entry.ID,
		LineType:  agent.SystemLineInfo,
		MinLevel:  agent.SystemLineLevelNormal,
		Text:      entry.Content,
		CreatedAt: entry.Timestamp.UTC().Format(time.RFC3339Nano),
	}
}

// systemLineReplayFrame is the historical copy of a saved line (§7.5 item 2).
// The caller stamps history_origin.
func systemLineReplayFrame(sessionID string, entry session.TranscriptEntry) generated.SystemLineFrame {
	return generated.SystemLineFrame{
		Type:      string(generated.WsFrameTypeSystemLine),
		SessionId: sessionID,
		Line:      systemLineOfEntry(sessionID, entry),
	}
}
