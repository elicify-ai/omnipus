package agent

import (
	"context"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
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
	limitRefuseID = "limit-refuse"
	limitBashID   = "limit-bash"

	limitBashCommand = "echo tool-calls-together-bash"
	limitBashMarker  = "tool-calls-together-bash"

	limitHeldReply  = `{"results":[{"title":"Held field notes","url":"https://example.org/held","content":"Held observations from June."}]}`
	limitSecondText = "second message answer"

	// The only wording the model-facing results must carry verbatim.
	limitCutOffPhrase = "ran out of time or was cancelled"

	limitTurnTimeout = 15 * time.Second
)

// TestToolCallsTogether_TimeLimitKeepsEveryResult: one model answer with four
// calls; the first finishes, the second hangs until the turn context ends,
// the third must run alone and never starts, the fourth never starts either.
// Every call must keep one paired result in the model's saved history, so the
// next message sees the whole group instead of a crash recovery.
func TestToolCallsTogether_TimeLimitKeepsEveryResult(t *testing.T) {
	t.Run("the time limit keeps every result", func(t *testing.T) {
		runTimeLimitScenario(t, timeLimitSetup{
			deadline: true,
			calls:    limitFourCalls(),
			ids:      []string{deadlineBirch, deadlineHeld, limitBashID, deadlineCedar},
			hangPos:  1,
			skipped:  []string{"bash", "search_web"},
			check:    limitResultCheck,
		})
	})
	t.Run("a cancel keeps every result", func(t *testing.T) {
		runTimeLimitScenario(t, timeLimitSetup{
			deadline: false,
			calls:    limitFourCalls(),
			ids:      []string{deadlineBirch, deadlineHeld, limitBashID, deadlineCedar},
			hangPos:  1,
			skipped:  []string{"bash", "search_web"},
			check:    limitResultCheck,
		})
	})
	t.Run("a refused call in the middle is answered once", func(t *testing.T) {
		runTimeLimitScenario(t, timeLimitSetup{
			deadline: false,
			calls:    limitRefusedCalls(),
			ids:      []string{deadlineBirch, limitRefuseID, deadlineHeld, limitBashID, deadlineCedar},
			hangPos:  2,
			skipped:  []string{"fetch_url", "bash", "search_web"},
			deny:     map[string]config.ToolPolicy{"fetch_url": config.ToolPolicyDeny},
			check:    limitResultCheck,
		})
	})
	t.Run("a finished call behind the hanging one keeps its result", func(t *testing.T) {
		runTimeLimitScenario(t, timeLimitSetup{
			deadline: true,
			calls: []providers.ToolCall{
				deadlineCaseSearchCall(deadlineBirch),
				deadlineCaseSearchCall(deadlineHeld),
				deadlineCaseSearchCall(deadlineCedar),
			},
			ids:           []string{deadlineBirch, deadlineHeld, deadlineCedar},
			hangPos:       1,
			finishedAfter: true,
			check:         limitFinishedSiblingCheck,
		})
	})
	t.Run("control without a time limit runs all four calls", func(t *testing.T) {
		runTimeLimitControl(t)
	})
}

type timeLimitSetup struct {
	deadline bool
	calls    []providers.ToolCall
	ids      []string
	hangPos  int
	// finishedAfter: the call behind the hanging one ends before the limit.
	finishedAfter bool
	// skipped: the tools whose calls never start, in reply order.
	skipped []string
	deny    map[string]config.ToolPolicy
	check   func(t *testing.T, where, id, content string)
}

func limitFourCalls() []providers.ToolCall {
	return []providers.ToolCall{
		deadlineCaseSearchCall(deadlineBirch),
		deadlineCaseSearchCall(deadlineHeld),
		autoToolCall(limitBashID, "bash", `{"command":"`+limitBashCommand+`"}`),
		deadlineCaseSearchCall(deadlineCedar),
	}
}

