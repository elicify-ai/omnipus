package gateway

// #1094 B8 add-on to packages_undo_route_red_test.go; same RED author.
// Independent oracles: B8R-22/27/30, D8-10/11/14/15, base U2a,
// B8-S-38, CA rulings 70 and 77–81. No production or generated edits.
// GREEN and real-implementation mutation proof are deferred to separate CHECK.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func undoAddonHTTP(t *testing.T, f *undoRouteFixture, method, path, body string) packageHTTP {
	t.Helper()
	var r = f.request(t, method, path, nil, f.headers())
	if body != "" {
		r = f.request(t, method, path, strings.NewReader(body), f.headers())
	}
	w := newPackageDeadlineRecorder()
	f.chain.ServeHTTP(w, r)
	got := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	undoRouteNoSecrets(t, got)
	return got
}

func undoAddonReadStatus(t *testing.T, got packageHTTP, status int, code string) {
	t.Helper()
	if got.Code == http.StatusNotImplemented && packageErrCode(decodePackageErr(t, got.Body)) == omnpkg.CodeNotBuilt {
		t.Fatalf("BLOCKED: single-import GET readback not implemented — required by B8R-22/B8-S-38 and ruling 77; want HTTP %d code %q, got 501 not_built", status, code)
	}
	require.Equal(t, status, got.Code, "B8-S-38: GET result; body=%s", got.Body)
	if code != "" {
		requirePackageStatus(t, got, status, code)
	}
}

func undoAddonGetState(t *testing.T, f *undoRouteFixture, want string) gen.PackageImportState {
	t.Helper()
	before := b2WriteImage(t, f.api.homePath)
	journal := fileBytes(t, b2JournalPath(f.api.homePath, f.id))
	got := undoAddonHTTP(t, f, http.MethodGet, "/api/v1/packages/import/"+f.id, "")
	undoAddonReadStatus(t, got, http.StatusOK, "")
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &state), "GET uses the generated carrier")
	require.Equal(t, want, string(state.State), "server readback derives the settled outcome")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "readback never reapplies or removes anything")
	require.Equal(t, journal, fileBytes(t, b2JournalPath(f.api.homePath, f.id)), "readback does not rewrite the journal")
	return state
}

func undoAddonSingleEnum(t *testing.T, want string) {
	t.Helper()
	require.True(t, gen.PackageImportStateState("committed").Valid(), "instrument: known generated state is valid")
	require.False(t, gen.PackageImportStateState("not-a-package-state").Valid(), "instrument: enum rejects an unknown value")
	if !gen.PackageImportStateState(want).Valid() {
		t.Fatalf("BLOCKED: PackageImportState.state lacks %q (BE4 contract enum); the server must derive it from rolled_back/person/kept evidence — required by ruling 77, not a new journal state", want)
	}
}

func undoAddonListEnum(t *testing.T, want string) {
	t.Helper()
	require.True(t, gen.PackageImportSummaryState("committed").Valid(), "instrument: known list state is valid")
	require.False(t, gen.PackageImportSummaryState("not-a-package-state").Valid(), "instrument: list enum rejects an unknown value")
	if !gen.PackageImportSummaryState(want).Valid() {
		t.Fatalf("BLOCKED: PackageImportSummary.state lacks %q (BE4 contract enum); server derivation is required by rulings 80/81 with ruling 79's closed equality", want)
	}
}

