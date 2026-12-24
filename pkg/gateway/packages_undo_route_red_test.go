package gateway

// B8 person-Undo HTTP RED tests (#1094), not the B2 automatic rollback tests.
// Oracles: spec-b8-replace-merge-undo.md B8R-22, D8-11/14/15, B8R-30;
// founder Q139 A (7 days), Q2 A (no password), CA ruling 70 (audit warnings).
// All requests use registered production routes; no handler/engine stand-in.
// GREEN and real-implementation mutation probes are deferred to separate CHECK.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const undoRoutePrivateCanary = "CANARY_UNDO_PRIVATE_1094"

// not-wire-format: local fixture bookkeeping, never serialized.
type undoRouteFixture struct {
	api        *restAPI
	chain      http.Handler
	id, ws     string
	ids, names []string
	at, now    time.Time
	session    string
}

func newUndoRouteFixture(t *testing.T, count int) *undoRouteFixture {
	t.Helper()
	usePackageSeams(t)
	f := &undoRouteFixture{at: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	f.now = f.at
	packageT5.Now = func() time.Time { return f.now }
	packageT5.Reload = func() (bool, error) { return true, nil }
	f.api = packageAPI(t)
	// The sign-in lives in the browser sign-in store (FR-100, spec line 287,
	// P3-B ruling 1); the cookie is "<id>.<secret>" (FR-077). The old
	// single-slot session_token_hash seeding is removed (spec line 289).
	plain, _ := laneCSeedStoreUser(t, f.api.homePath, "undo-route-user")
	f.session = "omnipus-session=" + plain
	f.api.agentLoop.GetConfig().Gateway.Users = []config.UserConfig{{
		Username:  "undo-route-user",
		TokenHash: hashBearer(t, packageTestBearer),
	}}
	f.chain = buildProductionMiddlewareChain(f.api, packageRouteMux(t, f.api))
	f.ws = createWorkspaceViaAPI(t, f.api, "Destination", "")
	for i := 0; i < count; i++ {
		f.names = append(f.names, fmt.Sprintf("Agent %d", i+1))
	}
	f.id = b2Preview(t, f.api, f.names...).StagingId
	applied := callPackageApply(t, f.api, f.id, b2ApplyBody(t, f.ws))
	require.Equal(t, http.StatusOK, applied.Code, "fixture: real apply must finish before testing Undo; body=%s", applied.Body)
	result := decodeApplyResult(t, applied)
	require.Len(t, result.Created, count, "fixture: every imported agent was created")
	for i, row := range result.Created {
		require.Equal(t, f.names[i], row.Name, "fixture: no name clash changed the expected item name")
		require.Equal(t, fmt.Sprintf("b2-source-%02d", i), row.SourceId)
		f.ids = append(f.ids, row.NewId)
		// Positive controls: removal assertions below must start with real
		// records, home files, team membership and a delegation self-row.
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), row.NewId+".json"))
		require.FileExists(t, filepath.Join(f.api.homePath, "agents", row.NewId, "SOUL.md"))
		require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), row.NewId)
		b2RequireSelfRow(t, f.api.homePath, f.ws, row.NewId)
	}
	requireRetainedStaging(t, f.api.homePath, f.id)
	j := f.journal(t)
	require.Equal(t, omnpkg.JournalDone, j.State, "fixture: finished, not a failed/automatic import")
	require.Equal(t, f.ids, j.IDs(), "fixture: journal and applied agent IDs agree")
	require.NotNil(t, j.CommittedAt, "fixture: the real apply recorded its commit time")
	require.True(t, f.at.Equal(*j.CommittedAt), "fixture: the apply used the existing clock seam")
	// Opaque private bytes test B8R-30 cleanup/non-disclosure, not a fake result.
	b2ForeignFile(t, filepath.Join(f.dir(), omnpkg.StagingPrivateDir, "route-canary"), undoRoutePrivateCanary)
	return f
}

func (f *undoRouteFixture) dir() string {
	return filepath.Dir(b2JournalPath(f.api.homePath, f.id))
}