func limitRefusedCalls() []providers.ToolCall {
	return []providers.ToolCall{
		deadlineCaseSearchCall(deadlineBirch),
		autoToolCall(limitRefuseID, "fetch_url", `{"url":"https://example.org/refused"}`),
		deadlineCaseSearchCall(deadlineHeld),
		autoToolCall(limitBashID, "bash", `{"command":"`+limitBashCommand+`"}`),
		deadlineCaseSearchCall(deadlineCedar),
	}
}

func limitSearchReply(query string) string {
	switch query {
	case deadlineBirch:
		return deadlineBirchReply
	case deadlineHeld:
		return limitHeldReply
	case deadlineCedar:
		return deadlineCedarReply
	default:
		return ""
	}
}

// newTimeLimitCase wires the real loop and the real search and shell tools
// around a scripted model reply: first the tool calls, then the final text.
func newTimeLimitCase(t *testing.T, serverURL string, calls []providers.ToolCall, replyText string, deny map[string]config.ToolPolicy) (*deadlineSearchCase, *truncationScriptedProvider, func() []map[string]any) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	provider := &truncationScriptedProvider{steps: []truncationScriptStep{
		{finishReason: "tool_calls", toolCalls: calls},
		{finishReason: "stop", content: replyText},
	}}
	al := newRepeatStopLoop(t, provider)
	allowToolsForAllAgents(t, al, "search_web", "bash")
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: chat agent registered")
	if len(deny) > 0 {
		policies := map[string]config.ToolPolicy{
			"search_web": config.ToolPolicyAllow,
			"bash":       config.ToolPolicyAllow,
		}
		for name, policy := range deny {
			policies[name] = policy
		}
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
	}
	installDeadlineCaseSearch(t, inst, serverURL)
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(inst.ID, "search_web"))
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(inst.ID, "bash"))
	for name, policy := range deny {
		require.Equal(t, string(policy), al.ResolveApprovalToolPolicy(inst.ID, name))
	}
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, deadlineWeb, inst.ID)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	readAudit := swapAuditLogger(t, al)
	f := &deadlineSearchCase{loop: al, inst: inst, store: store, sid: meta.ID, ready: make(chan int, len(calls))}
	al.onToolReplyBodyReady = func(pos int) { f.ready <- pos }
	return f, provider, readAudit
}

// timeLimitEvents records the live tool events of the session's turns.
type timeLimitEvents struct {
	mu     sync.Mutex
	starts []string
	ends   []ToolExecEndPayload
	skips  []string
}

func (r *timeLimitEvents) install(t *testing.T, f *deadlineSearchCase, beforeStart func(id string)) {
	t.Helper()
	f.loop.SetEventSyncTap(func(event Event) {
		switch p := event.Payload.(type) {
		case ToolExecStartPayload:
			if event.Kind != EventKindToolExecStart || p.SessionID != f.sid {
				return
			}
			if beforeStart != nil {
				beforeStart(string(p.ToolCallID))
			}
			r.mu.Lock()
			r.starts = append(r.starts, string(p.ToolCallID))
			r.mu.Unlock()
		case ToolExecEndPayload:
			if event.Kind != EventKindToolExecEnd || p.SessionID != f.sid {
				return
			}
			r.mu.Lock()
			r.ends = append(r.ends, p)
			r.mu.Unlock()
		case ToolExecSkippedPayload:
			r.mu.Lock()
			r.skips = append(r.skips, p.Tool)
			r.mu.Unlock()
		}
	})
	t.Cleanup(func() { f.loop.SetEventSyncTap(nil) })
}

func (r *timeLimitEvents) snapshot() ([]string, []ToolExecEndPayload) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.starts...), append([]ToolExecEndPayload(nil), r.ends...)
}

func (r *timeLimitEvents) skipped() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.skips...)
}

