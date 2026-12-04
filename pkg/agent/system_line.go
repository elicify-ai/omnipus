package agent

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// System line types and detail levels (notifications spec §7.5).
const (
	SystemLineInfo     = "info"
	SystemLineWarning  = "warning"
	SystemLineError    = "error"
	SystemLineResolved = "resolved"
	SystemLineNeedsYou = "needs_you"

	SystemLineLevelNormal  = "normal"
	SystemLineLevelVerbose = "verbose"
)

// SystemLinePayload is the EventKindSystemLine payload: one line for one chat.
type SystemLinePayload struct {
	SessionID string
	Line      generated.SystemLine
}

// NewSystemLine builds a line with a fresh line_id, stamped now.
func NewSystemLine(lineType, minLevel, text string, now time.Time) generated.SystemLine {
	return generated.SystemLine{
		LineId:    newSystemLineID(),
		LineType:  lineType,
		MinLevel:  minLevel,
		Text:      text,
		CreatedAt: now.UTC().Format(time.RFC3339Nano),
	}
}

// newSystemLineID mints a random line id. It is never a per-process
// counter: it must stay unique across restarts.
func newSystemLineID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand never fails on supported platforms; a time-based id
		// keeps the line identifiable if it ever does.
		return fmt.Sprintf("system-line-%d", time.Now().UnixNano())
	}
	return "system-line-" + hex.EncodeToString(b[:])
}

// systemLineEntry is the persisted form of a line (§7.5 history item 1).
func systemLineEntry(line generated.SystemLine) session.TranscriptEntry {
	ts, err := time.Parse(time.RFC3339Nano, line.CreatedAt)
	if err != nil {
		ts = time.Now().UTC()
	}
	copyLine := line
	return session.TranscriptEntry{
		ID: line.LineId, Type: session.EntryTypeSystem, Role: "system", Content: line.Text,
		Timestamp: ts, SystemSubtype: session.SystemSubtypeSystemLine, SystemLine: &copyLine,
	}
}

// SaveSystemLine appends line to sessionID's transcript. It sends nothing:
// the caller publishes the live frame, also when the save failed (a line the
// person must see now is sent live even when it cannot be kept — the
// save-failure rule of §7.5, T-57).
func (al *AgentLoop) SaveSystemLine(sessionID string, line generated.SystemLine) error {
	if sessionID == "" {
		return fmt.Errorf("system line %q: no session", line.LineId)
	}
	store := al.GetSessionStore()
	if store == nil {
		return fmt.Errorf("system line %q: no session store for %q", line.LineId, sessionID)
	}
	if err := store.AppendTranscriptStrict(sessionID, systemLineEntry(line)); err != nil {
		return fmt.Errorf("system line %q: %w", line.LineId, err)
	}
	return nil
}