// A second real apply lets us reuse the original authenticated fixture without
// changing its frozen-clock assertions. The membership hook advances ONLY time,
// before the actual commit; it does not replace publication or the journal.
func newUndoAddonLaterCommit(t *testing.T) (*undoRouteFixture, time.Time, time.Time) {
	t.Helper()
	f := newUndoRouteFixture(t, 1)
	started := f.at.Add(4 * time.Hour)
	committed := started.Add(2 * time.Hour)
	f.now = started
	id := b2Preview(t, f.api, "Clock anchored agent").StagingId
	calls := 0
	packageT5.AfterMembershipWrite = func(wsID, _ string) {
		require.Equal(t, f.ws, wsID, "clock hook belongs to the real destination")
		calls++
		f.now = committed
	}
	got := callPackageApply(t, f.api, id, b2ApplyBody(t, f.ws))
	packageT5.AfterMembershipWrite = nil
	require.Equal(t, http.StatusOK, got.Code, "fixture: delayed real commit; body=%s", got.Body)
	require.Equal(t, 1, calls, "instrument: time advanced between apply start and commit")
	res := decodeApplyResult(t, got)
	require.Len(t, res.Created, 1)
	require.Equal(t, "Clock anchored agent", res.Created[0].Name)
	require.Equal(t, "b2-source-00", res.Created[0].SourceId)
	require.NotNil(t, res.UndoUntil, "D8-14: real apply returns its committed deadline")
	require.True(t, committed.Add(7*24*time.Hour).Equal(*res.UndoUntil), "F2: undo_until is commit + seven days, not apply start or a production-constant mirror")
	f.id, f.ids, f.names = id, []string{res.Created[0].NewId}, []string{"Clock anchored agent"}
	f.at = committed
	j := f.journal(t)
	require.NotNil(t, j.CommittedAt)
	require.True(t, committed.Equal(*j.CommittedAt), "fixture: distinct commit time was really persisted")
	require.NotEqual(t, started, *j.CommittedAt, "fixture discriminates the start-time mutant")
	require.Equal(t, omnpkg.JournalDone, j.State)
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.ids[0]+".json"))
	require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.ids[0])
	return f, started, committed
}

// F2, D8-14, B8R-22, ruling 79. Mutants: anchor to start/request time or <=.
func TestPackageUndoAddon_DeadlineAnchoredAtCommit(t *testing.T) {
	for _, atDeadline := range []bool{false, true} {
		name := "after_start_based_deadline_but_before_commit_based_deadline"
		if atDeadline {
			name = "at_actual_commit_based_deadline"
		}
		t.Run(name, func(t *testing.T) {
			f, started, committed := newUndoAddonLaterCommit(t)
			deadline := committed.Add(7 * 24 * time.Hour)
			f.now = started.Add(7*24*time.Hour + time.Hour)
			status, code := http.StatusOK, ""
			if atDeadline {
				f.now, status, code = deadline, http.StatusNotFound, "import_not_found"
			}
			require.NotEqual(t, committed, f.now, "fixture also discriminates the request-time anchor")
			if !atDeadline {
				state := undoAddonGetState(t, f, "committed")
				require.NotNil(t, state.UndoUntil)
				require.True(t, deadline.Equal(*state.UndoUntil), "GET must return the original commit-based deadline, not slide it")
			}
			before := b2WriteImage(t, f.api.homePath)
			got := f.send(t, f.id, f.headers())
			undoRouteStatus(t, got, status, code)
			if atDeadline {
				require.Equal(t, before, b2WriteImage(t, f.api.homePath), "closed window changes nothing")
			} else {
				undoRouteRemoved(t, f, undoRouteResult(t, f, got), 0)
			}
		})
	}
}

// F4: strict staging-directory sync is the SINGLE available person-Undo
// durability/pause seam. RecoveryLeave is startup-only; SyncDir targets other
// directories. Never turn an unreached injection into a product-failure claim.
func undoAddonFaultReached(t *testing.T, got packageHTTP, calls int, phase string) {
	t.Helper()
	if got.Code == http.StatusNotImplemented {
		undoRouteStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	}
	if calls == 0 {
		t.Fatalf("BLOCKED: %s durability injection was not reached; the single staging-directory sync seam cannot prove this case — reconcile the fixture, not a product failure; required by D8-10/15 and U2a", phase)
	}
}

