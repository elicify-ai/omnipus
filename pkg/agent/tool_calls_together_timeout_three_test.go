package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2486 R1/R3/R5; Chief Architect 2026-12-30 17:45Z. Hold the oldest
// call so two finished bodies cannot already have settled in reply order.
// A deadline is inherited from the caller: ordinary turns have no built-in
// timer (#1306). Exercise real search bodies, dispatch and chat saving; only
// the model answer and the external search service are scripted.
func TestToolCallsTogether_DeadlinePreservesFinishedResultsLiveAndOnReload(t *testing.T) {
	const (
		toolName = "search_web"
		blocked  = "deadline-held"
		second   = "deadline-birch"
		third    = "deadline-cedar"
		channel  = "webchat"
	)
	ids := []string{blocked, second, third}
	const birchReply = `{"results":[{"title":"Birch field notes","url":"https://example.org/birch","content":"Birch observations from April."}]}`
	const cedarReply = `{"results":[{"title":"Cedar field notes","url":"https://example.org/cedar","content":"Cedar observations from May."}]}`
	wantResult := map[string]string{
		second: "[UNTRUSTED_CONTENT]\nResults for: deadline-birch (via Tavily)\n1. Birch field notes\n   https://example.org/birch\n   Birch observations from April.\n[/UNTRUSTED_CONTENT]",
		third:  "[UNTRUSTED_CONTENT]\nResults for: deadline-cedar (via Tavily)\n1. Cedar field notes\n   https://example.org/cedar\n   Cedar observations from May.\n[/UNTRUSTED_CONTENT]",
	}

	entered := make(chan string, len(ids))
	releaseFinished := make(chan struct{})
	stopSearches := make(chan struct{})
	defer close(stopSearches) // Also release the HTTP handlers on an early assertion failure.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("search fixture: decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var reply string
		switch input.Query {
		case blocked:
		case second:
			reply = birchReply
		case third:
			reply = cedarReply
		default:
			t.Errorf("search fixture: unexpected query %q", input.Query)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case entered <- input.Query:
		case <-r.Context().Done():
			return
		case <-stopSearches:
			return
		}
		if input.Query == blocked {
			select { // No provider response before the turn deadline.
			case <-r.Context().Done():
			case <-stopSearches:
			}
			return
		}
		select {
		case <-releaseFinished:
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, reply); err != nil {
				t.Errorf("search fixture: write %q reply: %v", input.Query, err)
			}
		case <-r.Context().Done():
		case <-stopSearches:
		}
	}))
	t.Cleanup(server.Close)

	calls := make([]providers.ToolCall, 0, len(ids))
	for _, id := range ids {
		calls = append(calls, autoToolCall(id, toolName, `{"query":"`+id+`","count":1}`))
	}
	provider := &truncationScriptedProvider{steps: []truncationScriptStep{{finishReason: "tool_calls", toolCalls: calls}}}
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies = map[string]string{toolName: "allow"}
		offerToolLevels(cfg, toolName)
	})
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: chat agent registered")
	search, err := tools.NewWebSearchTool(tools.WebSearchToolOptions{
		TavilyEnabled: true, TavilyAPIKeys: []string{"test-only"}, TavilyBaseURL: server.URL,
	})
	require.NoError(t, err)
	inst.Tools.RegisterReplacing(search)
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(inst.ID, toolName), "fixture: approval cannot serialize the searches")

	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, channel, inst.ID)
	require.NoError(t, err)
	sid, ws := meta.ID, testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))

	var liveMu sync.Mutex
	var starts, ends []string
	liveResults := make(map[string]ToolExecEndPayload, len(ids))
	al.SetEventSyncTap(func(event Event) {
		liveMu.Lock()
		defer liveMu.Unlock()
		switch p := event.Payload.(type) {
		case ToolExecStartPayload:
			if event.Kind == EventKindToolExecStart && p.SessionID == sid {
				starts = append(starts, string(p.ToolCallID))
			}
		case ToolExecEndPayload:
			if event.Kind == EventKindToolExecEnd && p.SessionID == sid {
				id := string(p.ToolCallID)
				ends = append(ends, id)
				liveResults[id] = p
			}
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	ready := make(chan int, len(ids))
	al.onToolReplyBodyReady = func(pos int) { ready <- pos } // Observe, never gate dispatch here.

	// A real deadline, shorter than the search client's own 10 s timeout. The
	// separate watchdog only bounds cleanup and diagnostics after expiry.
	watchdog, stopWatchdog := context.WithTimeout(t.Context(), 45*time.Second)
	defer stopWatchdog()
	turnCtx, cancel := context.WithTimeout(watchdog, 8*time.Second)
	turnDone := make(chan struct{})
	var turnErr error
	go func() {
		defer close(turnDone)
		_, turnErr = al.runAgentLoop(turnCtx, inst, processOptions{
			SessionKey: sid, Channel: channel, ChatID: sid, WorkspaceID: ws,
			UserMessage: "Run the three independent searches.", DefaultResponse: defaultResponse,
			TranscriptSessionID: sid, TranscriptStore: store,
		})
	}()
	defer func() {
		cancel()
		select {
		case <-turnDone:
		case <-watchdog.Done():
			t.Error("fixture: deadline/cancellation did not join the turn")
		}
	}()

	var reached []string
	for range ids {
		select {
		case id := <-entered:
			reached = append(reached, id)
		case <-turnCtx.Done():
			t.Fatalf("expected all three search bodies to overlap before any response; reached %v, want %v", reached, ids)
		}
	}
	require.ElementsMatch(t, ids, reached, "the three exact requests are in flight together")
	close(releaseFinished)
	var buffered []int
	for range wantResult {
		select {
		case pos := <-ready:
			buffered = append(buffered, pos)
		case <-turnCtx.Done():
			t.Fatalf("finished-result premise: expected both later bodies to return before deadline, got reply positions %v", buffered)
		}
	}
	require.ElementsMatch(t, []int{1, 2}, buffered, "only the second and third bodies returned before expiry")
	require.NoError(t, turnCtx.Err(), "the oldest body still has no response and the turn has not yet expired")

	select {
	case <-turnDone:
	case <-watchdog.Done():
		t.Fatal("turn did not finish after its deadline")
	}
	assert.ErrorIs(t, turnCtx.Err(), context.DeadlineExceeded, "the caller deadline actually expired")
	assert.ErrorIs(t, turnErr, context.DeadlineExceeded, "the turn ended on its deadline, not Stop or a provider failure")
	assert.Equal(t, 1, provider.CallCount(), "the expired turn does not start another model request")
	select {
	case pos := <-ready:
		require.Equal(t, 0, pos, "the unfinished oldest worker exits on deadline, after its siblings returned")
	case <-watchdog.Done():
		t.Fatal("the oldest worker did not return after expiry")
	}

	liveMu.Lock()
	assert.Equal(t, ids, starts, "live: each call starts once in reply order")
	assert.Equal(t, ids, ends, "live: each start has exactly one end in reply order; no call stays running")
	assert.True(t, liveResults[blocked].IsError, "live: the unfinished call must end unsuccessfully")
	for id, want := range wantResult {
		got := liveResults[id]
		assert.False(t, got.IsError, "live: finished %s is not failed", id)
		assert.False(t, got.Cancelled, "live: finished %s is not cancelled", id)
		assert.Equal(t, want, got.Result, "live: retain the exact result for %s", id)
	}
	liveMu.Unlock()

	assertTimeoutThreeReload(t, store.BaseDir(), sid, ids, wantResult)
}

func assertTimeoutThreeReload(t *testing.T, baseDir, sid string, ids []string, wantResult map[string]string) {
	t.Helper()
	reopened, err := session.NewUnifiedStore(baseDir)
	require.NoError(t, err, "reopen the saved chat in a fresh store, not from the turn's memory")
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	page, err := reopened.ReadChatHistoryPage(t.Context(), sid, session.ChatHistoryPageOptions{
		Limit: session.DefaultChatHistoryLimit,
		Weigh: func(_ context.Context, page session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			n := int64(256 + 128*len(page.Entries)) // Fixture sizing only, not a byte-budget test.
			return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, nil
		},
	})
	require.NoError(t, err)
	require.False(t, page.HasEarlier, "fixture: this page includes the whole saved chat")
	var visible []string
	for _, group := range page.Entries {
		for _, call := range group.Entry.ToolCalls {
			id := string(call.ID)
			visible = append(visible, id)
			assertTimeoutThreeSavedOutcome(t, "reopened chat", call, wantResult)
		}
	}
	assert.Equal(t, ids, visible, "reopened chat: exactly one terminal card per call in reply order")

	// The history projection can merge multiple settlements of one card;
	// count raw terminal effects too, so that cannot hide a duplicate end.
	archive, err := session.NewArchiveDayStore(baseDir, sid)
	require.NoError(t, err)
	var rawStarts, rawEnds []string
	addresses := make(map[string]session.ArchiveAddress, len(ids))
	require.NoError(t, archive.ScanAll(func(addr session.ArchiveAddress, record session.ArchiveRecord) bool {
		for _, call := range record.ToolCalls {
			id := string(call.ID)
			rawStarts = append(rawStarts, id)
			addresses[id] = addr
			assert.Equal(t, "running", call.Status, "archive: %s has a persisted start", id)
		}
		if effect := record.ToolCallEffect; effect != nil && effect.Settle != nil {
			end := effect.Settle
			id := string(end.ToolCall.ID)
			rawEnds = append(rawEnds, id)
			assert.Contains(t, addresses, id, "archive: %s must have a prior start", id)
			assert.Equal(t, addresses[id], end.Target, "archive: %s ends its own start", id)
			assertTimeoutThreeSavedOutcome(t, "archive end", end.ToolCall, wantResult)
		}
		return true
	}))
	assert.Equal(t, ids, rawStarts, "archive: exactly one start per call in reply order")
	assert.Equal(t, ids, rawEnds, "archive: exactly one end per call in reply order")
}

func assertTimeoutThreeSavedOutcome(t *testing.T, surface string, call session.ToolCall, wantResult map[string]string) {
	t.Helper()
	if want, finished := wantResult[string(call.ID)]; finished {
		assert.Equal(t, "success", call.Status, "%s: finished %s stays successful", surface, call.ID)
		assert.Equal(t, want, call.Result["text"], "%s: retain the exact result for %s", surface, call.ID)
		return
	}
	// The brief requires an unsuccessful terminal card, not specific wording
	// for a cancelled HTTP request versus a deadline-settled receipt.
	assert.Contains(t, []string{"cancelled", "error"}, call.Status, "%s: unfinished %s must end unsuccessfully", surface, call.ID)
}