func (f *undoRouteFixture) journal(t *testing.T) omnpkg.JournalFile {
	t.Helper()
	j, err := omnpkg.ReadJournal(f.dir())
	require.NoError(t, err, "the retained journal remains readable")
	return j
}

func (f *undoRouteFixture) headers() map[string]string {
	return map[string]string{"Cookie": f.session + "; csrf=undo-route-csrf", "X-CSRF-Token": "undo-route-csrf"}
}

func (f *undoRouteFixture) request(t *testing.T, method, path string, body io.Reader, headers map[string]string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, path, body).WithContext(packageCtx(t))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	require.Empty(t, r.Header.Get("X-Reauth-Token"), "fixture never sends a password confirmation token")
	return r
}

func (f *undoRouteFixture) send(t *testing.T, id string, headers map[string]string) packageHTTP {
	t.Helper()
	r := f.request(t, http.MethodPost, "/api/v1/packages/import/"+id+"/undo", nil, headers)
	require.True(t, r.Body == nil || r.Body == http.NoBody, "B8R-22: Undo is bodyless, not a password request")
	w := newPackageDeadlineRecorder()
	f.chain.ServeHTTP(w, r)
	got := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	undoRouteNoSecrets(t, got)
	return got
}

func undoRouteNoSecrets(t *testing.T, got packageHTTP) {
	t.Helper()
	require.NotContains(t, string(got.Body), "reauth_required", "Q2 A: no Undo answer asks for a password")
	require.NotContains(t, string(got.Body), undoRoutePrivateCanary, "B8R-30: private contents never enter an answer")
}

func undoRouteStatus(t *testing.T, got packageHTTP, status int, code string) {
	t.Helper()
	undoRouteNoSecrets(t, got)
	if got.Code == http.StatusNotImplemented && packageErrCode(decodePackageErr(t, got.Body)) == omnpkg.CodeNotBuilt {
		t.Fatalf("BLOCKED: person-Undo HTTP handler not implemented — required by B8R-22; want HTTP %d code %q, got HTTP 501 not_built; body=%s", status, code, got.Body)
	}
	require.Equal(t, status, got.Code, "B8R-22: Undo outcome; want code %q; body=%s", code, got.Body)
	if code != "" {
		requirePackageStatus(t, got, status, code)
	}
}

func undoRouteResult(t *testing.T, f *undoRouteFixture, got packageHTTP) gen.PackageImportUndoResult {
	t.Helper()
	undoRouteStatus(t, got, http.StatusOK, "")
	var result gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	require.Equal(t, f.id, result.StagingId)
	require.NotNil(t, result.RemovedItems, "required removed_items is an array, even when empty")
	require.NotNil(t, result.KeptItems, "required kept_items is an array, even when empty")
	return result
}

func undoRouteRemoved(t *testing.T, f *undoRouteFixture, result gen.PackageImportUndoResult, indexes ...int) {
	t.Helper()
	require.Len(t, result.RemovedItems, len(indexes), "exactly the items this Undo removed, no omissions or extras")
	for i, n := range indexes {
		row := result.RemovedItems[i]
		require.Equal(t, fmt.Sprintf("agent:b2-source-%02d", n), row.Ref, "B8R-22: newest first, row %d", i)
		require.Equal(t, "agent", row.Kind)
		require.Equal(t, fmt.Sprintf("b2-source-%02d", n), row.SourceId)
		require.Equal(t, f.names[n], row.Name)
		require.Equal(t, gen.PackageItemRowActionRemoved, row.Action)
		b2RequireAgentGone(t, f.api, f.ws, f.ids[n])
	}
}

func undoRouteAlreadyUndone(t *testing.T, f *undoRouteFixture) {
	t.Helper()
	before := b2WriteImage(t, f.api.homePath)
	journal := fileBytes(t, b2JournalPath(f.api.homePath, f.id))
	undoRouteStatus(t, f.send(t, f.id, f.headers()), http.StatusConflict, "import_already_undone")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "repeat Undo performs no second removal or store rewrite")
	require.Equal(t, journal, fileBytes(t, b2JournalPath(f.api.homePath, f.id)), "repeat Undo does not rewrite its settled journal")
}