// U2a step 2: failed marks persistence precedes EVERY destructive store call.
func TestPackageUndoAddon_MarksFailureDefersWithoutRemoval(t *testing.T) {
	f := newUndoRouteFixture(t, 2)
	before := b2WriteImage(t, f.api.homePath)
	calls := undoRouteFailMarks(t, f)
	got := f.send(t, f.id, f.headers())
	undoAddonFaultReached(t, got, *calls, "person marks")
	undoRouteStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	details, ok := b2JSON(t, got.Body)["details"].(map[string]any)
	require.True(t, ok, "U2a: incomplete answer carries details")
	require.Equal(t, true, details["deferred"], "failed marks persistence explicitly defers removal")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "nothing was removed or rewritten after marks persistence failed")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, f.journal(t).State)
	require.NotContains(t, string(got.Body), "CANARY_UNDO_MARK_SYNC", "B8R-30: durability error contents stay private")
}

func undoAddonFailInitialIntent(t *testing.T, f *undoRouteFixture) (*int, func()) {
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
		if j.State == omnpkg.JournalRollingBack && j.UndoPolicy == omnpkg.UndoPerson && len(j.UndoMarks) == 0 {
			(*calls)++
			return errors.New("CANARY_UNDO_INITIAL_INTENT_SYNC")
		}
		return nil
	})
	t.Cleanup(restore)
	return calls, restore
}

// D8-15: the initial intent is retried once, with no live reverse step; after
// removing the fault the person can press again. No prescribed failed-journal
// bytes: the sync seam may leave renamed but not-yet-durable bytes behind.
func TestPackageUndoAddon_InitialReverseWriteFailureCanRetry(t *testing.T) {
	f := newUndoRouteFixture(t, 2)
	before := b2WriteImage(t, f.api.homePath)
	calls, restore := undoAddonFailInitialIntent(t, f)
	got := f.send(t, f.id, f.headers())
	undoAddonFaultReached(t, got, *calls, "initial rolling_back")
	undoRouteStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, 2, *calls, "D8-15: first rolling_back write plus exactly one retry")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "no reverse step after the intent failed to become durable")
	require.NotContains(t, string(got.Body), "CANARY_UNDO_INITIAL_INTENT_SYNC")
	restore()
	undoRouteRemoved(t, f, undoRouteResult(t, f, f.send(t, f.id, f.headers())), 1, 0)
	require.Equal(t, 2, *calls, "fixture: retry request ran with the fault removed")
	undoRouteAlreadyUndone(t, f)
}

// B8-S-38, not the superseded GET staging_not_found contract text.
func TestPackageUndoAddon_GetCommittedAndExpired(t *testing.T) {
	for _, delta := range []time.Duration{0, time.Nanosecond} {
		t.Run(fmt.Sprintf("expiry_offset_%dns", delta.Nanoseconds()), func(t *testing.T) {
			f := newUndoRouteFixture(t, 1)
			f.now = f.at.Add(time.Hour)
			state := undoAddonGetState(t, f, "committed")
			require.NotNil(t, state.UndoUntil, "before Undo, committed GET carries undo_until")
			require.True(t, f.at.Add(7*24*time.Hour).Equal(*state.UndoUntil), "exact seven days from the persisted commit")
			before := b2WriteImage(t, f.api.homePath)
			f.now = f.at.Add(7*24*time.Hour + delta)
			undoAddonGetState(t, f, "expired")
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "expiry readback never removes live imported items")
			// CA 92: no sweep schedule is asserted; invoke real maintenance explicitly.
			require.Empty(t, f.api.packageRegistry().Sweep(), "expired completed import is not unfinished cleanup")
			require.NoFileExists(t, b2JournalPath(f.api.homePath, f.id), "CA 92: sweep removed the expired journal")
			got := undoAddonHTTP(t, f, http.MethodGet, "/api/v1/packages/import/"+f.id, "")
			undoAddonReadStatus(t, got, http.StatusNotFound, "import_not_found")
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "CA 92: sweep and post-sweep read remove no live imported items")
		})
	}
}

