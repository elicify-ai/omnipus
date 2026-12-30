package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

var errReviewResultWrite = errors.New("review: one tool result write refused")

// reviewWriteOrderStore records the order in which tool-result model messages
// are saved and can refuse one selected tool result. Everything else is the
// real session store.
type reviewWriteOrderStore struct {
	*session.UnifiedStore
	mu      sync.Mutex
	written []string
	failID  string
	failErr error
	refused map[string]bool
}

func (s *reviewWriteOrderStore) AppendModelMessage(ctx context.Context, key string, in session.ModelAppend) (session.ModelSlot, session.WindowView, error) {
	if in.Message.Role == "tool" && in.Message.ToolCallID != "" {
		s.mu.Lock()
		if s.failID != "" && in.Message.ToolCallID == s.failID && (s.refused == nil || !s.refused[s.failID]) {
			if s.refused == nil {
				s.refused = map[string]bool{}
			}
			s.refused[s.failID] = true
			failErr := s.failErr
			s.mu.Unlock()
			return session.ModelSlot{}, session.WindowView{}, failErr
		}
		s.mu.Unlock()
	}
	slot, view, err := s.UnifiedStore.AppendModelMessage(ctx, key, in)
	if err == nil && in.Message.Role == "tool" && in.Message.ToolCallID != "" {
		s.mu.Lock()
		s.written = append(s.written, in.Message.ToolCallID)
		s.mu.Unlock()
	}
	return slot, view, err
}

func (s *reviewWriteOrderStore) writtenIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.written...)
}

func (s *reviewWriteOrderStore) refusedID(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused != nil && s.refused[id]
}

// reviewSyncEvent keeps the fields these tests observe synchronously through
// SetEventSyncTap. A request event is recorded before any provider call.
type reviewSyncEvent struct {
	kind          EventKind
	id            string
	tool          string
	reason        string
	result        string
	isError       bool
	iteration     int
	turnStatus    TurnEndStatus
	endIterations int
	endSessionID  string
}

type reviewSyncCapture struct {
	mu     sync.Mutex
	events []reviewSyncEvent
}

func newReviewSyncCapture(t *testing.T, al *AgentLoop) *reviewSyncCapture {
	t.Helper()
	c := &reviewSyncCapture{}
	al.SetEventSyncTap(func(evt Event) {
		row := reviewSyncEvent{kind: evt.Kind, iteration: evt.Meta.Iteration}
		switch p := evt.Payload.(type) {
		case ToolExecStartPayload:
			row.id, row.tool = string(p.ToolCallID), p.Tool
		case ToolExecEndPayload:
			row.id, row.tool, row.result = string(p.ToolCallID), p.Tool, p.Result
			row.isError = p.IsError
		case ToolExecSkippedPayload:
			row.tool, row.reason = p.Tool, p.Reason
		case TurnEndPayload:
			row.turnStatus, row.endIterations = p.Status, p.Iterations
			row.endSessionID = p.SessionID
		}
		c.mu.Lock()
		c.events = append(c.events, row)
		c.mu.Unlock()
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return c
}

func (c *reviewSyncCapture) snapshot() []reviewSyncEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]reviewSyncEvent(nil), c.events...)
}

func (c *reviewSyncCapture) llmRequests() []reviewSyncEvent {
	var out []reviewSyncEvent
	for _, e := range c.snapshot() {
		if e.kind == EventKindLLMRequest {
			out = append(out, e)
		}
	}
	return out
}

func (c *reviewSyncCapture) ends(id string) []reviewSyncEvent {
	var out []reviewSyncEvent
	for _, e := range c.snapshot() {
		if e.kind == EventKindToolExecEnd && e.id == id {
			out = append(out, e)
		}
	}
	return out
}

func (c *reviewSyncCapture) starts(id string) int {
	n := 0
	for _, e := range c.snapshot() {
		if e.kind == EventKindToolExecStart && e.id == id {
			n++
		}
	}
	return n
}