func runTimeLimitScenario(t *testing.T, sc timeLimitSetup) {
	t.Helper()
	watchdog := deadlineCaseWatchdog(t)
	server := newDeadlineSearchServer(t, limitSearchReply)
	f, provider, readAudit := newTimeLimitCase(t, server.URL, sc.calls, limitSecondText, sc.deny)
	hangID := sc.ids[sc.hangPos]

	events := &timeLimitEvents{}
	allowHangStart := make(chan struct{})
	var allowOnce sync.Once
	releaseStart := func() { allowOnce.Do(func() { close(allowHangStart) }) }
	defer releaseStart()
	heldAtTransport := make(chan struct{})
	events.install(t, f, func(id string) {
		var wait <-chan struct{}
		switch {
		case id == hangID:
			wait = allowHangStart
		case sc.finishedAfter && id == sc.ids[sc.hangPos+1]:
			wait = heldAtTransport
		default:
			return
		}
		select {
		case <-wait:
		case <-watchdog.Done():
		}
	})

	// Hold the hanging call at the HTTP boundary so no result can reach the
	// batch before the turn context ends. The first call's GetConn is over
	// before the hold is armed, and the hold takes exactly one request.
	releaseHeld := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseHeld) })
	defer unblock()
	var holdArmed atomic.Bool
	traced := httptrace.WithClientTrace(watchdog, &httptrace.ClientTrace{GetConn: func(addr string) {
		if addr == server.Listener.Addr().String() && holdArmed.CompareAndSwap(true, false) {
			close(heldAtTransport)
			select {
			case <-releaseHeld:
			case <-watchdog.Done():
			}
		}
	}})

	var turnCtx context.Context
	var cancel context.CancelFunc
	if sc.deadline {
		turnCtx, cancel = context.WithTimeout(traced, limitTurnTimeout)
	} else {
		turnCtx, cancel = context.WithCancel(traced)
	}
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, f.run)

	require.Equal(t, 0, awaitDeadlineCase(t, watchdog, f.ready, "the first call body to return"),
		"fixture: the first call must finish before the hanging call requests")
	holdArmed.Store(true)
	releaseStart()
	awaitDeadlineCase(t, watchdog, heldAtTransport, "the hanging call at the held HTTP boundary")
	if sc.finishedAfter {
		require.Equal(t, sc.hangPos+1, awaitDeadlineCase(t, watchdog, f.ready, "the call behind the hanging one to return"))
		require.NoError(t, turnCtx.Err(), "fixture: that call finished before the turn ended")
	}
	if sc.deadline {
		awaitDeadlineCase(t, watchdog, turnCtx.Done(), "the turn time limit to pass")
	} else {
		cancel()
	}
	err := awaitDeadlineCase(t, watchdog, done, "the turn to finish")
	unblock()
	require.Equal(t, sc.hangPos, awaitDeadlineCase(t, watchdog, f.ready, "the released call body to return"),
		"fixture: the released body belongs to the hanging call")

	// The turn keeps its typed exit.
	if sc.deadline {
		assert.ErrorIs(t, err, context.DeadlineExceeded, "a time-limited turn keeps its timed out outcome")
		assert.ErrorIs(t, err, ErrTurnTimedOut, "a time-limited turn keeps its timed out exit")
	} else {
		assert.ErrorIs(t, err, context.Canceled, "a cancelled turn keeps its cancelled outcome")
		assert.ErrorIs(t, err, ErrTurnCanceled, "a cancelled turn keeps its cancelled exit")
	}

	// Chat entries: the finished call is success, the cut off call is
	// cancelled, never-started calls leave no started entry.
	startedOutcomes := []deadlineCaseOutcome{{sc.ids[0], "success"}, {hangID, "cancelled"}}
	startedIDs := []string{sc.ids[0], hangID}
	if sc.finishedAfter {
		startedOutcomes = append(startedOutcomes, deadlineCaseOutcome{sc.ids[sc.hangPos+1], "success"})
		startedIDs = append(startedIDs, sc.ids[sc.hangPos+1])
	}
	saved := deadlineCaseReadCalls(t, f.store, f.sid)
	assert.Equal(t, startedOutcomes, deadlineCaseSavedOutcomes(saved),
		"chat transcript: success for a finished call, cancelled for the cut off call, nothing for never-started calls")
	if len(saved) > 0 {
		text, _ := saved[0].Result["text"].(string)
		assert.Contains(t, text, "Birch observations from April.", "chat transcript: the finished call keeps its real result text")
	}

	// Live events: exactly one end per started call.
	starts, ends := events.snapshot()
	assert.Equal(t, startedIDs, starts, "live: only the started calls have a start event")
	assert.Equal(t, sc.skipped, events.skipped(), "live: one skipped event for each call that never started, in reply order")
	assert.Equal(t, startedOutcomes, timeLimitEndOutcomes(ends), "live: exactly one end per started call, in reply order")
	for _, end := range ends {
		switch string(end.ToolCallID) {
		case sc.ids[0]:
			assert.False(t, end.Cancelled, "live: the finished call is not cancelled")
			assert.Contains(t, end.Result, "Birch observations from April.", "live: the finished call keeps its real result text")
		case hangID:
			assert.True(t, end.Cancelled, "live: the cut off call ends cancelled")
			assert.NotContains(t, end.Result, "Held observations", "live: the cut off call holds no real result text")
		}
	}

	// Saved model history after the turn: one result per call, in reply order.
	assertEveryCallHasOneResult(t, "saved model history after the turn", f.store.GetHistory(f.sid), sc.ids, sc.check)

	// A second message in the same session reaches the model with the whole
	// group intact and no crash-recovery marker.
	require.NoError(t, f.run(watchdog), "a second message in the same session")
	requests := provider.Requests()
	require.Equal(t, 2, len(requests), "one model request for the first turn and one for the second message")
	assertEveryCallHasOneResult(t, "the request that reaches the model on the second message", requests[len(requests)-1], sc.ids, sc.check)
	assertNoRestartMarkerIn(t, "saved model history after the second message", f.store.GetHistory(f.sid))
	assertNoRestartAudit(t, readAudit())
}