// CA84/B8R-22 + e167ed6/b949d70: import/request=undo; exact settled,
// refused and unfinished outcomes. Unfinished diagnostics are present,
// non-empty and distinct, never pinned by spelling.
func TestPackageUndoAddon_AuditOperationAndOutcome(t *testing.T) {
	failedSteps := make(map[string]any, 2)
	for _, name := range []string{"complete", "partial", "unknown", "busy", "expired", "already-undone", "marks-failed", "intent-failed"} {
		t.Run(name, func(t *testing.T) {
			count := 1
			if name == "partial" {
				count = 2
			}
			f := newUndoRouteFixture(t, count)
			id, status, code, outcome := f.id, http.StatusOK, "", "undone"
			var calls *int
			switch name {
			case "partial":
				b2EditSettings(t, f.api, f.ids[0])
				outcome = "partly_undone"
			case "unknown":
				id = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
				status, code, outcome = http.StatusNotFound, "import_not_found", "refused"
			case "busy":
				busy := b2Preview(t, f.api, "Audit busy apply").StagingId
				require.NoError(t, f.api.packageRegistry().BeginApply(busy))
				status, code, outcome = http.StatusConflict, "import_in_progress", "refused"
			case "expired":
				f.now = f.at.Add(7 * 24 * time.Hour)
				status, code, outcome = http.StatusNotFound, "import_not_found", "refused"
			case "already-undone":
				undoRouteResult(t, f, f.send(t, f.id, f.headers()))
				status, code, outcome = http.StatusConflict, "import_already_undone", "refused"
			case "marks-failed":
				calls = undoRouteFailMarks(t, f)
				status, code, outcome = http.StatusInternalServerError, "import_rollback_incomplete", "rollback_incomplete"
			case "intent-failed":
				calls, _ = undoAddonFailInitialIntent(t, f)
				status, code, outcome = http.StatusInternalServerError, "import_rollback_incomplete", "rollback_incomplete"
			}
			before := len(readPackageAuditEntries(t, f.api.homePath))
			got := f.send(t, id, f.headers())
			if calls != nil {
				undoAddonFaultReached(t, got, *calls, name)
			}
			undoRouteStatus(t, got, status, code)
			entries := readPackageAuditEntries(t, f.api.homePath)
			require.Len(t, entries, before+1, "B8R-22: exactly one real sink entry per requested Undo outcome")
			e := entries[before]
			require.Equal(t, "undo-route-user", e.User, "signed-in actor, not an anonymous/default principal")
			require.Equal(t, id, e.Details["staging_id"], "requested operation ID")
			require.Equal(t, "import", e.Details["operation"], "CA84/B8R-22: person Undo uses the import audit operation")
			require.Equal(t, "undo", e.Details["request"], "CA84/B8R-22: distinguish person Undo from forward import/recovery")
			require.Equal(t, outcome, e.Details["outcome"], "CA84/B8R-22: exact per-case outcome")
			if outcome == "refused" {
				require.Equal(t, code, e.Details["code"], "CA84/B8R-22: refused audit code matches the specified HTTP answer")
			}
			if name == "marks-failed" || name == "intent-failed" {
				failedStep, present := e.Details["failed_step"]
				require.True(t, present, "CA84/b949d70: unfinished Undo names its failed step")
				require.NotEmpty(t, failedStep, "CA84/b949d70: failed_step is non-empty")
				failedSteps[name] = failedStep
			}
			raw, err := json.Marshal(e)
			require.NoError(t, err)
			for _, private := range []string{undoRoutePrivateCanary, "CANARY_UNDO_MARK_SYNC", "CANARY_UNDO_INITIAL_INTENT_SYNC"} {
				require.NotContains(t, string(raw), private, "B8R-30: audit carries no private/error values")
			}
		})
	}
	marksStep, marksSelected := failedSteps["marks-failed"]
	intentStep, intentSelected := failedSteps["intent-failed"]
	if marksSelected && intentSelected {
		require.NotEqual(t, marksStep, intentStep, "CA84/b949d70: marks and first-intent failures name different failed steps")
	}
}

