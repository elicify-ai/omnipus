package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	beforeStartProbeID     = "waiting-snapshot"
	beforeStartProbeTool   = "browser_snapshot"
	beforeStartProbeResult = "fixture snapshot completed"
	beforeStartReadResult  = "fixture read completed"
	// A snapshot carries text of the page, so the agent and the record get it marked.
	beforeStartProbeMarked = "[UNTRUSTED_CONTENT]\n" + beforeStartProbeResult + "\n[/UNTRUSTED_CONTENT]"
	beforeStartStopAnswer  = "Skipped: the turn was stopped before this tool call could start."
)

// #2310 FR-36: Stop accepted before dispatch must prevent the waiting call from starting.
func TestBrowserCallStartsOnlyWithoutStopBeforeDispatch(t *testing.T) {
	for _, row := range []struct {
		name string
		stop bool
	}{{"stop", true}, {"without_stop", false}} {
		t.Run(row.name, func(t *testing.T) { runBrowserCallWithStopBeforeDispatch(t, row.stop) })
	}
}

func runBrowserCallWithStopBeforeDispatch(t *testing.T, stop bool) {
	t.Helper()
	const read = "browser_get_text"
	const third = "third-read"
	// Three ordinary reads put the probe on its own provider reply, so the
	// response tap can hold it before the tool loop examines or starts it.
	provider := &truncationScriptedProvider{steps: []truncationScriptStep{
		{finishReason: "tool_calls", toolCalls: []providers.ToolCall{
			autoToolCall("first-read", read, `{"selector":"#one"}`),
			autoToolCall("second-read", read, `{"selector":"#two"}`),
			autoToolCall(third, read, `{"selector":"#three"}`),
		}},
		{finishReason: "tool_calls", toolCalls: []providers.ToolCall{autoToolCall(beforeStartProbeID, beforeStartProbeTool, `{}`)}},
		{finishReason: "stop", content: "The browser checks are done."},
	}}
	al, _ := parityS022Loop(t, provider, true, false, func(cfg *config.Config) {
		offerToolLevels(cfg, beforeStartProbeTool)
	})
	stubs := parityS022StubSteps(t, al, []string{read, beforeStartProbeTool}, map[string]string{read: "allow", beforeStartProbeTool: "allow"})
	stubs[read].fn = func(context.Context, map[string]any) *tools.ToolResult {
		return &tools.ToolResult{ForLLM: beforeStartReadResult}
	}
	stubs[beforeStartProbeTool].fn = func(context.Context, map[string]any) *tools.ToolResult {
		return &tools.ToolResult{ForLLM: beforeStartProbeResult}
	}

	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: Mia is registered")
	store := al.GetSessionStore()
	const channel = "webchat"
	meta, err := store.NewSession(session.SessionTypeChat, channel, inst.ID)
	require.NoError(t, err)
	sid, ws := meta.ID, testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))

	live := al.eventBus.Subscribe(256)
	t.Cleanup(func() { al.eventBus.Unsubscribe(live.ID) })
	arrived, release := make(chan Event, 1), make(chan struct{})
	var once, hold sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	al.SetEventSyncTap(func(event Event) {
		if p, ok := event.Payload.(LLMResponsePayload); ok && p.ToolCalls == 1 {
			// The model has handed over the fourth call. Pause delivery of
			// this response event so the loop hasn't examined or started it.
			hold.Do(func() { arrived <- event; <-release })
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second) // Fixture watchdog only.
	joined, done := make(chan struct{}), make(chan error, 1)
	t.Cleanup(func() {
		unblock()
		cancel()
		select {
		case <-joined:
		case <-time.After(10 * time.Second):
			t.Error("fixture: browser turn did not exit after release and cancellation")
		}
	})
	go func() {
		defer close(joined)
		_, turnErr := al.runAgentLoop(ctx, inst, processOptions{
			SessionKey: sid, Channel: channel, ChatID: sid, WorkspaceID: ws,
			UserMessage: "Read the requested parts of my page.", DefaultResponse: defaultResponse,
			TranscriptSessionID: sid, TranscriptStore: store,
		})
		done <- turnErr
	}()

	var held Event
	select {
	case held = <-arrived:
	case err := <-done:
		t.Fatalf("fixture: turn ended before the fourth call was held: %v", err)
	case <-ctx.Done():
		t.Fatal("fixture: fourth call did not arrive")
	}
	require.NotEmpty(t, held.Meta.TurnID)
	require.EqualValues(t, 3, stubs[read].callCount(), "fixture: three real dispatches entered the browser adapter")
	requests := provider.Requests()
	require.Len(t, requests, 2, "fixture: arrive at the second provider response and not a retry")
	var thirdResults []string
	for _, msg := range requests[1] {
		if msg.Role == "tool" && msg.ToolCallID == third {
			thirdResults = append(thirdResults, msg.Content)
		}
	}
	require.Len(t, thirdResults, 1)
	require.Equal(t, "[UNTRUSTED_CONTENT]\n"+beforeStartReadResult+"\n[/UNTRUSTED_CONTENT]", thirdResults[0], "fixture: the third read completed before the probe was offered")
	if stop {
		out, err := al.RequestCancel(ctx, CancelScope{SessionID: sid, TurnOnly: true},
			CancelCanceller{UserID: "fixture-person", Channel: "web"}, CancelHooks{})
		require.NoError(t, err)
		require.True(t, out.Fired, "fixture: Stop was accepted for this held turn")
	}
	unblock()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("the turn did not finish after releasing the held call")
	}
	if stop {
		require.Zero(t, stubs[beforeStartProbeTool].callCount(), "the waiting call must never enter the browser tool body after Stop")
	} else {
		require.EqualValues(t, 1, stubs[beforeStartProbeTool].callCount(), "without Stop the same waiting call enters the browser tool body exactly once")
	}
	assertBrowserBeforeStartLive(t, al, live, sid, held.Meta.TurnID, stop)
	// The saved-chat check below reopens the same directory through a second
	// writable store. The live store must be finished first: with both open,
	// the reopen's reconciliation could read the live store's page publication
	// mid-write (job saving-build17-joined-github-…: "chat history
	// unavailable" / index_inconsistent "invalid history index framing").
	require.NoError(t, store.Close(), "close the live store before reopening the chat")
	require.True(t, store.Closed(), "the live store must finish closing before the chat is reopened")
	assertBrowserBeforeStartSaved(t, store, sid, stop)
}