func runTimeLimitControl(t *testing.T) {
	t.Helper()
	watchdog := deadlineCaseWatchdog(t)
	server := newDeadlineSearchServer(t, limitSearchReply)
	calls := limitFourCalls()
	ids := []string{deadlineBirch, deadlineHeld, limitBashID, deadlineCedar}
	f, provider, _ := newTimeLimitCase(t, server.URL, calls, limitSecondText, nil)
	events := &timeLimitEvents{}
	events.install(t, f, nil)

	done := startDeadlineCaseTurn(t, watchdog, f.run)
	require.NoError(t, awaitDeadlineCase(t, watchdog, done, "the control turn to finish"),
		"without a time limit all four calls run and the turn succeeds")
	require.Equal(t, 2, provider.CallCount(), "one tool round and one final answer")

	check := func(t *testing.T, where, id, content string) {
		t.Helper()
		switch id {
		case deadlineBirch:
			assert.Contains(t, content, "Birch field notes", "%s: %s keeps its real result text", where, id)
			assert.Contains(t, content, "Birch observations from April.", "%s: %s keeps its real result text", where, id)
		case deadlineHeld:
			assert.Contains(t, content, "Held field notes", "%s: %s keeps its real result text", where, id)
			assert.Contains(t, content, "Held observations from June.", "%s: %s keeps its real result text", where, id)
		case limitBashID:
			assert.Contains(t, content, limitBashMarker, "%s: %s keeps its real output", where, id)
		case deadlineCedar:
			assert.Contains(t, content, "Cedar field notes", "%s: %s keeps its real result text", where, id)
			assert.Contains(t, content, "Cedar observations from May.", "%s: %s keeps its real result text", where, id)
		default:
			t.Errorf("%s: unexpected call id in the control check: %q", where, id)
		}
	}

	requests := provider.Requests()
	require.Equal(t, 2, len(requests), "the control turn sends the tool results back to the model once")
	assertEveryCallHasOneResult(t, "control: the request after the tool round", requests[1], ids, check)
	assertEveryCallHasOneResult(t, "control: saved model history", f.store.GetHistory(f.sid), ids, check)

	want := []deadlineCaseOutcome{
		{deadlineBirch, "success"}, {deadlineHeld, "success"}, {limitBashID, "success"}, {deadlineCedar, "success"},
	}
	saved := deadlineCaseReadCalls(t, f.store, f.sid)
	assert.Equal(t, want, deadlineCaseSavedOutcomes(saved), "control: every call is saved as success, in reply order")
	starts, ends := events.snapshot()
	assert.Equal(t, ids, starts, "control: every call starts, in reply order")
	assert.Equal(t, want, timeLimitEndOutcomes(ends), "control: one successful end per call, in reply order")
}