// B8R-22 / founder Q2 A. Correct implementation dispatches behind auth/CSRF
// with no password gate. Mutants: remove auth/CSRF, or restore reauth_required.
func TestPackageUndo_AuthAndCSRFNoPassword(t *testing.T) {
	f := newUndoRouteFixture(t, 1)
	before := b2WriteImage(t, f.api.homePath)
	journal := fileBytes(t, b2JournalPath(f.api.homePath, f.id))
	for _, tc := range []struct {
		name, text string
		headers    map[string]string
		status     int
	}{
		{"CSRF precedes sign-in", "csrf cookie missing", nil, http.StatusForbidden},
		{"no sign-in with valid CSRF", "", map[string]string{"Cookie": "csrf=tok", "X-CSRF-Token": "tok"}, http.StatusUnauthorized},
		{"signed in but no CSRF", "csrf cookie missing", map[string]string{"Cookie": f.session}, http.StatusForbidden},
		{"signed in but CSRF mismatch", "csrf token mismatch", map[string]string{"Cookie": f.session + "; csrf=tok", "X-CSRF-Token": "wrong"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := f.send(t, f.id, tc.headers)
			undoRouteStatus(t, got, tc.status, "")
			if tc.text != "" {
				require.Contains(t, strings.ToLower(string(got.Body)), tc.text)
			}
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "auth/CSRF refusal touches no imported item")
			require.Equal(t, journal, fileBytes(t, b2JournalPath(f.api.homePath, f.id)))
		})
	}
	t.Run("signed in and CSRF valid without password or reauth token", func(t *testing.T) {
		result := undoRouteResult(t, f, f.send(t, f.id, f.headers()))
		undoRouteRemoved(t, f, result, 0)
		require.Empty(t, result.KeptItems)
	})
}

// B8R-22, D8-11, B8R-30. A response-only stub must not pass: check real
// records, team, journal, private cleanup and readback. Mutant: omit inverse.
func TestPackageUndo_RemovesTheImport(t *testing.T) {
	f := newUndoRouteFixture(t, 2)
	result := undoRouteResult(t, f, f.send(t, f.id, f.headers()))
	undoRouteRemoved(t, f, result, 1, 0)
	require.Empty(t, result.KeptItems)
	j := f.journal(t)
	require.Equal(t, omnpkg.JournalRolledBack, j.State)
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy, "D8-11: never the automatic policy")
	require.NoDirExists(t, filepath.Join(f.dir(), omnpkg.StagingPrivateDir), "B8R-30: private files go after complete Undo")
	// Reload/lost-answer readback is a real GET, not a manufactured state.
	r := f.request(t, http.MethodGet, "/api/v1/packages/import/"+f.id, nil, f.headers())
	w := httptest.NewRecorder()
	f.chain.ServeHTTP(w, r)
	read := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	undoRouteStatus(t, read, http.StatusOK, "")
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(read.Body, &state))
	require.Equal(t, gen.PackageImportStateStateUndone, state.State)
	undoRouteAlreadyUndone(t, f)
}

// Q139 A / D8-14 / B8R-22 / CA ruling 79: closed at equality; no sleep.
// Mutants: 24-hour window, grace after the deadline, or deadline off by one.
func TestPackageUndo_ExpiredAfterSevenDays(t *testing.T) {
	require.Equal(t, 7*24*time.Hour, omnpkg.UndoWindow, "Q139 A fixes seven days; do not mirror a wrong constant")
	for _, tc := range []struct {
		name   string
		delta  time.Duration
		status int
		code   string
	}{
		{"last nanosecond inside the window", -time.Nanosecond, http.StatusOK, ""},
		{"at the seven-day deadline", 0, http.StatusNotFound, "import_not_found"},
		{"after seven days", time.Nanosecond, http.StatusNotFound, "import_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUndoRouteFixture(t, 1)
			before := b2WriteImage(t, f.api.homePath)
			f.now = f.at.Add(7*24*time.Hour + tc.delta)
			got := f.send(t, f.id, f.headers())
			undoRouteStatus(t, got, tc.status, tc.code)
			if tc.status == http.StatusOK {
				undoRouteRemoved(t, f, undoRouteResult(t, f, got), 0)
			} else {
				require.Equal(t, before, b2WriteImage(t, f.api.homePath), "expired Undo cannot remove or rewrite imported items")
			}
		})
	}
}

