//go:build s1seams

package agent

// B6 reserved-only case (#2486): a call whose start was admitted and written,
// paused before its body runs, is closed as skipped by a new message and as
// cancelled by polite Stop — no body, one saved end updated in place, and the
// admitted sibling's saved end exists when Stop finishes or the next model
// request starts (spec Exits and terminal receipts, BDD row B6).

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

func TestToolCallsTogether_SteerAndPoliteStop_ReservedOnly(t *testing.T) {
	t.Run("a new message closes a reserved-only call as skipped", func(t *testing.T) {
		togetherReservedOnlyCase(t, false)
	})
	t.Run("a polite Stop closes a reserved-only call as cancelled", func(t *testing.T) {
		togetherReservedOnlyCase(t, true)
	})
}

func togetherReservedOnlyCase(t *testing.T, stop bool) {
	stopTest := stop
	if stopTest {
		lateHardCut(t)
	}
	const (
		callA     = "exit-b6r-a"
		callB     = "exit-b6r-b"
		pathA     = "/b6r-a"
		pathB     = "/b6r-b"
		markerA   = "B6R-BODY-A-2486"
		markerB   = "B6R-BODY-B-2486"
		steerText = "TOGETHER-B6R-NEW-MESSAGE-2486"
	)
	gate := newTogetherGate(pathA, pathB)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: markerA, pathB: markerB}, nil)
	t.Cleanup(gate.releaseAll)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("turn done after the reserved slot closes")
	capture := &togetherCapture{}
	var loopProvider providers.LLMProvider = provider
	if !stopTest {
		loopProvider = &togetherProvider{ScenarioProvider: provider, capture: capture}
	}
	al := newRepeatStopLoop(t, loopProvider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)

	bReserved := make(chan struct{})
	bProceed := make(chan struct{})
	var reservedOnce, proceedOnce sync.Once
	releaseB := func() { proceedOnce.Do(func() { close(bProceed) }) }
	defer releaseB()
	t.Cleanup(releaseB)
	restore := testseam.SetAfterToolStart(func(id string) {
		if id != callB {
			return
		}
		reservedOnce.Do(func() { close(bReserved) })
		<-bProceed
	})
	t.Cleanup(restore)

	turn := startTogetherTranscriptTurn(t, al, capture, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA}, togetherOverlapWait)
	if !ok {
		releaseB()
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "the admitted sibling body must enter while the reserved call waits",
			"expected fetch body %s at the HTTP server; bodies entered: %v", pathA, entered)
		return
	}
	select {
	case <-bReserved:
	case <-time.After(togetherOverlapWait):
		releaseB()
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "the second call must reach a reserved start before its body",
			"expected call %s to pass start admission and its saved start receipt while call %s was held; it did not within %s",
			callB, callA, togetherOverlapWait)
		return
	}

	// The call is genuinely reserved: one saved running start, its body never
	// entered yet.
	statusB, countB := togetherSavedStatus(t, turn.store, turn.sid, callB)
	require.Equal(t, 1, countB, "SETUP: the reserved call has one saved start record")
	require.Equal(t, "running", statusB, "SETUP: the reserved call's saved start is running before body entry")
	require.Equal(t, 0, gate.countEntered(pathB), "SETUP: the reserved call's body has not entered")

	// One sibling body is held; trigger the exit while the call is reserved.
	if !stopTest {
		require.NoError(t, al.Steer(providers.Message{Role: "user", Content: steerText}),
			"enqueue the new message while the call is reserved")
	} else {
		require.True(t, pressStop(al), "Stop is accepted while the call is reserved")
	}

	// Let the reserved start continue: it must observe the exit and never enter
	// its body. Release the admitted sibling so the turn can finish.
	releaseB()
	gate.releaseOne(pathA)
	require.True(t, turn.wait(togetherSettleWait), "the turn completes after the yielded exits settle")
	if !stopTest {
		require.NoError(t, turn.err, "steering resumes the turn without failing it")
	}

	assert.Equal(t, 0, gate.countEntered(pathB), "the reserved-only call must never enter its body")

	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the admitted sibling settles with an end: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "the reserved-only call closes with an end: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callA), "one end receipt for the admitted sibling")
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "one end receipt for the reserved-only call")
	assert.Less(t, endA, endB, "admitted settlement precedes the reserved-only closure: %s", togetherExitEventsString(events))
	assert.False(t, events[endA].isError, "the admitted sibling succeeded: %s", events[endA].result)
	assert.Contains(t, events[endA].result, markerA, "the admitted sibling keeps its own result")
	assert.NotContains(t, events[endB].result, markerB, "the reserved-only call did not run; its end has no body result")
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	require.GreaterOrEqual(t, turnEnd, 0, "the turn ends with a terminal event: %s", togetherExitEventsString(events))
	assert.Greater(t, turnEnd, endB, "the turn end comes after the last tool end: %s", togetherExitEventsString(events))

	wantB := "skipped"
	if stopTest {
		wantB = "cancelled"
		assert.True(t, events[endB].cancelled, "a reserved-only call closed by Stop gets a cancelled end")
		assert.Equal(t, 1, provider.CallCount(), "a stopped turn makes no further model request")
		statusA, countA := togetherSavedStatus(t, turn.store, turn.sid, callA)
		assert.Equal(t, 1, countA, "the admitted sibling has one saved end")
		assert.Equal(t, "success", statusA, "the admitted sibling saved as success")
		statusB, countB = togetherSavedStatus(t, turn.store, turn.sid, callB)
		assert.Equal(t, 1, countB, "the reserved-only call keeps one saved record updated in place")
		assert.Equal(t, wantB, statusB, "a reserved-only call closed by polite Stop saves a cancelled end")
	} else {
		require.Equal(t, 2, provider.CallCount(), "the turn asks the model once more after the reserved slot closes")
		chatCalls, secondCalls, secondMessages, secondErr := capture.snapshot()
		require.Equal(t, 2, chatCalls, "B6 steering capture observes the initial model request and the request after settlement")
		require.NoError(t, secondErr, "the saved transcript at the next model request must be readable")
		togetherAssertReservedSavedState(t, secondCalls, "before the next model request", callA, callB, wantB)

		toolCounts := map[string]int{}
		hasSteer, hasSkip, hasA := false, false, false
		for _, m := range secondMessages {
			if m.Role == "user" && strings.Contains(m.Content, steerText) {
				hasSteer = true
			}
			if m.Role == "tool" {
				toolCounts[m.ToolCallID]++
				switch m.ToolCallID {
				case callA:
					hasA = strings.Contains(m.Content, markerA)
				case callB:
					hasSkip = m.Content == "Skipped due to queued user message."
				}
			}
		}
		assert.Equal(t, 1, toolCounts[callA], "the model receives one result for the admitted sibling")
		assert.Equal(t, 1, toolCounts[callB], "the model receives one protocol skip result for the reserved-only call")
		assert.True(t, hasSteer, "the new message reaches the model after settlement")
		assert.True(t, hasA, "the model sees the admitted sibling's own result")
		assert.True(t, hasSkip, "the reserved-only call gets one protocol skip result, never a body")
	}
	saved, err := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, err, "saved transcript must be readable")
	togetherAssertReservedSavedState(t, saved, "after the turn", callA, callB, wantB)
}

func togetherAssertReservedSavedState(t *testing.T, calls []session.ToolCall, what, callA, callB, wantB string) {
	t.Helper()
	counts := map[string]int{}
	statuses := map[string]string{}
	indexes := map[string]int{}
	for i, c := range calls {
		id := string(c.ID)
		if id != callA && id != callB {
			continue
		}
		counts[id]++
		statuses[id] = c.Status
		indexes[id] = i
	}
	assert.Equal(t, 1, counts[callA], "%s: the admitted sibling has one saved record", what)
	assert.Equal(t, 1, counts[callB], "%s: the reserved-only call has one saved record updated in place", what)
	assert.Equal(t, "success", statuses[callA], "%s: the admitted sibling saved as success", what)
	assert.Equal(t, wantB, statuses[callB], "%s: the reserved-only call saved its closed status", what)
	if counts[callA] > 0 && counts[callB] > 0 {
		assert.Less(t, indexes[callA], indexes[callB],
			"%s: the reserved call's saved record follows the admitted sibling in reply order", what)
	}
}