// F5: optional target_id is listed by the contract and identifies this kept
// installed item, not its bundle source ID. Keep the original test unchanged.
func TestPackageUndoAddon_KeptTargetID(t *testing.T) {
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
	require.NotNil(t, kept.TargetId, "F5: kept installed item carries target_id")
	require.Equal(t, f.ids[0], *kept.TargetId, "target_id is this install's ID, not source_id/ref")
	require.Equal(t, edited, fileBytes(t, path), "kept edited record remains byte-for-byte")
	require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.ids[0])
}

func undoAddonEmptyWarnings(t *testing.T, doc map[string]any) {
	t.Helper()
	if warnings, present := doc["warnings"]; present {
		list, ok := warnings.([]any)
		require.True(t, ok, "CA 99: optional warnings is an array when present, never null or another shape")
		require.Len(t, list, 0, "CA 99: written audit has no warnings, including audit_off, audit_failed or unrelated codes")
	}
}

func TestPackageUndoAddon_AuditSuccessHasEmptyWarnings(t *testing.T) {
	f := newUndoRouteFixture(t, 1)
	require.NotNil(t, f.api.packageAuditLogger(), "fixture: audit logger really exists")
	require.True(t, f.api.agentLoop.GetConfig().Sandbox.AuditLog, "fixture: audit is on")
	before := len(readPackageAuditEntries(t, f.api.homePath))
	got := f.send(t, f.id, f.headers())
	undoRouteRemoved(t, f, undoRouteResult(t, f, got), 0)
	entries := readPackageAuditEntries(t, f.api.homePath)
	require.Len(t, entries, before+1, "real audit write succeeded, not a configured AuditWrite result")
	require.Equal(t, "import", entries[before].Details["operation"])
	require.Equal(t, "undo", entries[before].Details["request"])
	require.Equal(t, "undone", entries[before].Details["outcome"])
	if warnings, present := b2JSON(t, got.Body)["warnings"]; present {
		list, ok := warnings.([]any)
		require.True(t, ok, "CA 99: optional warnings is an array when present, never null or another shape")
		require.Len(t, list, 0, "CA 99: written audit has no warnings, including audit_off, audit_failed or unrelated codes")
	}
}

// This TEST-ONLY binding starts real failed-apply cleanup on this same gateway
// and pauses its final journal sync while the real runtime reservation is held.
// It registers release/join with t; it never just sets NeedsCleanup (ruling 122).
var undoAddonStartRunningCleanup = undoAddonRealRunningCleanup

func TestPackageUndoAddon_CleanupRunningRefusesUndo(t *testing.T) {
	if undoAddonStartRunningCleanup == nil {
		t.Fatal("BLOCKED: running-cleanup test fixture binding is unavailable — required by B8R-22/ruling 122 point 3 for 409 import_in_progress; NeedsCleanup is pending work, startup recovery is not concurrent runtime cleanup")
	}
	f := newUndoRouteFixture(t, 1)
	release := undoAddonStartRunningCleanup(t, f)
	require.NotNil(t, release, "fixture must release and join actual held cleanup")
	before := b2WriteImage(t, f.api.homePath)
	undoRouteStatus(t, f.send(t, f.id, f.headers()), http.StatusConflict, "import_in_progress")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "Undo cannot mutate while cleanup owns the shared gate")
	release()
	undoRouteRemoved(t, f, undoRouteResult(t, f, f.send(t, f.id, f.headers())), 0)
}

func undoAddonSettlement(t *testing.T, f *undoRouteFixture, partial bool) {
	t.Helper()
	j := f.journal(t)
	require.Equal(t, omnpkg.JournalRolledBack, j.State, "ruling 77: no stored partly_undone journal state")
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy, "persisted person policy, never automatic")
	kept := []string{}
	for _, it := range j.Items {
		if it.State == omnpkg.ItemStateKept {
			kept = append(kept, it.Ref)
		}
	}
	want := []string{}
	if partial {
		want = []string{"agent:b2-source-00"}
	}
	require.Equal(t, want, kept, "ruling 77: exactly the kept-item evidence of this complete/partial fixture")
}

