// Stop-line oracles: notifications-spec.md §7.5, §11.2, §13.2;
// notifications-1604-landing2-spec.md FR-L2-1, FR-L2-3, S-L2-01.
package gateway

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

const (
	l2StopPartial  = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
	l2StopSettled  = "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage."
	l2StopLatch    = "I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again."
	l2StopFailed   = "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team."
	l2StopApproved = "Stop couldn't withdraw tool requests you had already approved: 1 of them may already have run. Check their results in this chat."
)

// not-wire-format: test-only projection, including the raw line-key set.
// A map projection keeps these tests executable before the new types exist.
type l2StopLineFrame struct {
	Type      string         `json:"type"`
	SessionID string         `json:"session_id"`
	Seq       int64          `json:"seq"`
	Line      map[string]any `json:"line"`
}

func assertL2StopSystemLine(t *testing.T, raw any, owner, text string) l2StopLineFrame {
	t.Helper()
	encoded, ok := raw.([]byte)
	require.True(t, ok, "§7.5: the socket edge carries JSON bytes")
	var frame l2StopLineFrame
	require.NoError(t, json.Unmarshal(encoded, &frame))
	require.Equal(t, "system_line", frame.Type, "FR-L2-3: Stop uses the chat carrier, never a centre or terminal-error frame")
	assert.Equal(t, owner, frame.SessionID, "FR-L2-3: only the chat where Stop was pressed")
	assert.Greater(t, frame.Seq, int64(0), "§7.5: live delivery is hub-sequenced")
	keys := make([]string, 0, len(frame.Line))
	for key := range frame.Line {
		keys = append(keys, key)
	}
	assert.ElementsMatch(t, []string{"line_id", "line_type", "text", "min_level", "created_at"}, keys,
		"FR-L2-1: the line carries exactly the five specified fields")
	id, ok := frame.Line["line_id"].(string)
	require.True(t, ok, "§7.5: line_id is a string")
	assert.NotEmpty(t, id, "§7.5: line_id is stable and nonempty")
	assert.Equal(t, "warning", frame.Line["line_type"], "§11.2: every Stop outcome is a warning line")
	assert.Equal(t, "normal", frame.Line["min_level"], "§11.2: Stop is visible at Normal")
	assert.Equal(t, text, frame.Line["text"], "§13.2: the outcome's frozen sentence is exact")
	stamp, ok := frame.Line["created_at"].(string)
	require.True(t, ok, "§7.5: created_at is a date-time string")
	_, err := time.Parse(time.RFC3339Nano, stamp)
	assert.NoError(t, err, "§7.5: created_at is a valid date-time")
	return frame
}

func assertL2StopTranscript(t *testing.T, f *stopHelperApprovalFixture, owner string, frames []l2StopLineFrame) {
	t.Helper()
	entries, err := f.al.GetSessionStore().ReadTranscript(owner)
	require.NoError(t, err)
	var lines []map[string]any
	for _, entry := range entries {
		if entry.Type != "system" || entry.SystemSubtype != "system_line" {
			continue
		}
		raw, err := json.Marshal(entry)
		require.NoError(t, err)
		var envelope map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &envelope))
		var line map[string]any
		require.NoError(t, json.Unmarshal(envelope["system_line"], &line), "§7.5: the stamped transcript entry carries the line")
		lines = append(lines, line)
	}
	require.Len(t, lines, len(frames), "§7.5/S-L2-01: every emitted line is saved exactly once")
	for i, frame := range frames {
		assert.Equal(t, frame.Line, lines[i], "§7.5: all five semantic fields survive persistence, in order")
	}
}

// blockStopTestJournal makes a real journal unreadable even for a privileged
// caller. Both the original journal and the fault directory are retained.
func blockStopTestJournal(t *testing.T, journal string) {
	t.Helper()
	backup := journal + ".stop-test-backup"
	require.NoError(t, os.Rename(journal, backup))
	require.NoError(t, os.Mkdir(journal, 0o700))
	t.Cleanup(func() {
		require.NoError(t, os.Rename(journal, journal+".stop-test-fault-directory"))
		require.NoError(t, os.Rename(backup, journal))
	})
	_, err := os.ReadFile(journal)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr, "instrument: the journal is unreadable for every caller")
}

func TestStopLine_HubOnly_TabOnAnotherChatStaysSilent(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	owner := f.newChat(t)
	otherSession := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
	other, otherFrames := makeForwarderTestConn(256)
	other.userID = f.wc.userID
	bindTestConnToSession(f.h, "stop-line-other", otherSession, other)
	f.al.SetEventSyncTap(func(event agent.Event) { f.h.hubSyncTap(event) })

	// Exercise two real outcome producers, not a copied frame fixture.
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 2, "FR-L2-3: the originating chat receives both lines")
	assertL2StopSystemLine(t, frames[0], owner, l2StopLatch)
	assertL2StopSystemLine(t, frames[1], owner, l2StopApproved)

	// Both producers and the hub tap above are synchronous; a second chat
	// must not have acquired either carrier while the origin received them.
	select {
	case raw := <-otherFrames:
		t.Fatalf("FR-L2-3/S-L2-01: another chat received a Stop outcome: %s", raw)
	default:
	}
	entries, err := f.al.GetSessionStore().ReadTranscript(otherSession)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotEqual(t, "system_line", entry.SystemSubtype, "FR-L2-3: no durable Stop line in the other chat")
	}
}
