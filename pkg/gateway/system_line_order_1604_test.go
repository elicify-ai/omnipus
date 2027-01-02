// System-line delivery: notifications-spec.md §7.5 (a system line is a
// persisted chat line; a line that cannot be saved is still sent live),
// notifications-1604-landing2-spec.md FR-L2-2 and S-L2-02, and the §20 row
// T-57. Both rows drive a real Stop outcome producer.
package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// not-wire-format: test-only projection of one sent system_line frame.
type sentSystemLine struct {
	lineID string
	text   string
	saved  bool // the line was already in the chat's transcript at send time
}

// systemLineSendObserver is bound to a chat's hub. At the moment the hub hands
// it a system_line frame it reads that chat's transcript and records whether
// the same line is already saved there.
type systemLineSendObserver struct {
	mu    sync.Mutex
	store *session.UnifiedStore
	chat  string
	sent  []sentSystemLine
}

func (o *systemLineSendObserver) enqueue(frame []byte) bool {
	var f struct {
		Type string `json:"type"`
		Line struct {
			LineID string `json:"line_id"`
			Text   string `json:"text"`
		} `json:"line"`
	} // not-wire-format: test-only projection
	if json.Unmarshal(frame, &f) != nil || f.Type != "system_line" {
		return true
	}
	line := sentSystemLine{lineID: f.Line.LineID, text: f.Line.Text}
	line.saved = o.transcriptHasLine(f.Line.LineID, f.Line.Text)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, line)
	return true
}

func (o *systemLineSendObserver) transcriptHasLine(lineID, text string) bool {
	entries, err := o.store.ReadTranscript(o.chat)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		raw, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		var saved struct {
			SystemSubtype string `json:"system_subtype"`
			SystemLine    *struct {
				LineID string `json:"line_id"`
				Text   string `json:"text"`
			} `json:"system_line"`
		} // not-wire-format: test-only projection
		if json.Unmarshal(raw, &saved) != nil || saved.SystemSubtype != "system_line" || saved.SystemLine == nil {
			continue
		}
		if saved.SystemLine.LineID == lineID && saved.SystemLine.Text == text {
			return true
		}
	}
	return false
}

func (o *systemLineSendObserver) lines() []sentSystemLine {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]sentSystemLine(nil), o.sent...)
}

func observeSystemLineSends(t *testing.T, f *stopHelperApprovalFixture, chat string) *systemLineSendObserver {
	t.Helper()
	obs := &systemLineSendObserver{store: f.al.GetSessionStore(), chat: chat}
	_, ok := f.h.hubs.getOrCreate(chat).bindLive(obs)
	require.True(t, ok, "SETUP: the observer must bind to the chat's hub")
	return obs
}

// errorLogRecords is a slog.Handler that keeps the attributes of every record
// logged at ERROR or above.
type errorLogRecords struct {
	mu      sync.Mutex
	records []map[string]string
}

func (r *errorLogRecords) Enabled(context.Context, slog.Level) bool { return true }
func (r *errorLogRecords) WithAttrs([]slog.Attr) slog.Handler       { return r }
func (r *errorLogRecords) WithGroup(string) slog.Handler            { return r }
func (r *errorLogRecords) Handle(_ context.Context, rec slog.Record) error {
	if rec.Level < slog.LevelError {
		return nil
	}
	attrs := map[string]string{"msg": rec.Message}
	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, attrs)
	return nil
}

func (r *errorLogRecords) forSession(id string) []map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]string
	for _, rec := range r.records {
		if rec["session_id"] == id {
			out = append(out, rec)
		}
	}
	return out
}

func recordErrorLogs(t *testing.T) *errorLogRecords {
	t.Helper()
	rec := &errorLogRecords{}
	prev := slog.Default()
	slog.SetDefault(slog.New(rec))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return rec
}

func TestStopLine_IsSavedBeforeItIsSent(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	chat := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, chat, f.wc)
	obs := observeSystemLineSends(t, f, chat)

	f.h.publishStopApprovedOutcome(f.wc, chat, stopApprovalResult{AlreadyApproved: 1})

	sent := obs.lines()
	require.Len(t, sent, 1, "FR-L2-3: one system line for one Stop outcome")
	assert.Equal(t, l2StopApproved, sent[0].text, "§13.2: the outcome's sentence")
	assert.True(t, sent[0].saved,
		"§7.5: a persisted chat line is in the chat's transcript when its frame goes out, so a tab that received it finds it after a reload")
}

func TestSystemLineSaveFailureStillSentLive(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	chat := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, chat, f.wc)

	// Only this chat's transcript cannot be appended: a directory sits where
	// the file belongs, which fails for privileged users too.
	transcript := filepath.Join(f.al.GetSessionStore().BaseDir(), chat, "transcript.jsonl")
	if _, err := os.Stat(transcript); err == nil {
		require.NoError(t, os.Rename(transcript, transcript+".before-fault"))
	}
	require.NoError(t, os.Mkdir(transcript, 0o700))
	_, appendErr := os.OpenFile(transcript, os.O_WRONLY|os.O_APPEND, 0o600)
	var pathErr *os.PathError
	require.ErrorAs(t, appendErr, &pathErr, "instrument: the transcript cannot be appended")

	logs := recordErrorLogs(t)
	obs := observeSystemLineSends(t, f, chat)
	f.h.publishStopApprovedOutcome(f.wc, chat, stopApprovalResult{AlreadyApproved: 1})

	sent := obs.lines()
	require.Len(t, sent, 1, "FR-L2-2: a line that cannot be saved is still sent live")
	assert.Equal(t, l2StopApproved, sent[0].text, "§13.2: the live line keeps its sentence")

	errs := logs.forSession(chat)
	require.Len(t, errs, 1, "FR-L2-2: exactly one ERROR for the failed save")
	assert.Equal(t, sent[0].lineID, errs[0]["line_id"], "FR-L2-2: the ERROR names the line")
	assert.NotEmpty(t, errs[0]["class"], "FR-L2-2: the ERROR names the outcome class")

	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "FR-L2-2: the line is not stored anywhere else")
}
