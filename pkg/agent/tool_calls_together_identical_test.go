package agent

// Identical tool calls run one after the other, also when they have no
// arguments (spec line 58, docs/internal/specs/2486-tool-calls-together.md).
// "null" and "{}" count as the same. The first body is held by a gate and the
// second body's start is observed through the gate and the event timeline;
// different arguments stay together (control).

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	togetherIdenticalCallA     = "t2486-identical-a"
	togetherIdenticalCallB     = "t2486-identical-b"
	togetherIdenticalAgentID   = "agent-identical-2486"
	togetherIdenticalAgentName = "Identical Agent 2486"
	// togetherIdenticalHoldWindow is how long the held first body watches
	// for the identical second call to start before releasing the first.
	togetherIdenticalHoldWindow = 500 * time.Millisecond
)

func TestToolCallsTogether_Identical(t *testing.T) {
	t.Run("two list_agents calls with an empty object run one after the other", func(t *testing.T) {
		togetherIdenticalHeldSecond(t, `{}`, `{}`)
	})
	t.Run("empty argument text equals an empty object", func(t *testing.T) {
		togetherIdenticalHeldSecond(t, `{}`, ``)
	})
	t.Run("two calls with different arguments overlap (control)", togetherPairOverlapGetAgent)
	t.Run("toolCallSignature treats nil and empty object alike", togetherIdenticalSignature)
}

// togetherIdenticalHeldSecond sends two list_agents calls with the given
// argument texts in one answer. The first body is held in the gate; the test
// releases it and waits for the second body to start, then checks that the
// second started only after the first ended.
func togetherIdenticalHeldSecond(t *testing.T, argsFirst, argsSecond string) {
	t.Helper()
	gate := newTogetherGate("first", "second")
	t.Cleanup(gate.releaseAll)

	var calls atomic.Int32
	var firstFinishedWhenSecondEntered atomic.Bool

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(togetherIdenticalCallA, "list_agents", argsFirst),
		autoToolCall(togetherIdenticalCallB, "list_agents", argsSecond),
	}).WithText("done-identical")

	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
		n := calls.Add(1)
		if n == 1 {
			gate.arrive("first")
			defer gate.leave("first")
			gate.holdContext(context.Background(), "first")
		} else {
			firstFinishedWhenSecondEntered.Store(togetherContainsAll(gate.finishedPaths(), "first"))
			gate.arrive("second")
			defer gate.leave("second")
			gate.holdContext(context.Background(), "second")
		}
		return []tools.AgentInfo{{
			ID: togetherIdenticalAgentID, Name: togetherIdenticalAgentName, Type: "Main",
		}}
	}))
	allowToolsForAllAgents(t, al, "list_agents")

	eventLog := newTogetherEventLog(t, al, nil)
	turn := startTogetherTurnInWorkspace(t, al, nil)

	entered, ok := waitTogetherPaths(gate, []string{"first"}, togetherSettleWait)
	if !ok {
		gate.releaseAll()
		t.Fatalf("the first list_agents body never entered within %s; entered: %v", togetherSettleWait, entered)
	}
	// While the first body is still held, watch for a bounded time that the
	// identical second call neither enters its body nor starts.
	holdWindow := time.NewTimer(togetherIdenticalHoldWindow)
	defer holdWindow.Stop()
watching:
	for {
		if togetherEventIndex(eventLog.snapshot(), EventKindToolExecStart, togetherIdenticalCallB) >= 0 {
			gate.releaseAll()
			t.Fatalf("the identical second call started while the first body was still held; spec line 58 requires the second to wait until the first ended; events: %s",
				togetherEventsString(eventLog.snapshot()))
		}
		if gate.countEntered("second") > 0 {
			gate.releaseAll()
			t.Fatalf("the identical second body entered while the first body was still held; spec line 58 requires the second to wait until the first ended; entered: %v",
				gate.enteredPaths())
		}
		select {
		case <-gate.enteredC:
		case <-eventLog.notify:
		case <-holdWindow.C:
			break watching
		}
	}
	gate.releaseOne("first")
	if entered, ok := waitTogetherPaths(gate, []string{"second"}, togetherSettleWait); !ok {
		gate.releaseAll()
		t.Fatalf("the second list_agents body never started within %s after the first was released; entered: %v",
			togetherSettleWait, entered)
	}
	gate.releaseOne("second")
	togetherWaitTurnFinished(t, turn, "list_agents")

	events := eventLog.snapshot()
	startA := togetherEventIndex(events, EventKindToolExecStart, togetherIdenticalCallA)
	endA := togetherEventIndex(events, EventKindToolExecEnd, togetherIdenticalCallA)
	startB := togetherEventIndex(events, EventKindToolExecStart, togetherIdenticalCallB)
	endB := togetherEventIndex(events, EventKindToolExecEnd, togetherIdenticalCallB)
	require.GreaterOrEqual(t, startA, 0, "call %s must produce a start event; events: %s", togetherIdenticalCallA, togetherEventsString(events))
	require.GreaterOrEqual(t, endA, 0, "call %s must produce an end event; events: %s", togetherIdenticalCallA, togetherEventsString(events))
	require.GreaterOrEqual(t, startB, 0, "call %s must produce a start event; events: %s", togetherIdenticalCallB, togetherEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "call %s must produce an end event; events: %s", togetherIdenticalCallB, togetherEventsString(events))
	assert.Less(t, startA, endA, "call A must start before it ends; events: %s", togetherEventsString(events))
	assert.Less(t, endA, startB,
		"the identical second call must start only after the first call ended (spec line 58); events: %s",
		togetherEventsString(events))
	assert.Less(t, startB, endB, "call B must start before it ends; events: %s", togetherEventsString(events))
	assert.True(t, firstFinishedWhenSecondEntered.Load(),
		"the first list_agents body must have ended before the second body started")

	enteredPaths, finishedPaths, active, maxActive := gate.snapshot()
	assert.Equal(t, []string{"first", "second"}, enteredPaths, "the two bodies must enter in reply order")
	assert.Equal(t, []string{"first", "second"}, finishedPaths, "the first body must finish before the second body")
	assert.Equal(t, 0, active, "no body may still be open after the turn")
	assert.Equal(t, 1, maxActive, "identical calls must never have two bodies open at the same time")

	for _, id := range []string{togetherIdenticalCallA, togetherIdenticalCallB} {
		assert.Equal(t, 1, togetherToolResultCount(t, provider, id),
			"call %s must get exactly one result; a held identical call must not be dropped or duplicated", id)
		togetherRequireEnd(t, events, id, false)
		got := toolResultText(t, provider, id)
		assert.Contains(t, got, togetherIdenticalAgentID, "call %s must return the agent list content", id)
		assert.Contains(t, got, togetherIdenticalAgentName, "call %s must return the agent list content", id)
	}
}

// togetherIdenticalSignature checks that nil and an empty object produce one
// signature for the same tool, and both differ from a call with arguments.
func togetherIdenticalSignature(t *testing.T) {
	t.Helper()
	nilSig := toolCallSignature("list_agents", nil)
	emptySig := toolCallSignature("list_agents", map[string]any{})
	argsSig := toolCallSignature("list_agents", map[string]any{"a": 1})
	assert.Equal(t, emptySig, nilSig, "nil arguments and an empty object must share one signature (spec line 58)")
	assert.NotEqual(t, nilSig, argsSig, "nil arguments must differ from {\"a\":1}")
	assert.NotEqual(t, emptySig, argsSig, "empty arguments must differ from {\"a\":1}")
}
