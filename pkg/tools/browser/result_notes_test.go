package browser

// result_notes_test.go — the contract of result_notes.go ("resultNotes
// ... JSON result: a field at the front; text and error results: a line at
// the end") and by "Tests go the agent's way": notes only work through
// registry.ExecuteWithContext, never when a test calls tool.Execute directly.
//
// Spec oracles:
//   - The notes belong to every browser result, whatever the tool, also a
//     failed or refused one (FR-002's "every later browser result names
//     downloads that ended since the last one"; FR-025's "every browser
//     result about such a page carries imitated_answers"; FR-026's limit note).
//   - In a JSON result the notes are fields at the FRONT (a later cut of a
//     long result does not reach them), and the result stays valid JSON.
//   - In a text or error result the notes are lines at the end.
//   - With no note the result is unchanged, byte for byte.
//
// The noter this file registers is guarded by a private context key this
// file's calls carry, so it stays silent for every other call in the package.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

type testsBaseNoteKey struct{}

// testsBaseRegisterNoteResults registers the file's noter exactly once. The
// noter returns whatever notes the calling context carries under
// testsBaseNoteKey{} — none for every call that is not this file's, so
// results elsewhere in the package are untouched.
func testsBaseRegisterNoteResults() {
	testsBaseNotersOnce.Do(func() {
		noteResults(func(ctx context.Context, _ turnScope) []resultNote {
			notes, _ := ctx.Value(testsBaseNoteKey{}).([]resultNote)
			return notes
		})
	})
}

var testsBaseNotersOnce sync.Once

// testsBaseCtxWithNotes returns an agent's call context that makes the
// registered noter return the given notes (nil = no note for this call).
func testsBaseCtxWithNotes(turnID string, notes ...resultNote) context.Context {
	ctx := testsBaseAgentCtx(turnID)
	if len(notes) == 0 {
		return ctx
	}
	return context.WithValue(ctx, testsBaseNoteKey{}, notes)
}

// The two notes the rows use, with values JSON can carry.
func testsBaseTwoNotes() []resultNote {
	return []resultNote{
		{name: "downloads_ended", value: []string{"report.csv"}},
		{name: "recording", value: "kept in recordings/2026-12-26-1010"},
	}
}

// TestResultNotes_JSONResultGetsNoteFieldsAtTheFront — a JSON result keeps
// being one JSON object; the notes stand in front of its own fields, so a
// later cut of a long result cannot drop them.
func TestResultNotes_JSONResultGetsNoteFieldsAtTheFront(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, mgr := testsBaseNoChromeRegistry(t)
	require.NotNil(t, mgr) // the manager is resolved; the call itself needs no Chrome

	result := registry.ExecuteWithContext(
		testsBaseCtxWithNotes("notes-json-1",
			resultNote{name: "downloads_ended", value: []string{"report.csv"}}),
		"browser_list_tabs", map[string]any{}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "browser_list_tabs must answer: %s", result.ForLLM)

	require.True(t, strings.HasPrefix(result.ForLLM, `{"downloads_ended":`),
		"the note must be a field at the very front of the JSON object, got: %s", result.ForLLM)
	require.True(t, json.Valid([]byte(result.ForLLM)),
		"the noted result must still be valid JSON, got: %s", result.ForLLM)

	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &out))
	require.Contains(t, out, "downloads_ended", "the note must survive as a field")
	require.Contains(t, out, "state", "the tool's own fields must survive")
	require.Contains(t, out, "tabs")

	require.Less(t, strings.Index(result.ForLLM, `"downloads_ended"`),
		strings.Index(result.ForLLM, `"state"`),
		"the note field must stand BEFORE the tool's own fields")
}

// TestResultNotes_TwoNotesOnJSONResult — two notes become two fields, in
// order, still at the front, still valid JSON.
func TestResultNotes_TwoNotesOnJSONResult(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)

	result := registry.ExecuteWithContext(
		testsBaseCtxWithNotes("notes-json-2", testsBaseTwoNotes()...),
		"browser_list_tabs", map[string]any{}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "%s", result.ForLLM)

	require.True(t, strings.HasPrefix(result.ForLLM, `{"downloads_ended":["report.csv"],"recording":`),
		"both notes must stand at the front in their order, got: %s", result.ForLLM)
	require.True(t, json.Valid([]byte(result.ForLLM)), "still valid JSON, got: %s", result.ForLLM)

	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &out))
	require.Contains(t, out, "downloads_ended")
	require.Contains(t, out, "recording")
	require.Contains(t, out, "state")
}

