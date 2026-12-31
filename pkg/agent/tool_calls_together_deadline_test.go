package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	deadlineHeld  = "deadline-held"
	deadlineBirch = "deadline-birch"
	deadlineCedar = "deadline-cedar"
	deadlineWeb   = "webchat"

	deadlineBirchReply = `{"results":[{"title":"Birch field notes","url":"https://example.org/birch","content":"Birch observations from April."}]}`
	deadlineCedarReply = `{"results":[{"title":"Cedar field notes","url":"https://example.org/cedar","content":"Cedar observations from May."}]}`
	deadlineBirchText  = "[UNTRUSTED_CONTENT]\nResults for: deadline-birch (via Tavily)\n1. Birch field notes\n   https://example.org/birch\n   Birch observations from April.\n[/UNTRUSTED_CONTENT]"
	deadlineCedarText  = "[UNTRUSTED_CONTENT]\nResults for: deadline-cedar (via Tavily)\n1. Cedar field notes\n   https://example.org/cedar\n   Cedar observations from May.\n[/UNTRUSTED_CONTENT]"
)

func TestToolCallsTogether_DeadlineCancelsOnlyTheMiddleCall(t *testing.T) {
	watchdog := deadlineCaseWatchdog(t)
	birchAtServer := make(chan struct{})
	birchArrived := sync.OnceFunc(func() { close(birchAtServer) })
	server := newDeadlineSearchServer(t, func(query string) string {
		switch query {
		case deadlineBirch:
			birchArrived()
			return deadlineBirchReply
		case deadlineHeld:
			return `{"results":[]}` // In case the released, cancelled transport still sends.
		case deadlineCedar:
			return deadlineCedarReply
		default:
			return ""
		}
	})
	f := newDeadlineSearchCase(t, server.URL, deadlineBirch, deadlineHeld, deadlineCedar)
	heldAtTransport := make(chan struct{})
	releaseHeld := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseHeld) })
	defer unblock()

	// Establish which request reaches the transport second without assuming
	// goroutine scheduling order. Hold that request at the HTTP boundary so
	// even a fast cancellation error cannot be mistaken for a finished body.
	f.observe(t, func(id string) {
		switch id {
		case deadlineHeld:
			select {
			case <-birchAtServer:
			case <-watchdog.Done():
			}
		case deadlineCedar:
			select {
			case <-heldAtTransport:
			case <-watchdog.Done():
			}
		}
	}, nil)
	var requests atomic.Int32
	traced := httptrace.WithClientTrace(watchdog, &httptrace.ClientTrace{GetConn: func(addr string) {
		if addr == server.Listener.Addr().String() && requests.Add(1) == 2 {
			close(heldAtTransport)
			<-releaseHeld
		}
	}})
	// Let the real turn deadline expire while the HTTP boundary is held.
	turnCtx, cancel := context.WithTimeout(traced, 15*time.Second)
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, f.run)
	awaitDeadlineCase(t, turnCtx, heldAtTransport, "middle search at the held HTTP boundary")
	ready := make(map[int]int)
	for range 2 {
		ready[awaitDeadlineCase(t, turnCtx, f.ready, "an outside search to finish")]++
	}
	require.Equal(t, map[int]int{0: 1, 2: 1}, ready, "both outside slots returned before the deadline")
	require.NoError(t, turnCtx.Err(), "the two completed results precede expiry")
	assert.ErrorIs(t, awaitDeadlineCase(t, watchdog, done, "turn to finish without the middle body"), context.DeadlineExceeded)
	unblock()
	require.Equal(t, 1, awaitDeadlineCase(t, watchdog, f.ready, "released middle search to return"))

	f.assertOutcomes(t, []deadlineCaseOutcome{
		{deadlineBirch, "success"}, {deadlineHeld, "cancelled"}, {deadlineCedar, "success"},
	}, map[string]string{deadlineBirch: deadlineBirchText, deadlineCedar: deadlineCedarText})
}