func TestPackageUndoAddon_GetDerivedUndoState(t *testing.T) {
	for _, partial := range []bool{true, false} {
		want, count := "undone", 1
		if partial {
			want, count = "partly_undone", 2
		}
		t.Run(want, func(t *testing.T) {
			undoAddonSingleEnum(t, want)
			f := newUndoRouteFixture(t, count)
			if partial {
				b2EditSettings(t, f.api, f.ids[0])
			}
			result := undoRouteResult(t, f, f.send(t, f.id, f.headers()))
			if partial {
				undoRouteRemoved(t, f, result, 1)
				require.Len(t, result.KeptItems, 1)
			} else {
				undoRouteRemoved(t, f, result, 0)
				require.Empty(t, result.KeptItems)
			}
			undoAddonSettlement(t, f, partial)
			undoAddonGetState(t, f, want)
			undoRouteAlreadyUndone(t, f)
		})
	}
}

const undoAddonStrayBytes = "CANARY_UNVERIFIED_ROOM_FILE_1094"

// not-wire-format: test fixture locations, never a response substitute.
// The room belongs to an EXISTING owner, so removing the verified imported
// agent cannot legitimately delete these retained files with its home.
type undoAddonUnverifiedSetup struct {
	f         *undoRouteFixture
	room, ref string
}

// This single TEST-ONLY binding must use a real registered kind, seed exactly
// the supplied room paths with undoAddonStrayBytes, and cause the REAL engine
// to call RunContext.KeepUnverified. Person mode returns a real committed
// import with one removable agent; automatic mode returns a real staged bundle
// whose later apply step fails after those additions. Never return wire results
// or replace the route/loop. Ruling 122 assigns the remaining test binding to
// the test author, not to the already-built KeepUnverified production API.
var undoAddonBuildUnverified = undoAddonRealUnverified

func undoAddonUnverified(t *testing.T, automatic bool, count int) (undoAddonUnverifiedSetup, []string) {
	t.Helper()
	if undoAddonBuildUnverified == nil {
		t.Fatal("BLOCKED: real-kind unverified-file test fixture is not bound — required by ruling 78/B5-R5-03 and ruling 122 point 3; this guard checks the test binding, not production KeepUnverified availability")
	}
	paths := make([]string, count)
	for i := range paths {
		paths[i] = fmt.Sprintf("work/unverified-%03d.md", i)
	}
	s := undoAddonBuildUnverified(t, automatic, paths)
	require.NotNil(t, s.f, "fixture must return the actual gateway/import")
	require.NotEmpty(t, s.ref, "fixture records the imported item's real bundle ref")
	require.NotContains(t, s.ref, "/", "ruling 80: ref is unambiguously split from room path")
	require.NotEmpty(t, s.room, "fixture records the existing owner's real room")
	for _, path := range paths {
		name := filepath.Join(s.room, filepath.FromSlash(path))
		if automatic {
			// CA173 O3: this caller has not applied yet. The real pre-Write
			// hook checks these exact seeded bytes after its own apply Plan;
			// undoAddonStraysRemain still checks retention after the Undo.
			require.NoFileExists(t, name, "instrument: automatic fixture does not seed before its actual apply Plan")
		} else {
			require.Equal(t, undoAddonStrayBytes, string(fileBytes(t, name)), "instrument: actual unverified file exists before Undo")
		}
	}
	if !automatic {
		require.Len(t, s.f.ids, 1, "fixture: exactly one real verified imported agent")
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(s.f.api.homePath), s.f.ids[0]+".json"))
		require.Equal(t, omnpkg.JournalDone, s.f.journal(t).State, "person fixture really committed")
	}
	return s, paths
}