// TestResultNotes_TextResultGetsLinesAtTheEnd — a plain-text result keeps its
// text and gains the notes as lines at the end.
func TestResultNotes_TextResultGetsLinesAtTheEnd(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, mgr := testsBaseNoChromeRegistry(t)

	// A human holds the wheel: the call is deferred with a plain text
	// result — the deferral runs before any browser command, so this needs
	// no Chrome, and the result is neither JSON nor an error.
	require.True(t, mgr.Live().TakeControl(testSessionID, "test-human"),
		"test setup: taking the wheel must succeed")
	t.Cleanup(func() { mgr.Live().ReleaseControl(testSessionID, "test-human") })

	baseline := registry.ExecuteWithContext(testsBaseAgentCtx("notes-text-plain"),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, baseline)
	require.False(t, baseline.IsError, "a deferred call is not an error: %s", baseline.ForLLM)
	require.False(t, strings.HasPrefix(baseline.ForLLM, "{"),
		"test setup: the deferral must be a plain text result, got: %s", baseline.ForLLM)

	noted := registry.ExecuteWithContext(
		testsBaseCtxWithNotes("notes-text-noted", testsBaseTwoNotes()...),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, noted)

	want := baseline.ForLLM + "\ndownloads_ended: [\"report.csv\"]" +
		"\nrecording: \"kept in recordings/2026-12-26-1010\""
	require.Equal(t, want, noted.ForLLM,
		"a text result gains the notes as lines at the end, got: %s", noted.ForLLM)
}

// TestResultNotes_ErrorResultGetsLinesAtTheEnd — a failed call carries the
// notes too ("after every browser call that reached a browser, also a failed
// or refused one").
func TestResultNotes_ErrorResultGetsLinesAtTheEnd(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)

	baseline := registry.ExecuteWithContext(testsBaseAgentCtx("notes-err-plain"),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, baseline)
	require.True(t, baseline.IsError, "test setup: the unreachable browser must fail the call: %s", baseline.ForLLM)
	require.False(t, strings.HasPrefix(baseline.ForLLM, "{"),
		"test setup: this failure must be a text error, got: %s", baseline.ForLLM)

	noted := registry.ExecuteWithContext(
		testsBaseCtxWithNotes("notes-err-noted", testsBaseTwoNotes()...),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, noted)
	require.True(t, noted.IsError, "a noted error stays an error")

	want := baseline.ForLLM + "\ndownloads_ended: [\"report.csv\"]" +
		"\nrecording: \"kept in recordings/2026-12-26-1010\""
	require.Equal(t, want, noted.ForLLM,
		"an error result gains the notes as lines at the end, got: %s", noted.ForLLM)
}

// TestResultNotes_NoNoteLeavesTheResultUnchanged — with no note the result is
// what the tool returned, byte for byte, through the registry exactly as on a
// direct Execute.
func TestResultNotes_NoNoteLeavesTheResultUnchanged(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)

	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"JSON result", "browser_list_tabs", map[string]any{}},
		{"text result (deferred)", "browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The direct call: what the tool itself returns.
			tool, ok := registry.Get(tc.tool)
			require.True(t, ok, "test setup: %s must be registered", tc.tool)
			direct := tool.Execute(testsBaseAgentCtx("notes-direct"), tc.args)
			require.NotNil(t, direct)

			// Through the registry, with the noter present but returning
			// nothing for this call.
			through := registry.ExecuteWithContext(testsBaseAgentCtx("notes-registry"),
				tc.tool, tc.args, "", "", nil)
			require.NotNil(t, through)

			require.Equal(t, direct.ForLLM, through.ForLLM,
				"with no note the result text is unchanged, byte for byte")
			require.Equal(t, direct.ForUser, through.ForUser)
			require.Equal(t, direct.IsError, through.IsError)
			require.Equal(t, direct.Silent, through.Silent)
		})
	}
}