func TestToolCallsTogether_DeadlineReadyWithFinishedResultSavesSuccess(t *testing.T) {
	watchdog := deadlineCaseWatchdog(t)
	replyNow := make(chan struct{})
	writeReply := sync.OnceFunc(func() { close(replyNow) })
	server := newDeadlineSearchServer(t, func(query string) string {
		if query != deadlineBirch {
			return ""
		}
		select {
		case <-replyNow:
			return deadlineBirchReply
		case <-watchdog.Done():
			return ""
		}
	})
	defer writeReply()
	f := newDeadlineSearchCase(t, server.URL, deadlineBirch, deadlineHeld)
	beforeDrain := make(chan struct{})
	releaseDrain := make(chan struct{})
	resume := sync.OnceFunc(func() { close(releaseDrain) })
	defer resume()
	f.observe(t, func(id string) {
		if id == deadlineHeld {
			close(beforeDrain)
			select {
			case <-releaseDrain:
			case <-watchdog.Done():
			}
		}
	}, nil)
	turnCtx, cancel := context.WithCancel(watchdog)
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, f.run)
	awaitDeadlineCase(t, watchdog, beforeDrain, "owner paused at its last start, before any settlement")

	// One gated step: write the search response, wait for the real worker's
	// channel send, and cancel before allowing the owner to reach its select.
	// Both cases are ready at the first select; neither a sleep nor a specific
	// random select winner is needed. The last body cannot enter after cancel.
	writeReply()
	require.Equal(t, 0, awaitDeadlineCase(t, watchdog, f.ready, "birch response buffered before releasing the select"))
	cancel()
	resume()
	assert.ErrorIs(t, awaitDeadlineCase(t, watchdog, done, "turn to finish with both cases ready"), context.Canceled)
	f.assertOutcomes(t, []deadlineCaseOutcome{
		{deadlineBirch, "success"}, {deadlineHeld, "cancelled"},
	}, map[string]string{deadlineBirch: deadlineBirchText})
}