func assertBrowserBeforeStartLive(t *testing.T, al *AgentLoop, live EventSubscription, sid, turnID string, stop bool) {
	t.Helper()
	var events, skips []string
	var finishes []TurnEndPayload
	for len(live.C) > 0 {
		event := <-live.C
		if event.Meta.TurnID != turnID {
			continue
		}
		switch p := event.Payload.(type) {
		case ToolExecStartPayload:
			if string(p.ToolCallID) == beforeStartProbeID {
				require.Equal(t, sid, p.SessionID)
				events = append(events, "start")
			}
		case ToolExecEndPayload:
			if string(p.ToolCallID) == beforeStartProbeID {
				require.Equal(t, sid, p.SessionID)
				events = append(events, "end: "+p.Result)
			}
		case ToolExecSkippedPayload:
			if p.Tool == beforeStartProbeTool {
				skips = append(skips, p.Reason)
			}
		case TurnEndPayload:
			finishes = append(finishes, p)
		}
	}
	for _, kind := range []EventKind{EventKindToolExecStart, EventKindToolExecEnd, EventKindToolExecSkipped, EventKindTurnEnd} {
		require.Zero(t, al.eventBus.Dropped(kind), "fixture: the live subscriber did not lose %s", kind)
	}
	if stop {
		require.Empty(t, events, "the waiting browser call must not show a live start or end after Stop")
		require.Equal(t, []string{"stop accepted"}, skips, "the waiting call ends as skipped by Stop")
	} else {
		require.Equal(t, []string{"start", "end: " + beforeStartProbeMarked}, events, "without Stop the waiting call shows exactly one start and its result")
		require.Empty(t, skips, "without Stop the waiting call must not be skipped")
	}
	require.Len(t, finishes, 1, "the held call must not lose or duplicate turn completion")
	require.Equal(t, sid, finishes[0].SessionID)
}