func timeLimitEndOutcomes(ends []ToolExecEndPayload) []deadlineCaseOutcome {
	out := make([]deadlineCaseOutcome, 0, len(ends))
	for _, end := range ends {
		status := "success"
		if end.Cancelled {
			status = "cancelled"
		} else if end.IsError {
			status = "error"
		}
		out = append(out, deadlineCaseOutcome{string(end.ToolCallID), status})
	}
	return out
}

// assertEveryCallHasOneResult checks the assistant message's calls and the
// tool results paired with them: one result per call, in the order of the
// answer, with no restart marker anywhere in the messages.
func assertEveryCallHasOneResult(t *testing.T, where string, msgs []providers.Message, ids []string, check func(t *testing.T, where, id, content string)) {
	t.Helper()
	var assistantCalls []providers.ToolCall
	found := false
	for _, m := range msgs {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			assistantCalls = m.ToolCalls
			found = true
			break
		}
	}
	if !assert.True(t, found, "%s: the assistant message with the tool calls must stay in the model history", where) {
		return
	}
	callIDs := make([]string, 0, len(assistantCalls))
	for _, tc := range assistantCalls {
		callIDs = append(callIDs, tc.ID)
	}
	if !assert.Equal(t, ids, callIDs, "%s: the assistant message must keep its calls in answer order", where) {
		return
	}

	var results []providers.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			results = append(results, m)
		}
	}
	resultIDs := make([]string, 0, len(results))
	byID := make(map[string]string, len(results))
	for _, m := range results {
		resultIDs = append(resultIDs, m.ToolCallID)
		byID[m.ToolCallID] = m.Content
	}
	assert.Equal(t, ids, resultIDs, "%s: every call must have exactly one result, in answer order", where)
	for _, id := range ids {
		if content, ok := byID[id]; ok {
			check(t, where, id, content)
		}
	}
	assertNoRestartMarkerIn(t, where, msgs)
}

func assertNoRestartMarkerIn(t *testing.T, where string, msgs []providers.Message) {
	t.Helper()
	for _, m := range msgs {
		assert.NotContains(t, m.Content, "turn_canceled_restart", "%s: the history must carry no crash-recovery marker (role %s)", where, m.Role)
	}
}

func assertNoRestartAudit(t *testing.T, rows []map[string]any) {
	t.Helper()
	var restarts []map[string]any
	for _, row := range rows {
		details, _ := row["details"].(map[string]any)
		if reason, _ := details["reason"].(string); reason == "restart" {
			restarts = append(restarts, row)
		}
	}
	assert.Empty(t, restarts, "the audit log must carry no restart entry for a turn that ended by time limit or cancel; rows: %v", rows)
}