// D8-11: use a real post-apply edit, not a mocked Changed return. Correct:
// preserve it byte-for-byte, remove the clean sibling. Mutant: automatic undo.
func TestPackageUndo_EditedItemIsKept(t *testing.T) {
	f := newUndoRouteFixture(t, 2)
	b2EditSettings(t, f.api, f.ids[0])
	path := filepath.Join(agentstore.RecordsDir(f.api.homePath), f.ids[0]+".json")
	edited := fileBytes(t, path)
	result := undoRouteResult(t, f, f.send(t, f.id, f.headers()))
	undoRouteRemoved(t, f, result, 1)
	require.Len(t, result.KeptItems, 1)
	kept := result.KeptItems[0]
	require.Equal(t, "agent:b2-source-00", kept.Ref)
	require.Equal(t, "agent", kept.Kind)
	require.Equal(t, f.names[0], kept.Name)
	require.Equal(t, "changed_since_import", string(kept.Reason))
	require.Equal(t, edited, fileBytes(t, path), "the person's edited record stays byte-for-byte")
	require.FileExists(t, filepath.Join(f.api.homePath, "agents", f.ids[0], "SOUL.md"))
	require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.ids[0], "a kept agent stays on its team")
	undoRouteAlreadyUndone(t, f)
}

// undoRouteAsync never asserts from the worker goroutine. Cleanup releases
// the edge pause and JOINS the handler before process-wide seams are restored.
func undoRouteAsync(t *testing.T, f *undoRouteFixture, req *http.Request, release chan struct{}) (<-chan packageHTTP, func()) {
	t.Helper()
	done := make(chan struct{})
	result := make(chan packageHTTP, 1)
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	go func() {
		defer close(done)
		w := newPackageDeadlineRecorder()
		f.chain.ServeHTTP(w, req)
		result <- packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	}()
	t.Cleanup(func() {
		resume()
		select {
		case <-done:
		case <-time.After(packageCallTimeout):
			t.Error("Undo/apply handler did not join after its filesystem/gate pause was released")
		}
	})
	return result, resume
}

func undoRouteAwaitPause(t *testing.T, entered <-chan struct{}, result <-chan packageHTTP) {
	t.Helper()
	select {
	case <-entered:
	case got := <-result:
		undoRouteStatus(t, got, http.StatusOK, "")
		t.Fatal("BLOCKED: handler never reached the durable reverse/apply pause — required to prove B8R-22 serialization")
	case <-time.After(packageCallTimeout):
		t.Fatal("handler failed to reach the deterministic B8R-22 pause")
	}
}

func undoRouteAwaitResult(t *testing.T, result <-chan packageHTTP) packageHTTP {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(packageCallTimeout):
		t.Fatal("handler failed to finish after the deterministic pause was released")
		return packageHTTP{}
	}
}