// TestResultNotes_NotesArriveThroughTheRegistryOnly — the notes are added by
// the registry's call path. A direct tool.Execute carries no call scope, so
// the same noted context must leave the result unchanged there.
func TestResultNotes_NotesArriveThroughTheRegistryOnly(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)

	tool, ok := registry.Get("browser_list_tabs")
	require.True(t, ok)

	direct := tool.Execute(
		testsBaseCtxWithNotes("notes-direct-noted", testsBaseTwoNotes()...),
		map[string]any{})
	require.NotNil(t, direct)
	require.False(t, strings.Contains(direct.ForLLM, "downloads_ended"),
		"a direct Execute carries no call scope: no notes, got: %s", direct.ForLLM)
	require.True(t, json.Valid([]byte(direct.ForLLM)))
}

// ---------------------------------------------------------------------------
// callWatcher — the watchers that follow every browser call
// ---------------------------------------------------------------------------
//
// The second contract on this file: watchCalls(callWatcher{started,
// ended}) lets a feature follow the calls. The contract, from result_notes.go:
//
//   - started runs when the call knows its tabs (rememberCallScope), before
//     the tool acts, also for a call that is then refused or deferred;
//   - ended runs ONCE for every call that started, whatever came of it —
//     also on an error result, a Stop (the call's context cancelled while it
//     runs), a deferral, and a tool crash (the result is nil then);
//   - a watcher that panics is recovered and logged, and changes no result.
//
// The rows drive the calls the agent's way (registry.ExecuteWithContext); the
// crash row drives browserAudit.ExecuteTool directly, because the registry
// recovers a tool panic one layer above and would otherwise hide that ended
// saw the nil result.

type testsBaseCallWatchRecorder struct {
	mu     sync.Mutex
	starts int
	ends   int
	// endResults holds one entry per ended call, nils included (a nil entry is
	// the crash case).
	endResults []*tools.ToolResult
	lastArgs   map[string]any
}

func (r *testsBaseCallWatchRecorder) onStarted(_ context.Context, call browserCall) {
	r.mu.Lock()
	r.starts++
	r.lastArgs = call.args
	r.mu.Unlock()
}

func (r *testsBaseCallWatchRecorder) onEnded(_ context.Context, call browserCall, result *tools.ToolResult) {
	r.mu.Lock()
	r.ends++
	r.endResults = append(r.endResults, result)
	r.lastArgs = call.args
	r.mu.Unlock()
}

func (r *testsBaseCallWatchRecorder) counts() (starts, ends int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts, r.ends
}

func (r *testsBaseCallWatchRecorder) endAt(i int) *tools.ToolResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.endResults) {
		return nil
	}
	return r.endResults[i]
}

var (
	testsBaseWatcherMu      sync.Mutex
	testsBaseWatchStartedFn func(context.Context, browserCall)
	testsBaseWatchEndedFn   func(context.Context, browserCall, *tools.ToolResult)
)

var testsBaseWatcherOnce sync.Once

// testsBaseSetWatcher registers the file's callWatcher exactly once and arms
// it for this row. Inert for every other call: the registered watcher calls
// only what a row has armed, and the row disarms it on cleanup, so no other
// test in the package sees it.
func testsBaseSetWatcher(t *testing.T,
	started func(context.Context, browserCall),
	ended func(context.Context, browserCall, *tools.ToolResult)) {
	t.Helper()
	testsBaseWatcherOnce.Do(func() {
		watchCalls(callWatcher{
			started: func(ctx context.Context, call browserCall) {
				testsBaseWatcherMu.Lock()
				fn := testsBaseWatchStartedFn
				testsBaseWatcherMu.Unlock()
				if fn != nil {
					fn(ctx, call)
				}
			},
			ended: func(ctx context.Context, call browserCall, result *tools.ToolResult) {
				testsBaseWatcherMu.Lock()
				fn := testsBaseWatchEndedFn
				testsBaseWatcherMu.Unlock()
				if fn != nil {
					fn(ctx, call, result)
				}
			},
		})
	})
	testsBaseWatcherMu.Lock()
	testsBaseWatchStartedFn, testsBaseWatchEndedFn = started, ended
	testsBaseWatcherMu.Unlock()
	t.Cleanup(func() {
		testsBaseWatcherMu.Lock()
		testsBaseWatchStartedFn, testsBaseWatchEndedFn = nil, nil
		testsBaseWatcherMu.Unlock()
	})
}