func TestToolCallsTogether_DeadlineSaveFailureReportsOnceAndInterruptsOnRecovery(t *testing.T) {
	watchdog := deadlineCaseWatchdog(t)
	ids := []string{deadlineBirch, deadlineHeld, deadlineCedar}
	birchAtServer := make(chan struct{})
	birchArrived := sync.OnceFunc(func() { close(birchAtServer) })
	server := newDeadlineSearchServer(t, func(query string) string {
		switch query {
		case deadlineBirch:
			birchArrived()
			return deadlineBirchReply
		case deadlineHeld, deadlineCedar:
			return `{"results":[]}` // The held transports can only get here after release.
		default:
			return ""
		}
	})
	f := newDeadlineSearchCase(t, server.URL, ids...)
	atTransport := make(chan struct{}, 2)
	releaseBodies := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseBodies) })
	defer unblock()
	var requests atomic.Int32
	traced := httptrace.WithClientTrace(watchdog, &httptrace.ClientTrace{GetConn: func(addr string) {
		if addr == server.Listener.Addr().String() && requests.Add(1) > 1 {
			atTransport <- struct{}{}
			<-releaseBodies
		}
	}})

	atAppend, continueAppend := make(chan string, 1), make(chan struct{})
	tryAppend := sync.OnceFunc(func() { close(continueAppend) })
	defer tryAppend()
	var heldEndAttempts atomic.Int32
	session.SetToolCallSettleHoldForTest(func(store *session.UnifiedStore, sid string, target session.ArchiveAddress, callID session.ToolCallID, status string) {
		if store == f.store && sid == f.sid && target.EntryID == deadlineHeld && string(callID) == deadlineHeld && heldEndAttempts.Add(1) == 1 {
			atAppend <- status
			<-continueAppend
		}
	})
	t.Cleanup(func() { session.SetToolCallSettleHoldForTest(nil) })

	birchSaved, saveError, restored := make(chan struct{}), make(chan struct{}), make(chan struct{})
	signalBirch := sync.OnceFunc(func() { close(birchSaved) })
	signalSaveError := sync.OnceFunc(func() { close(saveError) })
	resume := sync.OnceFunc(func() { close(restored) })
	defer resume()
	var eventsMu sync.Mutex
	var visible []ErrorPayload
	var terminal []TurnEndStatus
	f.loop.SetEventSyncTap(func(event Event) {
		switch p := event.Payload.(type) {
		case ToolExecStartPayload:
			if event.Kind == EventKindToolExecStart && p.SessionID == f.sid && string(p.ToolCallID) != deadlineBirch {
				// Let birch reach HTTP first, regardless of goroutine order.
				select {
				case <-birchAtServer:
				case <-watchdog.Done():
				}
			}
		case ToolExecEndPayload:
			if event.Kind == EventKindToolExecEnd && p.SessionID == f.sid && string(p.ToolCallID) == deadlineBirch {
				signalBirch()
			}
		case ErrorPayload:
			if event.Kind == EventKindError && p.Stage == "session_save" {
				eventsMu.Lock()
				visible = append(visible, p)
				eventsMu.Unlock()
				signalSaveError()
				<-restored
			}
		case TurnEndPayload:
			if event.Kind == EventKindTurnEnd && p.SessionID == f.sid {
				eventsMu.Lock()
				terminal = append(terminal, p.Status)
				eventsMu.Unlock()
			}
		}
	})
	t.Cleanup(func() { f.loop.SetEventSyncTap(nil) })
	assertSaved := func(phase string, calls []session.ToolCall, heldStatus, cedarStatus string) {
		t.Helper()
		require.Equal(t, []deadlineCaseOutcome{{deadlineBirch, "success"}, {deadlineHeld, heldStatus}, {deadlineCedar, cedarStatus}},
			deadlineCaseSavedOutcomes(calls), "%s: exact call order and statuses", phase)
		assert.Equal(t, deadlineBirchText, calls[0].Result["text"], "%s: complete wrapped birch result", phase)
	}

	turnCtx, cancel := context.WithTimeout(traced, 15*time.Second)
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, f.run)
	for range 2 {
		awaitDeadlineCase(t, turnCtx, atTransport, "held and cedar bodies at the HTTP boundary")
	}
	require.Equal(t, 0, awaitDeadlineCase(t, turnCtx, f.ready, "birch body to finish first"))
	awaitDeadlineCase(t, turnCtx, birchSaved, "birch live end after saving")
	beforeFault := deadlineCaseReadCalls(t, f.store, f.sid)
	assertSaved("before fault", beforeFault, "running", "running")
	require.NoError(t, turnCtx.Err(), "birch was already saved before the deadline")
	require.Equal(t, "cancelled", awaitDeadlineCase(t, watchdog, atAppend, "held call's first end at the real archive append"))
	require.ErrorIs(t, turnCtx.Err(), context.DeadlineExceeded, "the fault is injected during the deadline sweep, not at dispatch")

	// Same filesystem fault as the 6c UAT: a directory rejects a file append
	// even as root. The test goroutine does the I/O; the store callback only
	// hands off the append boundary. Restore at the notice so later writes
	// have a healthy archive and cannot be excused by the first failure.
	path, restore := uat6cBlockTranscript(t, &uat6cTranscriptFixture{store: f.store, sid: f.sid})
	defer restore()
	file, writeErr := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if file != nil {
		require.NoError(t, file.Close())
	}
	var pathErr *os.PathError
	require.ErrorAs(t, writeErr, &pathErr, "the actual append path refuses writes")
	require.Equal(t, path, pathErr.Path)
	tryAppend()
	awaitDeadlineCase(t, watchdog, saveError, "the end-write failure to be reported")
	restore()
	resume()
	var notSaved *messageNotSavedError
	assert.ErrorAs(t, awaitDeadlineCase(t, watchdog, done, "the failed turn to exit"), &notSaved)
	unblock()
	ready := make(map[int]int)
	for range 2 {
		ready[awaitDeadlineCase(t, watchdog, f.ready, "a released body to return")]++
	}
	require.Equal(t, map[int]int{1: 1, 2: 1}, ready, "both held bodies return only after the turn")

	eventsMu.Lock()
	assert.Equal(t, []ErrorPayload{{Stage: "session_save", Code: "unknown", Message: wu22NotSavedNotice, ChatID: f.sid, SessionID: f.sid}}, visible)
	assert.Equal(t, []TurnEndStatus{TurnEndStatusError}, terminal, "one failed terminal turn, not successful completion")
	eventsMu.Unlock()
	assert.Equal(t, int32(1), heldEndAttempts.Load(), "the failed held-call end was attempted exactly once")

	reopen := func() *session.UnifiedStore {
		t.Helper()
		store, err := session.NewUnifiedStore(f.store.BaseDir())
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, store.Close()) })
		return store
	}
	readRawEnds := func() []deadlineCaseOutcome {
		t.Helper()
		archive, err := session.NewArchiveDayStore(f.store.BaseDir(), f.sid)
		require.NoError(t, err)
		var starts []string
		var ends []session.ToolCall
		require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
			for _, call := range record.ToolCalls {
				starts = append(starts, string(call.ID))
			}
			if effect := record.ToolCallEffect; effect != nil && effect.Settle != nil {
				ends = append(ends, effect.Settle.ToolCall)
			}
			return true
		}))
		assert.Equal(t, ids, starts, "raw archive contains exactly the original starts, with no tool replay")
		return deadlineCaseSavedOutcomes(ends)
	}

	reopened := reopen()
	saved := deadlineCaseReadCalls(t, reopened, f.sid)
	assertSaved("reopened before recovery", saved, "running", "cancelled")
	assert.Equal(t, beforeFault[0], saved[0], "the earlier successful result is unchanged by the save failure")
	assert.Equal(t, beforeFault[1], saved[1], "the failed end leaves the saved start unchanged until restart")
	assert.Equal(t, []deadlineCaseOutcome{{deadlineBirch, "success"}, {deadlineCedar, "cancelled"}}, readRawEnds(),
		"no held-call end was written, and each other end appears once")

	// Call the same store recovery used at boot, with no new turn or replay.
	interrupted, err := reopened.InterruptRunningToolCalls(f.sid)
	require.NoError(t, err)
	assert.Equal(t, 1, interrupted, "recovery interrupts exactly one formerly running call")
	recovered := deadlineCaseReadCalls(t, reopen(), f.sid)
	assertSaved("reopened after recovery", recovered, "interrupted", "cancelled")
	assert.Equal(t, saved[0], recovered[0], "recovery keeps the original successful result")
	assert.Equal(t, saved[2], recovered[2], "recovery keeps the later sibling's terminal receipt")
	assert.Equal(t, []deadlineCaseOutcome{{deadlineBirch, "success"}, {deadlineCedar, "cancelled"}, {deadlineHeld, "interrupted"}}, readRawEnds(),
		"recovery appends only the held call's interruption, without rewriting either completed receipt")
}