func assertBrowserBeforeStartSaved(t *testing.T, store *session.UnifiedStore, sid string, stop bool) {
	t.Helper()
	archive, err := session.NewArchiveDayStore(store.BaseDir(), sid)
	require.NoError(t, err)
	var paired, receipts []string
	var sourceAddr session.ArchiveAddress
	var sourceType session.EntryType
	var settlements []session.ToolCallSettle
	require.NoError(t, archive.ScanAll(func(addr session.ArchiveAddress, record session.ArchiveRecord) bool {
		if m := record.ModelMessage; m != nil && m.Role == "tool" && m.ToolCallID == beforeStartProbeID {
			require.NotNil(t, record.ToolResultFor)
			require.Equal(t, beforeStartProbeID, record.ToolResultFor.ToolCallID)
			require.NotEmpty(t, record.ToolResultFor.AssistantEntryID)
			paired = append(paired, m.Content)
		}
		for _, call := range record.ToolCalls {
			if string(call.ID) == beforeStartProbeID {
				receipts = append(receipts, call.Status)
				sourceAddr, sourceType = addr, record.Type
			}
		}
		if !stop && record.Type == session.EntryTypeToolCallEffect && record.ToolCallEffect != nil {
			if settle := record.ToolCallEffect.Settle; settle != nil && string(settle.ToolCall.ID) == beforeStartProbeID {
				settlements = append(settlements, *settle)
			}
		}
		return true
	}))

	reopened, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, reopened.Close())
		require.True(t, reopened.Closed(), "the reopened store must finish closing before the fixture removes its home")
	})
	page, err := reopened.ReadChatHistoryPage(t.Context(), sid, session.ChatHistoryPageOptions{
		Limit: session.DefaultChatHistoryLimit,
		Weigh: func(_ context.Context, page session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			n := int64(256 + len(page.Entries)*128) // Fixture sizing, not a byte-budget oracle.
			return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, nil
		},
	})
	require.NoError(t, err, "reopen the saved chat")
	var visible []session.ToolCall
	var priorVisible int
	for _, group := range page.Entries {
		for _, call := range group.Entry.ToolCalls {
			if string(call.ID) == beforeStartProbeID {
				visible = append(visible, call)
			} else if call.Tool == "browser_get_text" {
				priorVisible++
			}
		}
	}
	require.Equal(t, 3, priorVisible, "the reopened history includes the three actually started calls")
	if stop {
		require.Equal(t, []string{beforeStartStopAnswer}, paired, "exactly one saved answer pairs with the stopped call")
		require.Empty(t, receipts, "no running receipt or other tool card was saved for the stopped call")
		require.Empty(t, visible, "the stopped call must not appear as started when reopening the chat")
		return
	}
	require.Equal(t, []string{beforeStartProbeMarked}, paired, "exactly one saved answer pairs with the completed call")
	require.Equal(t, []string{"running"}, receipts, "exactly one raw dispatch receipt, still marked running")
	require.Equal(t, session.EntryTypeToolCall, sourceType, "the raw dispatch receipt is a tool call record")
	require.Len(t, settlements, 1, "exactly one saved settlement for the completed call")
	require.Equal(t, sourceAddr, settlements[0].Target, "the settlement targets the original dispatch record")
	require.Equal(t, "running", settlements[0].IfStatus, "the settlement applies to the running call")
	require.Equal(t, "success", settlements[0].ToolCall.Status, "the saved settlement records success")
	require.Len(t, visible, 1, "the completed call has one card on reopening")
	require.Equal(t, "success", visible[0].Status)
	require.Equal(t, beforeStartProbeMarked, visible[0].Result["text"])
}
