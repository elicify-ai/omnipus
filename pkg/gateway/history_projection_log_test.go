package gateway

// Issue #2094 fix round 1 (code-review + silent-failure findings): the
// projection-failure log must never carry stored values. A saved result's
// ref rides its read-error prefix ("tool_result_store: read <ref>: ..."),
// so the log's cause is a fixed, closed-set classification — never
// dependency error text.
//
// Round 2 (pr-test-analyzer F3): the two failing-reference shapes get their
// own subtests. prepareGroup returns on the FIRST preparation error, so one
// entry carrying both refs exercises only the first: a future change could
// scrub the directory-read error while leaking the ref through the
// differently wrapped filename-too-long error and this test would stay
// green. Each subtest below runs its own session, its own single failing
// reference and its own captured production-chain log.

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// TestHistoryProjectionLog_NeverCarriesStoredValues: a stored _ref result
// whose read fails must fail the page with projection_error, and the
// error-level log must name a safe classification — the stored ref (a
// synthetic canary) appears in no log line. Each failing-reference shape is
// exercised on its own, because preparation stops at the first error.
func TestHistoryProjectionLog_NeverCarriesStoredValues(t *testing.T) {
	work := t.TempDir()

	for _, tc := range []struct {
		name string
		ref  string
		// fixtureDir, when true, creates a DIRECTORY at the ref's path: the
		// open succeeds, the read fails with "is a directory", and readByRef
		// copies the stored ref into its error prefix — deterministic on
		// every supported platform, no permission tricks. When false, no
		// file fixture is created and the ref's own name exceeds the
		// filesystem's per-file limit, so the OPEN fails and readByRef wraps
		// that error with the stored ref verbatim — the exact production
		// path an oversized saved ref takes. BOTH cases need the per-session
		// result directory to exist: without it the open fails ENOENT on the
		// missing parent and readByRef degrades to the ref-free
		// ErrToolResultNotFound sentinel before the ref-bearing wrapper.
		fixtureDir bool
	}{
		{name: "short_ref_failing_read", ref: "PRIVATE_RECORD_CANARY", fixtureDir: true},
		{name: "overlong_ref_failing_open", ref: "PRIVATE_RECORD_CANARY_OVERLONG_" + strings.Repeat("x", 300), fixtureDir: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := filepath.Join(work, "sessions-"+tc.name)
			store, err := session.NewUnifiedStore(sessions)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			sid := "hist-canary-leak-" + tc.name
			_, err = store.GetOrCreateScheduledSession(sid, "mia")
			require.NoError(t, err)

			// The per-session result directory exists for BOTH subtests, so
			// each open actually reaches the ref's own path segment.
			resultsDir := filepath.Join(work, "tool_results", sid)
			require.NoError(t, os.MkdirAll(resultsDir, 0o755))
			if tc.fixtureDir {
				require.NoError(t, os.Mkdir(filepath.Join(resultsDir, tc.ref+".json"), 0o755))
			}
			require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
				ID: "canary-row", Role: "user", Content: "row with a stored ref", AgentID: "mia",
				Timestamp:      time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC),
				ViewMembership: session.ViewMembershipChat,
				ToolCalls: []session.ToolCall{
					{ID: "call-canary-1", Tool: "read_result", Status: "success", Result: map[string]any{"_ref": true, "ref": tc.ref}},
				},
			}), "seed one stored _ref result whose ref is the canary")

			deps := historyPageProjectionDeps{ToolStore: newToolResultStore(work), TerminalAsk: loadTerminalAskRecord(store, sid), Home: work}
			req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
			require.NoError(t, err)
			req.keep = historyKeepBody

			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(previous) })

			_, err = req.Read(context.Background(), store)
			require.Error(t, err, "the unreadable stored ref must fail the page preparation")
			var unavailable *session.ChatHistoryUnavailableError
			require.ErrorAs(t, err, &unavailable, "the production wrap for a projection-layer failure")
			require.Equal(t, "projection_error", unavailable.Reason)

			// Precondition (pta round 3, F3; portability pta round 4, F4): the
			// failing shape must be the INTENDED ref-bearing one, or the
			// privacy assertion below would pass vacuously. On EVERY platform
			// neither case may degrade to the ref-free ErrToolResultNotFound
			// sentinel (that happens when the fixture's per-session directory
			// is missing), and the typed open/read error must survive the
			// whole production chain. The overlong case must fail the OPEN on
			// the name itself. Only the errno spelling is platform-specific:
			var pathErr *fs.PathError
			require.ErrorAs(t, err, &pathErr,
				"the typed open/read error must ride the production chain to the page failure")
			require.NotErrorIs(t, err, ErrToolResultNotFound,
				"a missing per-session directory degrades to the ref-free sentinel — the fixture must exist")
			if !tc.fixtureDir {
				switch runtime.GOOS {
				case "windows":
					// The errno-specific line does not translate to Windows,
					// so only that one line is skipped here (the PathError and
					// not-NotFound checks above still run). Go's Windows
					// syscall defines ENAMETOOLONG as an INVENTED constant in
					// the APPLICATION_ERROR (1<<29) range
					// (go1.27.4 src/syscall/zerrors_windows.go) — not a native
					// code — and errnoErr returns the native CreateFile code
					// unchanged (zsyscall_windows.go::errnoErr), while
					// Errno.Is (syscall_windows.go) maps only
					// permission/existence/unsupported classes, never name
					// length: errors.Is(<native code>, syscall.ENAMETOOLONG)
					// is always false on Windows. The native overlong-name
					// codes are 206 (ERROR_FILENAME_EXCED_RANGE) and 123
					// (ERROR_INVALID_NAME); which of the two CreateFile
					// returns for this fixture's exact path cannot be
					// established without a Windows runtime, so asserting
					// either would be a guess. syscall on windows does not
					// even export ERROR_FILENAME_EXCED_RANGE (it exists only
					// in cmd's vendored x/sys copy).
					t.Log("overlong-name errno assertion not portable to windows — " +
						"the PathError and not-ErrToolResultNotFound checks above still bound the shape")
				default: // darwin, linux: one NAME_MAX (255) governs each component
					require.ErrorIs(t, pathErr.Err, syscall.ENAMETOOLONG,
						"the overlong ref must fail the OPEN on its own name, not on a missing parent directory")
				}
			}

			historyHTTPFailure(context.Background(), httptest.NewRecorder(), sid, err)

			require.Contains(t, logs.String(), "rest: history projection failure", "the projection ERR is written")
			require.NotContains(t, logs.String(), tc.ref, "the stored ref must appear in no log line")
		})
	}
}

