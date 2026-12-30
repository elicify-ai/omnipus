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
	refusalLimitProbeID   = "waiting-snapshot"
	refusalLimitProbeTool = "browser_snapshot"
	refusalLimitAnswer    = "browser_snapshot: a person is driving the browser, so nothing was done. " +
		"This was refused three times in this turn already; do not repeat it. The person has not given it back. " +
		"Only a new chat message from them gives it back; notes from Omnipus at the end of the conversation are not one. " +
		"Open a tab of your own with browser_open_tab to go on, or say in your reply what you are waiting for: " +
		"the person's next message gives the browser back."
	refusalLimitStopAnswer = "Skipped: the turn was stopped before this tool call could start."
)

// FR-36 takes precedence over the browser control handover limit (FR-014/016).
func TestBrowserRefusalLimitHonorsStopBeforeStart(t *testing.T) {
	for _, row := range []struct {
		name string
		stop bool
	}{{"stop", true}, {"without_stop", false}} {
		t.Run(row.name, func(t *testing.T) { runBrowserRefusalLimitStop(t, row.stop) })
	}
}

func runBrowserRefusalLimitStop(t *testing.T, stop bool) {
	t.Helper()
	const read = "browser_get_text"
	const third = "third-refusal"
	// Three distinct reads reach the specified browser limit without exercising
	// the separate identical-call breaker. The next reply carries only the probe.
	provider := &truncationScriptedProvider{steps: []truncationScriptStep{
		{finishReason: "tool_calls", toolCalls: []providers.ToolCall{
			autoToolCall("first-refusal", read, `{"selector":"#one"}`),
			autoToolCall("second-refusal", read, `{"selector":"#two"}`),
			autoToolCall(third, read, `{"selector":"#three"}`),
		}},
		{finishReason: "tool_calls", toolCalls: []providers.ToolCall{autoToolCall(refusalLimitProbeID, refusalLimitProbeTool, `{}`)}},
		{finishReason: "stop", content: "I'll wait until you give the browser back."},
	}}
	al, _ := parityS022Loop(t, provider, true, false, func(cfg *config.Config) {
		offerToolLevels(cfg, refusalLimitProbeTool)
	})
	stubs := parityS022StubSteps(t, al, []string{read, refusalLimitProbeTool}, map[string]string{read: "allow", refusalLimitProbeTool: "allow"})
	stubs[read].fn = func(context.Context, map[string]any) *tools.ToolResult {
		// Simulate the external browser's control refusal, not the turn
		// ledger. A real dispatch must deliver this discriminator to it.
		const reason = "a human is currently controlling the browser"
		return &tools.ToolResult{ForLLM: reason, Deferred: &tools.ToolDeferral{Gate: "browser_control", Reason: reason}}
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
	require.Contains(t, thirdResults[0], "This was the third refusal in this turn; the same calls are now refused without being tried.", "fixture: the actual turn reached the refusal limit")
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
	require.Zero(t, stubs[refusalLimitProbeTool].callCount(), "the fourth call must never enter the browser tool body")
	assertBrowserRefusalLimitLive(t, al, live, sid, held.Meta.TurnID, stop)
	// The saved-chat check below reopens the same directory through a second
	// writable store. The live store must be finished first: with both open,
	// the reopen's reconciliation could read the live store's page publication
	// mid-write (job saving-build17-joined-github-…: "chat history
	// unavailable" / index_inconsistent "invalid history index framing").
	require.NoError(t, store.Close(), "close the live store before reopening the chat")
	require.True(t, store.Closed(), "the live store must finish closing before the chat is reopened")
	assertBrowserRefusalLimitSaved(t, store, sid, stop)
}

func assertBrowserRefusalLimitLive(t *testing.T, al *AgentLoop, live EventSubscription, sid, turnID string, stop bool) {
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
			if string(p.ToolCallID) == refusalLimitProbeID {
				require.Equal(t, sid, p.SessionID)
				events = append(events, "start")
			}
		case ToolExecEndPayload:
			if string(p.ToolCallID) == refusalLimitProbeID {
				require.Equal(t, sid, p.SessionID)
				events = append(events, "end: "+p.Result)
			}
		case ToolExecSkippedPayload:
			if p.Tool == refusalLimitProbeTool {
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
		require.Equal(t, []string{"stop accepted"}, skips, "the waiting call ends as skipped by Stop, not by the refusal limit")
	} else {
		require.Equal(t, []string{"start", "end: " + refusalLimitAnswer}, events, "the held call without Stop shows exactly one start and the limit answer")
		require.Equal(t, []string{"browser_control_gate_exhausted"}, skips)
	}
	require.Len(t, finishes, 1, "the held call must not lose or duplicate turn completion")
	require.Equal(t, sid, finishes[0].SessionID)
}

func assertBrowserRefusalLimitSaved(t *testing.T, store *session.UnifiedStore, sid string, stop bool) {
	t.Helper()
	archive, err := session.NewArchiveDayStore(store.BaseDir(), sid)
	require.NoError(t, err)
	var paired, receipts []string
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if m := record.ModelMessage; m != nil && m.Role == "tool" && m.ToolCallID == refusalLimitProbeID {
			require.NotNil(t, record.ToolResultFor)
			require.Equal(t, refusalLimitProbeID, record.ToolResultFor.ToolCallID)
			require.NotEmpty(t, record.ToolResultFor.AssistantEntryID)
			paired = append(paired, m.Content)
		}
		for _, call := range record.ToolCalls {
			if string(call.ID) == refusalLimitProbeID {
				receipts = append(receipts, call.Status)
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
			if string(call.ID) == refusalLimitProbeID {
				visible = append(visible, call)
			} else if call.Tool == "browser_get_text" {
				priorVisible++
			}
		}
	}
	require.Equal(t, 3, priorVisible, "the reopened history includes the three actually started calls")
	if stop {
		require.Equal(t, []string{refusalLimitStopAnswer}, paired, "exactly one saved answer pairs with the stopped call")
		require.Empty(t, receipts, "no running receipt or other tool card was saved for the stopped call")
		require.Empty(t, visible, "the stopped call must not appear as started when reopening the chat")
		return
	}
	require.Equal(t, []string{refusalLimitAnswer}, paired)
	require.Equal(t, []string{"cancelled"}, receipts, "one terminal receipt for the limit answer, never a running receipt")
	require.Len(t, visible, 1, "the held call has one card on reopening")
	require.Equal(t, "cancelled", visible[0].Status)
	require.Equal(t, refusalLimitAnswer, visible[0].Result["text"])
}