// B8R-22: share apply/undo exclusion through the entire reverse operation.
// Mutants: a separate Undo gate, or release before durable reversal completes.
func TestPackageUndo_Serialized(t *testing.T) {
	t.Run("another apply is running", func(t *testing.T) {
		f := newUndoRouteFixture(t, 1)
		busy := b2Preview(t, f.api, "Concurrent apply").StagingId
		entered, release := make(chan struct{}), make(chan struct{})
		reg := f.api.packageRegistry()
		prev := reg.AfterBeginApply
		t.Cleanup(func() { reg.AfterBeginApply = prev })
		reg.AfterBeginApply = func(id string) {
			if id == busy {
				close(entered)
				<-release
			}
		}
		r := f.request(t, http.MethodPost, "/api/v1/packages/import/"+busy+"/apply", strings.NewReader(b2ApplyBody(t, f.ws)), f.headers())
		result, resume := undoRouteAsync(t, f, r, release)
		undoRouteAwaitPause(t, entered, result)
		before := b2WriteImage(t, f.api.homePath)
		undoRouteStatus(t, f.send(t, f.id, f.headers()), http.StatusConflict, "import_in_progress")
		require.Equal(t, before, b2WriteImage(t, f.api.homePath), "busy Undo removes nothing")
		resume()
		undoRouteStatus(t, undoRouteAwaitResult(t, result), http.StatusOK, "")
		undoRouteRemoved(t, f, undoRouteResult(t, f, f.send(t, f.id, f.headers())), 0)
	})
	t.Run("another Undo is running", func(t *testing.T) {
		f := newUndoRouteFixture(t, 1)
		entered, release := make(chan struct{}), make(chan struct{})
		var paused atomic.Bool
		restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
			if dir != f.dir() {
				return nil
			}
			j, err := omnpkg.ReadJournal(dir)
			if err != nil {
				return err
			}
			if j.State == omnpkg.JournalRollingBack && j.UndoPolicy == omnpkg.UndoPerson && paused.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			return nil
		})
		t.Cleanup(restore)
		r := f.request(t, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil, f.headers())
		result, resume := undoRouteAsync(t, f, r, release)
		undoRouteAwaitPause(t, entered, result)
		before := b2WriteImage(t, f.api.homePath)
		undoRouteStatus(t, f.send(t, f.id, f.headers()), http.StatusConflict, "import_in_progress")
		require.Equal(t, before, b2WriteImage(t, f.api.homePath), "concurrent Undo cannot act twice")
		resume()
		undoRouteRemoved(t, f, undoRouteResult(t, f, undoRouteAwaitResult(t, result)), 0)
		undoRouteAlreadyUndone(t, f)
	})
}

// Refuse the actual mark durability write (not the initial reverse intent),
// so the real guard cannot start a removal; the route must report incomplete.
func undoRouteFailMarks(t *testing.T, f *undoRouteFixture) *int {
	t.Helper()
	calls := new(int)
	restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != f.dir() {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		if err != nil {
			return err
		}
		if j.State == omnpkg.JournalRollingBack && j.UndoPolicy == omnpkg.UndoPerson && len(j.UndoMarks) > 0 {
			(*calls)++
			return errors.New("CANARY_UNDO_MARK_SYNC")
		}
		return nil
	})
	t.Cleanup(restore)
	return calls
}

// B8R-22 and B8R-30: actual audit sink delta, not a fake returning configured
// entries. Correct: exactly one per handler exit. Mutants: omit error audit,
// double-audit success, or leak opaque private bytes into the entry.
func TestPackageUndoAuditEveryOutcome(t *testing.T) {
	for _, name := range []string{"complete", "partial", "unknown", "busy", "already undone", "incomplete"} {
		t.Run(name, func(t *testing.T) {
			count := 1
			if name == "partial" {
				count = 2
			}
			f := newUndoRouteFixture(t, count)
			id, status, code := f.id, http.StatusOK, ""
			var markCalls *int
			switch name {
			case "partial":
				b2EditSettings(t, f.api, f.ids[0])
			case "unknown":
				id, status, code = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", http.StatusNotFound, "import_not_found"
				_, err := os.Stat(filepath.Join(f.api.packageStagingBase(), id))
				require.ErrorIs(t, err, os.ErrNotExist, "fixture: unknown really has no staging folder")
			case "busy":
				busy := b2Preview(t, f.api, "Busy apply").StagingId
				require.NoError(t, f.api.packageRegistry().BeginApply(busy))
				status, code = http.StatusConflict, "import_in_progress"
			case "already undone":
				undoRouteResult(t, f, f.send(t, f.id, f.headers()))
				status, code = http.StatusConflict, "import_already_undone"
			case "incomplete":
				markCalls = undoRouteFailMarks(t, f)
				status, code = http.StatusInternalServerError, "import_rollback_incomplete"
			}
			before := len(readPackageAuditEntries(t, f.api.homePath))
			got := f.send(t, id, f.headers())
			undoRouteStatus(t, got, status, code)
			if status == http.StatusOK {
				result := undoRouteResult(t, f, got)
				if name == "partial" {
					undoRouteRemoved(t, f, result, 1)
					require.Len(t, result.KeptItems, 1)
					require.Equal(t, "changed_since_import", string(result.KeptItems[0].Reason))
				} else {
					undoRouteRemoved(t, f, result, 0)
					require.Empty(t, result.KeptItems)
				}
			}
			if markCalls != nil {
				require.Positive(t, *markCalls, "instrument: the real mark durability write reached the injected failure")
				require.Equal(t, omnpkg.JournalRollbackIncomplete, f.journal(t).State)
				require.NotContains(t, string(got.Body), "CANARY_UNDO_MARK_SYNC", "B8R-30: no filesystem error value")
			}
			entries := readPackageAuditEntries(t, f.api.homePath)
			require.Len(t, entries, before+1, "B8R-22: exactly one audit entry for this Undo outcome")
			e := entries[before]
			require.Equal(t, "undo-route-user", e.User, "the audit names the signed-in actor")
			require.Equal(t, id, e.Details["staging_id"], "the operation ID is the requested staging ID")
			raw, err := json.Marshal(e)
			require.NoError(t, err)
			require.NotContains(t, string(raw), undoRoutePrivateCanary)
			require.NotContains(t, string(raw), "CANARY_UNDO_MARK_SYNC")
		})
	}
}