func containsAnyText(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func limitFinishedSiblingCheck(t *testing.T, where, id, content string) {
	t.Helper()
	if id != deadlineCedar {
		limitResultCheck(t, where, id, content)
		return
	}
	assert.Contains(t, content, "Cedar field notes", "%s: %s keeps its real search result text; got %q", where, id, content)
	assert.Contains(t, content, "Cedar observations from May.", "%s: %s keeps its real search result text; got %q", where, id, content)
	assert.NotContains(t, strings.ToLower(content), limitCutOffPhrase, "%s: %s finished before the turn ended; got %q", where, id, content)
}

func limitResultCheck(t *testing.T, where, id, content string) {
	t.Helper()
	switch id {
	case deadlineBirch:
		assert.Contains(t, content, "Birch field notes", "%s: %s keeps its real search result text; got %q", where, id, content)
		assert.Contains(t, content, "Birch observations from April.", "%s: %s keeps its real search result text; got %q", where, id, content)
		assert.NotContains(t, strings.ToLower(content), limitCutOffPhrase, "%s: %s finished before the turn ended; got %q", where, id, content)
	case deadlineHeld:
		assertCutOffWhileRunning(t, where, id, content)
		assert.NotContains(t, content, "Held field notes", "%s: %s must hold no real search result text; got %q", where, id, content)
		assert.NotContains(t, content, "Held observations", "%s: %s must hold no real search result text; got %q", where, id, content)
	case limitRefuseID:
		assert.Contains(t, content, "permission_denied", "%s: %s must be answered by its refusal; got %q", where, id, content)
		assert.Contains(t, content, "fetch_url", "%s: %s refusal names the refused tool; got %q", where, id, content)
		assert.NotContains(t, strings.ToLower(content), limitCutOffPhrase, "%s: %s must be answered by its refusal, not by a time-limit answer; got %q", where, id, content)
	case limitBashID, deadlineCedar:
		assertNeverStarted(t, where, id, content)
		assert.NotContains(t, content, "Cedar field notes", "%s: %s must hold no real search result text; got %q", where, id, content)
		assert.NotContains(t, content, limitBashMarker, "%s: %s must hold no shell output; got %q", where, id, content)
	default:
		t.Errorf("%s: unexpected call id in the result check: %q", where, id)
	}
}

// A call cut off while running says it was running; only the phrase
// "ran out of time or was cancelled" is required verbatim.
func assertCutOffWhileRunning(t *testing.T, where, id, content string) {
	t.Helper()
	lower := strings.ToLower(content)
	assert.Contains(t, lower, limitCutOffPhrase, "%s: %s was cut off and must say the turn ran out of time or was cancelled; got %q", where, id, content)
	assert.True(t, containsAnyText(lower, "running", "cut off", "interrupt", "in progress", "mid-run", "stopped while"),
		"%s: %s was cut off while running; its result must say so; got %q", where, id, content)
	assert.False(t, containsAnyText(lower, "never started", "never ran", "not started", "did not start", "didn't start", "could not start", "couldn't start", "could start", "before this tool call", "before the tool call"),
		"%s: %s had started, so its result must not say it never started; got %q", where, id, content)
}

// A call that never started says it never started.
func assertNeverStarted(t *testing.T, where, id, content string) {
	t.Helper()
	lower := strings.ToLower(content)
	assert.Contains(t, lower, limitCutOffPhrase, "%s: %s never started and must say the turn ran out of time or was cancelled; got %q", where, id, content)
	assert.True(t, containsAnyText(lower, "never started", "never ran", "not started", "not run", "did not start", "didn't start", "could not start", "couldn't start", "could start", "before this tool call", "before the tool call", "not begun"),
		"%s: %s never started; its result must say so; got %q", where, id, content)
	assert.False(t, containsAnyText(lower, "was running", "while running", "still running", "interrupt", "in progress", "mid-run"),
		"%s: %s never started, so its result must not say it was cut off while running; got %q", where, id, content)
}