// Only the scripted model reply and the network peer are fixtures; search,
// dispatch, the deadline sweep, the event bus, and archive saving stay real.
type deadlineSearchCase struct {
	loop  *AgentLoop
	inst  *AgentInstance
	store *session.UnifiedStore
	sid   string
	ready chan int

	mu         sync.Mutex
	ends       []ToolExecEndPayload
	saveErrors []ErrorPayload
}

func newDeadlineSearchCase(t *testing.T, url string, ids ...string) *deadlineSearchCase {
	t.Helper()
	calls := make([]providers.ToolCall, 0, len(ids))
	for _, id := range ids {
		calls = append(calls, deadlineCaseSearchCall(id))
	}
	provider := &truncationScriptedProvider{steps: []truncationScriptStep{{finishReason: "tool_calls", toolCalls: calls}}}
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies = map[string]string{"search_web": "allow"}
		offerToolLevels(cfg, "search_web")
	})
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: chat agent registered")
	installDeadlineCaseSearch(t, inst, url)
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(inst.ID, "search_web"))
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, deadlineWeb, inst.ID)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	f := &deadlineSearchCase{loop: al, inst: inst, store: store, sid: meta.ID, ready: make(chan int, len(ids))}
	al.onToolReplyBodyReady = func(pos int) { f.ready <- pos }
	return f
}

func installDeadlineCaseSearch(t *testing.T, inst *AgentInstance, url string) {
	t.Helper()
	search, err := tools.NewWebSearchTool(tools.WebSearchToolOptions{
		TavilyEnabled: true, TavilyAPIKeys: []string{"test-only"}, TavilyBaseURL: url,
	})
	require.NoError(t, err)
	inst.Tools.RegisterReplacing(search)
}

func deadlineCaseSearchCall(id string) providers.ToolCall {
	return autoToolCall(id, "search_web", `{"query":"`+id+`","count":1}`)
}