// TestResultNotes_WatcherEndedOncePerStartedCall — the happy path: a call
// that succeeds starts once and ends exactly once, with the result in hand.
func TestResultNotes_WatcherEndedOncePerStartedCall(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)
	rec := &testsBaseCallWatchRecorder{}
	testsBaseSetWatcher(t, rec.onStarted, rec.onEnded)

	result := registry.ExecuteWithContext(testsBaseAgentCtx("watch-happy"),
		"browser_list_tabs", map[string]any{}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "test setup: the call must succeed: %s", result.ForLLM)

	starts, ends := rec.counts()
	require.Equal(t, 1, starts, "the call started once")
	require.Equal(t, 1, ends, "the call ended exactly once")
	require.NotNil(t, rec.endAt(0), "ended saw the result")
	require.False(t, rec.endAt(0).IsError, "ended saw the successful result, not an error")
}

// TestResultNotes_WatcherEndedOnceOnError — a call that fails has started,
// and ends exactly once, with the error result.
func TestResultNotes_WatcherEndedOnceOnError(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)
	rec := &testsBaseCallWatchRecorder{}
	testsBaseSetWatcher(t, rec.onStarted, rec.onEnded)

	result := registry.ExecuteWithContext(testsBaseAgentCtx("watch-error"),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, result)
	require.True(t, result.IsError, "test setup: the unreachable browser must fail the call: %s", result.ForLLM)

	starts, ends := rec.counts()
	require.Equal(t, 1, starts, "the failing call started once")
	require.Equal(t, 1, ends, "the failing call ended exactly once")
	require.NotNil(t, rec.endAt(0), "ended saw the error result")
	require.True(t, rec.endAt(0).IsError, "ended saw the error result, not a success")
}

// TestResultNotes_WatcherEndedOnceOnStop — a Stop cancels the call's context
// while it runs. Modelled where the contract says Stop bites: started runs
// before the tool acts, so the row's watcher cancels there (the same
// deterministic shape the turn-end Stop row uses). The call ends once.
func TestResultNotes_WatcherEndedOnceOnStop(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)
	rec := &testsBaseCallWatchRecorder{}

	ctx, cancel := context.WithCancel(testsBaseAgentCtx("watch-stop"))
	testsBaseSetWatcher(t,
		func(c context.Context, call browserCall) {
			rec.onStarted(c, call)
			cancel() // the person pressed Stop right after the call knew its tabs
		},
		rec.onEnded)

	result := registry.ExecuteWithContext(ctx,
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, result)
	require.True(t, result.IsError, "a stopped call reports what went wrong: %s", result.ForLLM)

	starts, ends := rec.counts()
	require.Equal(t, 1, starts, "the stopped call started once")
	require.Equal(t, 1, ends, "the stopped call ended exactly once, despite the cancel")
}

// TestResultNotes_WatcherEndedOnceOnDeferral — a call the control gate
// defers (a person holds the wheel) is a normal, non-error result; it
// started and ends exactly once.
func TestResultNotes_WatcherEndedOnceOnDeferral(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, mgr := testsBaseNoChromeRegistry(t)
	rec := &testsBaseCallWatchRecorder{}
	testsBaseSetWatcher(t, rec.onStarted, rec.onEnded)

	require.True(t, mgr.Live().TakeControl(testSessionID, "test-human"),
		"test setup: taking the wheel must succeed")
	t.Cleanup(func() { mgr.Live().ReleaseControl(testSessionID, "test-human") })

	result := registry.ExecuteWithContext(testsBaseAgentCtx("watch-defer"),
		"browser_navigate", map[string]any{"url": "http://127.0.0.1:1/no-page"}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "a deferral is not an error: %s", result.ForLLM)
	require.NotNil(t, result.Deferred, "test setup: the call must be deferred, got: %s", result.ForLLM)

	starts, ends := rec.counts()
	require.Equal(t, 1, starts, "the deferred call started once (it knew its tabs before the gate spoke)")
	require.Equal(t, 1, ends, "the deferred call ended exactly once")
	require.NotNil(t, rec.endAt(0))
	require.False(t, rec.endAt(0).IsError)
}