// TestHistoryProjectionLog_FormatCheckClassNamesFrameType: a stored frame the
// heal cannot repair (parent_call_id lost — a required schema field the label
// heal does not touch) fails the page with projection_error, and the REST
// error log names the frame type in its closed-set class — a wire enum value,
// never the frame's content.
func TestHistoryProjectionLog_FormatCheckClassNamesFrameType(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sid := "hist-frame-class"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)

	// The poisoned value doubles as the leak canary: the class may name the
	// frame TYPE, never any frame content.
	poison := "POISONED_PARENT_CALL_9f2b1c"
	broken := generated.SubagentStartFrame{
		Type:         string(generated.WsFrameTypeSubagentStart),
		SessionId:    sid,
		SpanId:       "span_call-broken",
		ParentCallId: "", // required, minLength 1 — unhealable
		TaskLabel:    poison,
	}
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:             "call-broken:start",
		Type:           session.EntryTypeSystem,
		SystemSubtype:  session.SystemSubtypeSubagentStart,
		AgentID:        "mia",
		Timestamp:      time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC),
		ViewMembership: session.ViewMembershipChat,
		SubagentStart:  &broken,
	}), "seed a stored frame that fails its schema check in a way the heal does not repair")

	deps := historyPageProjectionDeps{ToolStore: newToolResultStore(work), TerminalAsk: loadTerminalAskRecord(store, sid), Home: work}
	req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
	require.NoError(t, err)

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	w := httptest.NewRecorder()

	_, err = req.Read(context.Background(), store)
	require.Error(t, err, "the unhealable frame must fail the page preparation")
	historyHTTPFailure(context.Background(), w, sid, err)

	require.Contains(t, w.Body.String(), historyUnavailableCopy, "the client copy is the could-not-load one")
	require.Contains(t, logs.String(), "rest: history projection failure", "the projection ERR is written")
	require.Contains(t, logs.String(), `class="subagent_start frame failed its format check"`,
		"the format-check failure is classified with its frame type — a wire enum value, not content")
	require.NotContains(t, logs.String(), poison, "no frame content reaches the log")
}
