// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// system_line.go — the one shape of a server-written chat line
// (notifications spec §7.5, FR-L2-1/FR-L2-2). A line is created once (one
// line_id, one created_at), saved to the chat's transcript, and then that
// same line is sent live. A failed save still sends the line and leaves one
// ERROR naming the session, the line and its type; it is not retried. The
// gateway's Stop lines and the agent's own lines share these helpers, so
// the saved entry, the live frame and the replayed frame cannot drift.

package agent

import (
	"errors"
	"time"

	"github.com/google/uuid"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// SystemLineSubtype is the transcript SystemSubtype of a saved system line.
const SystemLineSubtype = "system_line"

// SystemLinePayload is the EventKindSystemLine payload: one system line for
// one chat. The hub sends it as a system_line frame with its seq.
type SystemLinePayload struct {
	SessionID string
	Line      generated.SystemLine
}

// NewSystemLine creates a line once: a fresh line_id and the creation time.
func NewSystemLine(lineType, minLevel, text string) generated.SystemLine {
	return generated.SystemLine{
		LineId:    uuid.New().String(),
		LineType:  lineType,
		Text:      text,
		MinLevel:  minLevel,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// SaveSystemLine appends line to sessionID's transcript in store.
func SaveSystemLine(store *session.UnifiedStore, sessionID string, line generated.SystemLine) error {
	if store == nil {
		return errors.New("no transcript for the chat")
	}
	saved := line
	return store.AppendTranscriptStrict(sessionID, session.TranscriptEntry{
		ID:            line.LineId,
		Type:          session.EntryTypeSystem,
		SystemSubtype: SystemLineSubtype,
		Role:          "system",
		Content:       line.Text,
		Timestamp:     time.Now().UTC(),
		SystemLine:    &saved,
	})
}

// SystemLineFromEntry returns the line a saved transcript entry carries.
func SystemLineFromEntry(entry session.TranscriptEntry) (generated.SystemLine, bool) {
	if entry.Type != session.EntryTypeSystem || entry.SystemSubtype != SystemLineSubtype || entry.SystemLine == nil {
		return generated.SystemLine{}, false
	}
	return *entry.SystemLine, true
}

// publishSystemLine saves line to the turn's own chat (a helper's own chat
// for a helper turn), then sends that same line live. A failed save is
// logged once at ERROR and the line is still sent.
func (rt *agentLoopRunTurn) publishSystemLine(line generated.SystemLine) {
	if rt == nil || rt.al == nil || rt.ts == nil || rt.ts.transcriptSessionID == "" {
		return
	}
	sessionID := rt.ts.transcriptSessionID
	if err := SaveSystemLine(rt.ts.transcriptStore, sessionID, line); err != nil {
		logger.ErrorCF("agent", "system line not saved to the chat transcript",
			map[string]any{
				"session_id": sessionID,
				"line_id":    line.LineId,
				"line_type":  line.LineType,
				"error":      err.Error(),
			})
	}
	rt.al.emitEvent(EventKindSystemLine, rt.ts.eventMeta("runTurn", "turn.system_line"),
		SystemLinePayload{SessionID: sessionID, Line: line})
}