func (c *reviewSyncCapture) skippedIndex(code string) int {
	for i, e := range c.snapshot() {
		if e.kind == EventKindToolExecSkipped && strings.Contains(e.reason, code) {
			return i
		}
	}
	return -1
}

func (c *reviewSyncCapture) endIndex(id string) int {
	for i, e := range c.snapshot() {
		if e.kind == EventKindToolExecEnd && e.id == id {
			return i
		}
	}
	return -1
}

func (c *reviewSyncCapture) turnEnd() (reviewSyncEvent, bool) {
	for _, e := range c.snapshot() {
		if e.kind == EventKindTurnEnd {
			return e, true
		}
	}
	return reviewSyncEvent{}, false
}

func reviewHistoryToolMessages(t *testing.T, store *session.UnifiedStore, key string) []providers.Message {
	t.Helper()
	view, err := store.WindowView(context.Background(), key)
	require.NoError(t, err, "model window must be readable")
	history, _ := view.History()
	return togetherToolMessages(history)
}

// TestToolCallsTogether_OversizeRefusalWaitsForFirstResult covers the review's
// first finding: a second fetch whose arguments exceed the size cap must not
// publish its refusal before the first fetch's result is saved and sent live
// (spec Settle and ordering: reply order; every refusal waits for earlier
// pending calls).
func TestToolCallsTogether_OversizeRefusalWaitsForFirstResult(t *testing.T) {
	const (
		callA  = "review-oversize-a"
		callB  = "review-oversize-b"
		pathA  = "/review-oversize-first"
		pathB  = "/review-oversize-never"
		marker = "REVIEW-OVERSIZE-FIRST-2486"
	)
	gate := newTogetherGate(pathA)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{
		pathA: marker,
		pathB: "must-not-run",
	}, nil)
	provider := testutil.NewScenario()
	al := newRepeatStopLoop(t, provider)
	provider.WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		autoToolCall(callB, "fetch_url", reviewOversizeArgs(t, al.UserMessageBound(), server.URL+pathB)),
	}).WithText("review oversize complete")
	registerTogetherFetchTool(t, al)
	evCap := newReviewSyncCapture(t, al)
	var writes *reviewWriteOrderStore
	turn := startTogetherTranscriptTurn(t, al, nil, func(run *togetherTurn) {
		base, ok := run.inst.Sessions.(*session.UnifiedStore)
		require.True(t, ok, "SETUP: the agent must use the real session store")
		writes = &reviewWriteOrderStore{UnifiedStore: base}
		run.inst.Sessions = writes
	})

	entered, ok := waitTogetherPaths(gate, []string{pathA}, togetherSettleWait)
	require.True(t, ok, "SETUP: the first fetch body must enter; entered=%v", entered)
	gate.releaseAll()
	require.True(t, turn.wait(togetherSettleWait), "the turn finishes after the first result and second refusal")
	require.NoError(t, turn.err)

	assert.Equal(t, []string{pathA}, gate.enteredPaths(), "only the first fetch body runs")
	assert.Equal(t, 2, provider.CallCount(), "the model receives a second request with both results")
	msgs := togetherToolMessages(provider.LastMessages())
	require.Len(t, msgs, 2, "the second request carries one result per call")
	assert.Equal(t, []string{callA, callB}, []string{msgs[0].ToolCallID, msgs[1].ToolCallID},
		"the oversized refusal follows the first result in model history")
	assert.Contains(t, msgs[0].Content, marker, "first model result carries the first fetch's body")
	assert.Contains(t, msgs[1].Content, tools.ToolArgumentsTooLargeCode,
		"second model result is the arguments-too-large refusal")
	assert.Equal(t, []string{callA, callB}, writes.writtenIDs(),
		"the first result is saved before the refusal")

	events := evCap.snapshot()
	assert.Equal(t, 1, evCap.starts(callA), "first call starts once: %v", events)
	assert.Equal(t, 1, len(evCap.ends(callA)), "first call ends once: %v", events)
	assert.Equal(t, 0, evCap.starts(callB), "the oversized second call never starts: %v", events)
	assert.Zero(t, len(evCap.ends(callB)), "the oversized second call has no started end: %v", events)
	endA := evCap.endIndex(callA)
	skipB := evCap.skippedIndex(tools.ToolArgumentsTooLargeCode)
	require.GreaterOrEqual(t, skipB, 0, "the refusal is sent live: %v", events)
	assert.GreaterOrEqual(t, endA, 0, "the first end is sent live: %v", events)
	assert.Less(t, endA, skipB, "the first end is sent live before the second refusal: %v", events)
}