func undoAddonLeftovers(t *testing.T, doc map[string]any, ref string, paths []string) {
	t.Helper()
	left, ok := doc["leftovers"].([]any)
	if !ok {
		t.Fatal("BLOCKED: leftovers array missing (BE4 carrier) — required by rulings 78/80 on this answer")
	}
	count, ok := doc["leftover_count"]
	if !ok {
		t.Fatal("BLOCKED: leftover_count missing (BE4 carrier) — required by ruling 80 on both answers")
	}
	require.Equal(t, float64(len(paths)), count, "ruling 80: full count, not the truncated list length")
	require.Len(t, left, min(len(paths), 50), "ruling 80: list capped at exactly 50 entries")
	allowed := map[string]bool{}
	for _, path := range paths {
		allowed["unverified_addition:"+ref+"/"+path] = true
	}
	seen := map[string]bool{}
	for _, raw := range left {
		entry, ok := raw.(string)
		require.True(t, ok, "leftover is a string, not an item or warning object")
		require.True(t, allowed[entry], "exact code/ref/room-relative path; no host path or undeclared file: %q", entry)
		require.False(t, seen[entry], "no duplicate can consume a capped-list slot: %q", entry)
		seen[entry] = true
	}
	if len(paths) == 1 {
		require.Equal(t, []any{"unverified_addition:" + ref + "/" + paths[0]}, left, "ruling 78: exactly the one named file")
	}
}

func undoAddonStraysRemain(t *testing.T, s undoAddonUnverifiedSetup, paths []string) {
	t.Helper()
	require.NoFileExists(t, filepath.Join(s.room, "work", undoAddonVerifiedWorkName), "instrument: the real work-files inverse removed its independently verified control")
	for _, path := range paths {
		require.Equal(t, undoAddonStrayBytes, string(fileBytes(t, filepath.Join(s.room, filepath.FromSlash(path)))), "unverified file retained byte-for-byte")
	}
}

// The real unverified-file kind can also contribute removed rows. Check the
// exact independently known agent subset, without incorrectly demanding that a
// legitimate memory/other-kind row disappear from the response.
func undoAddonVerifiedAgentRemoved(t *testing.T, s undoAddonUnverifiedSetup, result gen.PackageImportUndoResult) {
	t.Helper()
	filtered := result
	filtered.RemovedItems = []gen.PackageItemRow{}
	for _, row := range result.RemovedItems {
		if row.Kind == "agent" {
			filtered.RemovedItems = append(filtered.RemovedItems, row)
		}
	}
	undoRouteRemoved(t, s.f, filtered, 0)
}

func TestPackageUndoAddon_KeepUnverifiedSucceeds(t *testing.T) {
	s, paths := undoAddonUnverified(t, false, 1)
	got := s.f.send(t, s.f.id, s.f.headers())
	result := undoRouteResult(t, s.f, got) // Exactly 200, not incomplete/500.
	undoAddonVerifiedAgentRemoved(t, s, result)
	require.Equal(t, 0, len(result.KeptItems), "ruling 78: stray file is not a fake kept item")
	doc := b2JSON(t, got.Body)
	undoAddonLeftovers(t, doc, s.ref, paths)
	undoAddonEmptyWarnings(t, doc) // No new unverified-file warning code.
	require.NotContains(t, string(got.Body), s.f.api.homePath, "no host path on the wire")
	require.NotContains(t, string(got.Body), s.room, "no absolute room path on the wire")
	undoAddonStraysRemain(t, s, paths)
}

func TestPackageUndoAddon_UnverifiedLeftoversDoNotMakeIncomplete(t *testing.T) {
	s, paths := undoAddonUnverified(t, false, 1)
	result := undoRouteResult(t, s.f, s.f.send(t, s.f.id, s.f.headers()))
	undoAddonVerifiedAgentRemoved(t, s, result)
	undoAddonStraysRemain(t, s, paths)
	j := s.f.journal(t)
	require.Equal(t, omnpkg.JournalRolledBack, j.State, "ruling 78: benign unverified leftovers NEVER make rollback_incomplete")
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
	undoRouteAlreadyUndone(t, s.f)
}