// testsBaseCrashTool is a browser-family tool (it embeds browserAudit, so the
// registry routes it through ExecuteTool) whose Execute panics after it has
// remembered its scope. It is the deterministic model of a tool crash.
type testsBaseCrashTool struct {
	tools.BaseTool
	browserAudit
	mgr *BrowserManager
}

func (p *testsBaseCrashTool) Name() string { return "testsbase_crash_probe" }
func (p *testsBaseCrashTool) Description() string {
	return "A browser-family probe tool that crashes after remembering its scope."
}
func (p *testsBaseCrashTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (p *testsBaseCrashTool) Category() tools.ToolCategory { return tools.CategoryCore }
func (p *testsBaseCrashTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (p *testsBaseCrashTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	rememberCallScope(ctx, turnScope{mgr: p.mgr})
	panic("test: the tool crashed on purpose")
}

// TestResultNotes_WatcherEndedOnceOnCrash — a tool that panics has started,
// and ended runs once with a NIL result ("result is nil when the tool
// crashed"), at ExecuteTool's level. One layer up the registry recovers the
// panic into an error result; the direct drive is what shows the nil the
// watcher really saw.
func TestResultNotes_WatcherEndedOnceOnCrash(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, mgr := testsBaseNoChromeRegistry(t)
	rec := &testsBaseCallWatchRecorder{}
	testsBaseSetWatcher(t, rec.onStarted, rec.onEnded)

	crasher := &testsBaseCrashTool{mgr: mgr}
	registry.Register(crasher)
	require.True(t, func() bool { _, ok := registry.Get(crasher.Name()); return ok }(),
		"test setup: the crasher must be registered")

	result := registry.ExecuteWithContext(testsBaseAgentCtx("watch-crash"),
		crasher.Name(), map[string]any{}, "", "", nil)
	require.NotNil(t, result, "the registry must answer even for a crashing tool")
	require.True(t, result.IsError, "a crash reaches the agent as an error: %s", result.ForLLM)

	starts, ends := rec.counts()
	require.Equal(t, 1, starts, "the crashing call started once (scope was remembered before the panic)")
	require.Equal(t, 1, ends, "the crashing call ended exactly once")
	if ends > 0 {
		require.Nil(t, rec.endAt(0),
			"ended saw nil for a crashed call — that is how a watcher knows the tool crashed")
	}
}

// TestResultNotes_PanickingWatcherChangesNoResult — a watcher that panics is
// recovered and logged; the call's result is exactly what it would be without
// the watcher (byte for byte, through the same registry path).
func TestResultNotes_PanickingWatcherChangesNoResult(t *testing.T) {
	testsBaseRegisterNoteResults()
	registry, _ := testsBaseNoChromeRegistry(t)

	// The baseline: no watcher armed.
	baseline := registry.ExecuteWithContext(testsBaseAgentCtx("watch-panic-plain"),
		"browser_list_tabs", map[string]any{}, "", "", nil)
	require.NotNil(t, baseline)
	require.False(t, baseline.IsError, "test setup: %s", baseline.ForLLM)

	// Now a watcher whose started AND ended both panic.
	testsBaseSetWatcher(t,
		func(context.Context, browserCall) { panic("test: started watcher explodes") },
		func(context.Context, browserCall, *tools.ToolResult) { panic("test: ended watcher explodes") })

	result := registry.ExecuteWithContext(testsBaseAgentCtx("watch-panic-noted"),
		"browser_list_tabs", map[string]any{}, "", "", nil)
	require.NotNil(t, result, "a panicking watcher must not take the result down")
	require.False(t, result.IsError, "the call must succeed despite the watcher: %s", result.ForLLM)
	require.Equal(t, baseline.ForLLM, result.ForLLM,
		"a panicking watcher changes no result: the text is byte for byte the baseline's")
	require.Equal(t, baseline.ForUser, result.ForUser)
}
