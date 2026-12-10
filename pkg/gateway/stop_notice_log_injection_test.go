// stop_notice_log_injection_test.go — CodeQL go/log-injection on
// pkg/gateway/stop_notice.go (#1604, CA scope addition 2026-12-10).
//
// publishStopNotice logs the session id of a Stop. On the web path that id is
// the session_id of the client's cancel frame (websocket_cancel.go::
// handleCancelShown checks only that it is not empty), so a request value
// reaches these log lines. Like every other gateway log line that carries a
// request value (#2051), it must reach the log handler with its line breaks
// escaped, so it cannot forge a second log record.

package gateway

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// rawAttrRecorder is a slog.Handler that keeps every attribute value exactly
// as the call site handed it over, before any handler-side quoting.
type rawAttrRecorder struct {
	mu     sync.Mutex
	values map[string]string
}

func (r *rawAttrRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *rawAttrRecorder) WithAttrs([]slog.Attr) slog.Handler        { return r }
func (r *rawAttrRecorder) WithGroup(string) slog.Handler             { return r }
func (r *rawAttrRecorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec.Attrs(func(a slog.Attr) bool {
		r.values[a.Key] = a.Value.String()
		return true
	})
	return nil
}

func recordRawSlogAttrs(t *testing.T) *rawAttrRecorder {
	t.Helper()
	rec := &rawAttrRecorder{values: map[string]string{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(rec))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return rec
}

const forgedStopSessionID = "sess-1\nlevel=ERROR msg=\"forged record\"\r"

func assertNoRawLineBreaks(t *testing.T, rec *rawAttrRecorder) {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	sid, ok := rec.values["session_id"]
	if !ok {
		t.Fatalf("no session_id attribute was logged; got %v", rec.values)
	}
	if !strings.Contains(sid, "forged record") {
		t.Fatalf("session_id attribute lost its content: %q", sid)
	}
	for key, value := range rec.values {
		if strings.ContainsAny(value, "\r\n") {
			t.Errorf("attribute %q reached the log handler with a raw line break: %q", key, value)
		}
	}
}

// No authenticated recipient: the Warn line carries the client's session id.
func TestStopNotice_NoRecipientLogEscapesSessionID(t *testing.T) {
	rec := recordRawSlogAttrs(t)
	h := &WSHandler{}
	h.publishStopNotice(nil, forgedStopSessionID, "failed", "Stop could not be completed",
		"cancel failed", "error")
	assertNoRawLineBreaks(t, rec)
}

// Store unavailable: the Error line carries the client's session id.
func TestStopNotice_StoreUnavailableLogEscapesSessionID(t *testing.T) {
	rec := recordRawSlogAttrs(t)
	h := &WSHandler{}
	h.publishStopNotice(&wsConn{userID: "stop-owner"}, forgedStopSessionID, "failed",
		"Stop could not be completed", "cancel failed", "error")
	assertNoRawLineBreaks(t, rec)
}