// Ruling 80: boundary neighbours and cap+1, on BOTH result carriers. The
// automatic branch is real POST apply with a late fault, not person Undo
// relabelled as automatic or a hand-crafted ErrorResponse.
func TestPackageUndoAddon_LeftoversCapAndFullCount(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		answer := "person"
		if automatic {
			answer = "automatic"
		}
		for _, count := range []int{49, 50, 51} {
			t.Run(fmt.Sprintf("%s_%d_files", answer, count), func(t *testing.T) {
				s, paths := undoAddonUnverified(t, automatic, count)
				var doc map[string]any
				if automatic {
					got := undoAddonHTTP(t, s.f, http.MethodPost, "/api/v1/packages/import/"+s.f.id+"/apply", b2ApplyBody(t, s.f.ws))
					requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
					var ok bool
					doc, ok = b2JSON(t, got.Body)["details"].(map[string]any)
					require.True(t, ok, "automatic rollback uses PackageImportUndoneDetails")
				} else {
					got := s.f.send(t, s.f.id, s.f.headers())
					undoAddonVerifiedAgentRemoved(t, s, undoRouteResult(t, s.f, got))
					doc = b2JSON(t, got.Body)
				}
				undoAddonLeftovers(t, doc, s.ref, paths)
				undoAddonStraysRemain(t, s, paths)
				if !automatic {
					j := s.f.journal(t)
					require.Equal(t, omnpkg.JournalRolledBack, j.State, "ruling 78: benign leftovers never mean incomplete")
					require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
				}
				// The automatic HTTP import_rolled_back code above proves its
				// completed outcome; do not require a retired journal to survive.
			})
		}
	}
}

func TestPackageUndoAddon_ListDerivedUndoState(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		undo, edit  bool
		delta       time.Duration
	}{
		{"partial", "partly_undone", true, true, 0},
		{"complete", "undone", true, false, 0},
		// Existing committed behavior is a positive control for the list reader.
		{"last_nanosecond_committed_control", "committed", false, false, 7*24*time.Hour - time.Nanosecond},
		{"at_deadline", "expired", false, false, 7 * 24 * time.Hour},
		{"after_deadline", "expired", false, false, 7*24*time.Hour + time.Nanosecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			undoAddonListEnum(t, tc.state)
			count := 1
			if tc.edit {
				count = 2
			}
			f := newUndoRouteFixture(t, count)
			if tc.edit {
				b2EditSettings(t, f.api, f.ids[0])
			}
			if tc.undo {
				undoRouteResult(t, f, f.send(t, f.id, f.headers()))
				undoAddonSettlement(t, f, tc.edit)
			}
			f.now = f.at.Add(tc.delta)
			// Keep the journal present: expired is a SERVER state while a record
			// exists, not a demand for a tombstone after a retention sweep.
			require.FileExists(t, b2JournalPath(f.api.homePath, f.id))
			got := undoAddonHTTP(t, f, http.MethodGet, "/api/v1/packages/imports", "")
			require.Equal(t, http.StatusOK, got.Code, "list readback; body=%s", got.Body)
			var list gen.PackageImportList
			require.NoError(t, json.Unmarshal(got.Body, &list))
			require.Len(t, list.Imports, 1, "server lists this retained import, including expired/partial outcomes")
			row := list.Imports[0]
			require.Equal(t, f.id, row.Id)
			require.Equal(t, tc.state, string(row.State), "rulings 80/81: list parity; no client-clock inference")
			require.True(t, f.at.Equal(row.ImportedAt), "list imported_at is the persisted commit")
			require.True(t, f.at.Add(7*24*time.Hour).Equal(row.UndoUntil), "list exact commit-based seven-day deadline")
			if tc.undo {
				undoRouteAlreadyUndone(t, f)
			}
		})
	}
}