func reviewOversizeArgs(t *testing.T, bound int, url string) string {
	t.Helper()
	prefix := `{"url":"` + url + `?pad=`
	suffix := `"}`
	require.Greater(t, bound, len(prefix)+len(suffix), "SETUP: the size bound leaves room for one URL")
	args := prefix + strings.Repeat("q", bound-len(prefix)-len(suffix)+1) + suffix
	require.Len(t, args, bound+1, "SETUP: serialised arguments exceed the bound by one character")
	return args
}

// TestToolCallsTogether_FailedResultWriteEndsTurnWithoutInventedResult covers
// the review's second finding using the line-write failure exit (spec line 234):
// rate limit on, only the first fetch runs, saving its result fails. The turn
// must end without another model request, leave the saved start without an
// end unchanged in this process, never invent a result or end for either call,
// and leave the retained history recoverable on the next turn without a rerun.
func TestToolCallsTogether_FailedResultWriteEndsTurnWithoutInventedResult(t *testing.T) {
	const (
		callA  = "review-fault-a"
		callB  = "review-fault-b"
		pathA  = "/review-fault-first"
		pathB  = "/review-fault-never"
		marker = "REVIEW-FAULT-FIRST-2486"
	)
	gate := newTogetherGate(pathA, pathB)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{
		pathA: marker,
		pathB: "must-not-run",
	}, nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("must not be requested after the failed result write")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	require.NotNil(t, al.rateLimiter, "SETUP: the loop's tool rate limiter must exist")
	al.GetConfig().Sandbox.RateLimits.MaxAgentToolCallsPerMinute = 1
	evCap := newReviewSyncCapture(t, al)
	var writes *reviewWriteOrderStore
	turn := startTogetherTranscriptTurn(t, al, nil, func(run *togetherTurn) {
		run.inst.AgentType = "custom"
		base, ok := run.inst.Sessions.(*session.UnifiedStore)
		require.True(t, ok, "SETUP: the agent must use the real session store")
		writes = &reviewWriteOrderStore{UnifiedStore: base, failID: callA, failErr: errReviewResultWrite}
		run.inst.Sessions = writes
	})

	entered, ok := waitTogetherPaths(gate, []string{pathA}, togetherSettleWait)
	require.True(t, ok, "SETUP: the first fetch body must enter; entered=%v", entered)
	gate.releaseAll()
	require.True(t, turn.wait(togetherSettleWait), "the turn ends after the failed result write")

	assert.True(t, writes.refusedID(callA), "the targeted first-result write was refused")
	assert.Equal(t, []string{pathA}, gate.enteredPaths(), "only the first fetch body runs")
	assert.Equal(t, 1, provider.CallCount(), "no second provider call is made")
	require.Error(t, turn.err)
	assert.ErrorIs(t, turn.err, errReviewResultWrite, "the original storage error reaches the turn")

	// Independent synchronous observation: the turn must return from
	// executeToolCalls before a second model iteration starts. A request event
	// is emitted before the provider call, so count request events, not calls.
	requests := evCap.llmRequests()
	if assert.Equal(t, 1, len(requests), "the failed settlement must not enter the next model iteration") {
		assert.Equal(t, 1, requests[0].iteration, "the one request is the initial iteration")
	}
	requestsAfter := evCap.llmRequests()
	for _, r := range requestsAfter {
		assert.LessOrEqual(t, r.iteration, 1, "no request event for a later iteration")
	}
	end, ok := evCap.turnEnd()
	require.True(t, ok, "the turn emits a turn_end event")
	assert.Equal(t, TurnEndStatusError, end.turnStatus, "the failed write ends the turn as failed")
	assert.Equal(t, turn.sid, end.endSessionID, "turn_end names this transcript session")
	assert.Equal(t, 1, end.endIterations, "the turn reports one iteration")

	// The started call keeps its saved start without an end unchanged; the
	// unstarted rate-limited call gets no start, end, or result. Neither gets
	// an invented result or end after the failed append (spec line 234).
	statusA, countA := togetherSavedStatus(t, turn.store, turn.sid, callA)
	assert.Equal(t, 1, countA, "the started call keeps exactly one saved start record")
	assert.Equal(t, "running", statusA, "the saved start is unchanged and no missing end is claimed")
	statusB, countB := togetherSavedStatus(t, turn.store, turn.sid, callB)
	assert.Zero(t, countB, "the unstarted rate-limited call must not get an invented start or end")
	assert.Equal(t, "", statusB)
	assert.Equal(t, 1, evCap.starts(callA), "the started call emits one live start")
	assert.Zero(t, len(evCap.ends(callA)), "the failed result write invents no live end")
	assert.Zero(t, evCap.starts(callB), "the rate-limited call never starts")
	assert.Zero(t, len(evCap.ends(callB)), "the rate-limited call has no live end")
	assert.NotContains(t, turn.err.Error(), marker, "the error text does not publish the failed body result")

	// Retained history and next-turn recovery: the failed append left no tool
	// result in the model window; recovery removes the orphaned declaration
	// and records restart markers without inventing a result, an end, or a rerun.
	key := "together-" + turn.sid
	retained := reviewHistoryToolMessages(t, turn.store, key)
	assert.Empty(t, retained, "no tool result is in retained model history after the failed append")
	assert.Empty(t, writes.writtenIDs(), "no tool-result model message was saved")
	cleaned := RecoverOrphanedToolCalls(turn.store, key, nil)
	assert.Empty(t, togetherToolMessages(cleaned), "recovery invents no tool result")
	for _, m := range cleaned {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				assert.NotContains(t, []string{callA, callB}, tc.ID,
					"recovery removes the orphaned declaration from the next model view")
			}
		}
	}
	recovered := turn.store.GetHistory(key)
	markers := map[string]bool{}
	for _, m := range recovered {
		if m.Role == "system" && strings.Contains(m.Content, `"type":"turn_canceled_restart"`) {
			for _, id := range []string{callA, callB} {
				if strings.Contains(m.Content, `"tool_call_id":"`+id+`"`) {
					markers[id] = true
				}
			}
		}
	}
	assert.True(t, markers[callA], "next-turn recovery records a restart marker for the started orphan %s", callA)
	assert.True(t, markers[callB], "next-turn recovery records a restart marker for the unstarted orphan %s", callB)
	statusAAfter, countAAfter := togetherSavedStatus(t, turn.store, turn.sid, callA)
	assert.Equal(t, 1, countAAfter, "recovery does not duplicate the started record")
	assert.Equal(t, "running", statusAAfter, "recovery leaves the saved start without an end unchanged")
	statusBAfter, countBAfter := togetherSavedStatus(t, turn.store, turn.sid, callB)
	assert.Zero(t, countBAfter, "recovery does not fabricate an end for the unstarted call")
	assert.Equal(t, "", statusBAfter)
	assert.Equal(t, []string{pathA}, gate.enteredPaths(), "next-turn recovery does not rerun any tool body")
	assert.Equal(t, 1, provider.CallCount(), "next-turn recovery makes no provider call")
}