func newDeadlineSearchServer(t *testing.T, reply func(query string) string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("search fixture: decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		answer := reply(input.Query)
		if answer == "" {
			t.Errorf("search fixture: unexpected request for %q", input.Query)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, answer); err != nil && r.Context().Err() == nil {
			t.Errorf("search fixture: write %q response: %v", input.Query, err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (f *deadlineSearchCase) run(ctx context.Context) error {
	_, err := f.loop.runAgentLoop(ctx, f.inst, processOptions{
		SessionKey: f.sid, Channel: deadlineWeb, ChatID: f.sid, WorkspaceID: testHarnessWorkspaceMembershipID,
		UserMessage: "Run the requested searches.", DefaultResponse: defaultResponse,
		TranscriptSessionID: f.sid, TranscriptStore: f.store,
	})
	return err
}

func (f *deadlineSearchCase) observe(t *testing.T, onStart func(string), onSaveError func()) {
	t.Helper()
	f.loop.SetEventSyncTap(func(event Event) {
		switch p := event.Payload.(type) {
		case ToolExecStartPayload:
			if onStart != nil && event.Kind == EventKindToolExecStart && p.SessionID == f.sid {
				onStart(string(p.ToolCallID))
			}
		case ToolExecEndPayload:
			if event.Kind == EventKindToolExecEnd && p.SessionID == f.sid {
				f.mu.Lock()
				f.ends = append(f.ends, p)
				f.mu.Unlock()
			}
		case ErrorPayload:
			if event.Kind == EventKindError && p.Stage == "session_save" {
				f.mu.Lock()
				f.saveErrors = append(f.saveErrors, p)
				f.mu.Unlock()
				if onSaveError != nil {
					onSaveError()
				}
			}
		}
	})
	t.Cleanup(func() { f.loop.SetEventSyncTap(nil) })
}

func deadlineCaseWatchdog(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func startDeadlineCaseTurn(t *testing.T, ctx context.Context, run func(context.Context) error) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done, joined := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-joined:
		case <-time.After(5 * time.Second):
			t.Error("fixture: turn did not join after cancellation")
		}
	})
	go func() {
		defer close(joined)
		done <- run(ctx)
	}()
	return done
}

func awaitDeadlineCase[T any](t *testing.T, ctx context.Context, ch <-chan T, what string) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-ctx.Done():
		t.Fatalf("fixture: waiting for %s: %v", what, ctx.Err())
		var zero T
		return zero
	}
}

type deadlineCaseOutcome struct{ id, status string }

func deadlineCaseReadCalls(t *testing.T, store *session.UnifiedStore, sid string) []session.ToolCall {
	t.Helper()
	rows, err := store.ReadTranscript(sid)
	require.NoError(t, err, "read the saved transcript")
	var calls []session.ToolCall
	for _, row := range rows {
		calls = append(calls, row.ToolCalls...)
	}
	return calls
}

func deadlineCaseSavedOutcomes(calls []session.ToolCall) []deadlineCaseOutcome {
	got := make([]deadlineCaseOutcome, 0, len(calls))
	for _, call := range calls {
		got = append(got, deadlineCaseOutcome{string(call.ID), call.Status})
	}
	return got
}

func (f *deadlineSearchCase) assertOutcomes(t *testing.T, want []deadlineCaseOutcome, texts map[string]string) {
	t.Helper()
	f.mu.Lock()
	ends := append([]ToolExecEndPayload(nil), f.ends...)
	f.mu.Unlock()
	live := make([]deadlineCaseOutcome, 0, len(ends))
	for _, end := range ends {
		id, status := string(end.ToolCallID), "success"
		if end.Cancelled {
			status = "cancelled"
		} else if end.IsError {
			status = "error"
		}
		live = append(live, deadlineCaseOutcome{id, status})
		if text, finished := texts[id]; finished {
			assert.Equal(t, text, end.Result, "live: exact result for %s", id)
		}
	}
	assert.Equal(t, want, live, "live: exact end order and statuses")

	reopened, err := session.NewUnifiedStore(f.store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	assertSaved := func(surface string, calls []session.ToolCall) {
		assert.Equal(t, want, deadlineCaseSavedOutcomes(calls), "%s: exact call order and statuses", surface)
		for _, call := range calls {
			if text, finished := texts[string(call.ID)]; finished {
				assert.Equal(t, text, call.Result["text"], "%s: exact result for %s", surface, call.ID)
			}
		}
	}
	assertSaved("reopened chat", deadlineCaseReadCalls(t, reopened, f.sid))
	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), f.sid)
	require.NoError(t, err)
	var rawEnds []session.ToolCall
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if effect := record.ToolCallEffect; effect != nil && effect.Settle != nil {
			rawEnds = append(rawEnds, effect.Settle.ToolCall)
		}
		return true
	}))
	assertSaved("archive end", rawEnds)
}
