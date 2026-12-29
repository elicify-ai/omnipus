// Stop-line save errors retain the #2051/#1604 log-injection guard when
// stop_notice leaves the centre (§6/D68). FR-L2-2 requires the session id
// in the ERROR; client-supplied line breaks must be escaped before they
// reach the log handler, not merely quoted by that handler.

package gateway

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

// rawAttrRecorder is a slog.Handler that keeps every attribute value exactly
// as the call site handed it over, before any handler-side quoting.
type rawAttrRecorder struct {
	mu     sync.Mutex
	values map[string]string
}

func (r *rawAttrRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *rawAttrRecorder) WithAttrs([]slog.Attr) slog.Handler       { return r }
func (r *rawAttrRecorder) WithGroup(string) slog.Handler            { return r }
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

// The missing transcript forces the FR-L2-2 error path of the settled class.
func TestStopLine_SettledSaveFailureLogEscapesSessionID(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = nil
	rec := recordRawSlogAttrs(t)
	f.h.buildCancelHooks(f.wc).OnStopSettled(forgedStopSessionID, errors.New("injected settlement failure"))
	assertNoRawLineBreaks(t, rec)
}

// A second producer exercises the partial class with the same unsafe id.
func TestStopLine_PartialSaveFailureLogEscapesSessionID(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = nil
	rec := recordRawSlogAttrs(t)
	f.h.sendCancelPartialNotice(f.wc, forgedStopSessionID, steer.CancelReport{
		Reached:     []string{forgedStopSessionID},
		Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
	})
	assertNoRawLineBreaks(t, rec)
}