// The current generated Undo result lacks warnings (ruling 70 is not landed
// here). Inspect generic JSON rather than invent a non-generated wire type or
// reference a nonexistent Go field. Missing warnings must stay a loud failure.
func undoRouteAuditWarning(t *testing.T, got packageHTTP, want string) {
	t.Helper()
	doc := b2JSON(t, got.Body)
	warnings, ok := doc["warnings"].([]any)
	require.True(t, ok, "ruling 70: Undo answer must carry a warnings array; body=%s", got.Body)
	codes := []string{}
	for _, raw := range warnings {
		w, ok := raw.(map[string]any)
		require.True(t, ok, "warning is an object")
		code, ok := w["code"].(string)
		require.True(t, ok, "warning has its code")
		if code == "audit_off" || code == "audit_failed" {
			codes = append(codes, code)
		}
	}
	require.Equal(t, []string{want}, codes, "ruling 70: one correct audit warning, never both or duplicates")
}

// Ruling 70: separate absent logger and failed write. Correct: successful
// Undo with one truthful warning. Mutants: silence, emit both, or roll back.
func TestPackageUndoAuditOffAndFailed(t *testing.T) {
	t.Run("audit is off", func(t *testing.T) {
		f := newUndoRouteFixture(t, 1)
		setPackageAuditLog(t, f.api, false)
		f.api.auditor = nil
		require.Nil(t, f.api.agentLoop.AuditLogger(), "fixture: no fallback logger")
		before := auditJSONLLines(t, f.api.homePath)
		got := f.send(t, f.id, f.headers())
		undoRouteRemoved(t, f, undoRouteResult(t, f, got), 0)
		undoRouteAuditWarning(t, got, "audit_off")
		require.Equal(t, before, auditJSONLLines(t, f.api.homePath), "audit off writes no entry")
	})
	t.Run("audit is on but its write fails", func(t *testing.T) {
		f := newUndoRouteFixture(t, 1)
		calls := 0
		packageT5.AuditWrite = func(_ string, fields map[string]string) error {
			calls++
			require.Equal(t, f.id, fields["staging_id"])
			return errors.New("CANARY_UNDO_AUDIT_ERROR")
		}
		got := f.send(t, f.id, f.headers())
		undoRouteRemoved(t, f, undoRouteResult(t, f, got), 0)
		undoRouteAuditWarning(t, got, "audit_failed")
		require.Equal(t, 1, calls, "one failed audit attempt, no silent omission or duplicate")
		require.Equal(t, omnpkg.JournalRolledBack, f.journal(t).State, "audit failure does not reverse a successful Undo")
		require.NotContains(t, string(got.Body), "CANARY_UNDO_AUDIT_ERROR", "never send sink error values")
	})
}
