// New test file: the window between the model's answer and the start of its
// set_todos call. A person's Stop, or a successful /clear, accepted in that
// window must leave no open checklist card in the chat, although the call has
// not started yet. A new turn's update works as usual, and a Stop by an agent
// leaves the checklist open.
//
// The order is forced by a real tool interceptor mounted on the loop: it holds
// the set_todos call before the tool starts, the Stop is sent and accepted
// while the call is held, and only then is the call let go.

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// sccwModel scripts the model: after askForChecklist the next model call
// answers with that set_todos call, every other call with plain text.
type sccwModel struct {
	mu     sync.Mutex
	queued *providers.FunctionCall
	issued int
	prov   *sccProvider
}

func newSccwModel() *sccwModel {
	m := &sccwModel{prov: &sccProvider{}}
	m.prov.onCall = func(_ context.Context, _ int, _ []providers.Message) (*providers.LLMResponse, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.queued == nil {
			return &providers.LLMResponse{Content: "scc ok"}, nil
		}
		fc := m.queued
		m.queued = nil
		m.issued++
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID:       fmt.Sprintf("sccw-todos-%d", m.issued),
			Function: fc,
		}}}, nil
	}
	return m
}

func (m *sccwModel) askForChecklist(t *testing.T, goal, item string) {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"outcome": goal,
		"todos": []any{map[string]any{
			"text":        item,
			"active_form": "Working on " + item,
			"status":      "in_progress",
		}},
	})
	require.NoError(t, err)
	m.mu.Lock()
	defer m.mu.Unlock()
	require.Nil(t, m.queued, "SETUP: the previous scripted set_todos call was never issued")
	m.queued = &providers.FunctionCall{Name: "set_todos", Arguments: string(args)}
}

// sccwGate is a tool interceptor that holds the first set_todos call before the
// tool starts, until release is called. Later calls pass straight through.
type sccwGate struct {
	taken       atomic.Bool
	entered     chan struct{}
	released    chan struct{}
	releaseOnce sync.Once
}

func (g *sccwGate) BeforeTool(
	_ context.Context,
	call *ToolCallHookRequest,
) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == "set_todos" && g.taken.CompareAndSwap(false, true) {
		close(g.entered)
		<-g.released
	}
	return call, HookDecision{Action: HookActionContinue}, nil
}

func (g *sccwGate) AfterTool(
	_ context.Context,
	result *ToolResultHookResponse,
) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

func (g *sccwGate) release() { g.releaseOnce.Do(func() { close(g.released) }) }

// sccwNewEnv builds the real loop with set_todos allowed and the gate mounted.
// The forced hard stop and the interceptor time limit are both pushed far out,
// so neither can move the held call while the test sends the Stop, and a Stop
// that waited for the held call could not return.
func sccwNewEnv(t *testing.T) (*sccEnv, *sccwModel, *sccwGate) {
	t.Helper()
	oldHardAbortDelay := cancelHardAbortDelay
	cancelHardAbortDelay = time.Minute
	t.Cleanup(func() { cancelHardAbortDelay = oldHardAbortDelay })

	model := newSccwModel()
	env := newSccEnvWithProvider(t, model.prov)
	allowToolsForAllAgents(t, env.al, "set_todos")
	gate := &sccwGate{entered: make(chan struct{}), released: make(chan struct{})}
	env.al.hooks.ConfigureTimeouts(0, time.Minute, 0)
	require.NoError(t, env.al.MountHook(NamedHook("sccw-hold-set-todos", gate)), "SETUP: mount the gate")
	// Registered last, so it runs first: a failed test never leaves the call held.
	t.Cleanup(gate.release)
	return env, model, gate
}

// sccwStartHeldTurn sends one message and returns once the model has answered
// with set_todos and the call is held before the tool starts.
func sccwStartHeldTurn(t *testing.T, env *sccEnv, gate *sccwGate, sid string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	select {
	case <-gate.entered:
	case err := <-done:
		t.Fatalf("SETUP: window not hit: the turn ended (%v) before the set_todos call was held", err)
	case <-time.After(10 * time.Second):
		t.Fatal("SETUP: window not hit: the set_todos call was never held")
	}
	return done
}

// sccwStopWhileHeld sends the Stop while the call is held, waits until it is
// accepted and has returned, then lets the call go and waits for the turn.
func sccwStopWhileHeld(t *testing.T, env *sccEnv, gate *sccwGate, sid string, req StopRequest, done <-chan error) {
	t.Helper()
	type outcome struct {
		res StopResult
		err error
	}
	stopDone := make(chan outcome, 1)
	go func() {
		res, err := env.al.StopSession(context.Background(), req)
		stopDone <- outcome{res: res, err: err}
	}()
	sccWaitTurnCancelClaimed(t, env.al, sid, 10*time.Second)

	var out outcome
	select {
	case out = <-stopDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the Stop must return without waiting for the checklist call that has not started")
	}
	require.NoError(t, out.err, "the Stop must be accepted")
	require.NoError(t, out.res.RootErr)
	require.True(t, out.res.rootStopAccepted(sid), "the Stop must be accepted for the requested chat")
	require.True(t, out.res.Fired, "SETUP: window not hit: the Stop found no live turn")

	gate.release()
	sccwRequireStoppedTurnEnd(t, sccWaitTurnDone(t, done, "the stopped turn to finish"))
	sccWaitNoActiveTurn(t, env.al, sid)
}

func sccwRequireStoppedTurnEnd(t *testing.T, err error) {
	t.Helper()
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrTurnCanceled) {
		require.FailNowf(t, "unexpected turn outcome after the Stop", "the stopped turn ended with %v", err)
	}
}

// sccwRequireNoOpenCard requires that no agent has an open checklist card in
// the chat. It allows a short time for a close that follows the turn's end.
func sccwRequireNoOpenCard(t *testing.T, env *sccEnv, sid, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var open []task.Task
		for _, card := range sccScratchpadCardsByOrigin(t, env.al, sid) {
			if !task.IsTerminal(card.Status) {
				open = append(open, card)
			}
		}
		if len(open) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the chat must have no open checklist card, got: %+v", what, open)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sccwRequireNextRequestWithoutNote(t *testing.T, env *sccEnv, model *sccwModel, sid, goal, what string) {
	t.Helper()
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid), "%s: no checklist note may remain", what)
	resp, req := sccSendExpectOneModelRequest(t, env.al, model.prov, sid, "what is next", what)
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goal, what)
}

// sccwRequireOneOpenCard requires exactly one open card in the chat, with the
// goal and the one item in progress.
func sccwRequireOneOpenCard(t *testing.T, env *sccEnv, sid, goal, item string) task.Task {
	t.Helper()
	open := sccOpenScratchpadCards(t, env.al, testDefaultAgentID, sid)
	require.Len(t, open, 1, "the chat must have exactly one open checklist card")
	require.Equal(t, goal, open[0].Title)
	require.Equal(t, []task.Todo{{
		Text:       item,
		Status:     task.TodoInProgress,
		ActiveForm: "Working on " + item,
	}}, open[0].Todos)
	return open[0]
}

// sccwNewTurnWritesChecklist runs one new turn in which the model calls
// set_todos.
func sccwNewTurnWritesChecklist(t *testing.T, env *sccEnv, model *sccwModel, sid, goal, item string) {
	t.Helper()
	model.askForChecklist(t, goal, item)
	before := model.prov.callCount()
	_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "make a new list"))
	require.NoError(t, err, "a new turn after the Stop must work")
	require.Greater(t, model.prov.callCount(), before, "SETUP: the new turn must reach the model")
}

// A Stop accepted after the model's answer and before set_todos starts leaves
// no open card in the chat and no note for the next request.
func TestStopClearChecklist_Window_StopBeforeSetTodosStartsLeavesNoOpenCard(t *testing.T) {
	const (
		goal        = "scc window stop goal 9a1a"
		item        = "scc window stop step 9a1b"
		controlGoal = "scc window stop control goal 9a1c"
		controlItem = "scc window stop control step 9a1d"
	)
	env, model, gate := sccwNewEnv(t)
	sid := env.newChatSession()
	model.askForChecklist(t, goal, item)

	done := sccwStartHeldTurn(t, env, gate, sid)
	require.Empty(t, sccScratchpadCardsByOrigin(t, env.al, sid),
		"SETUP: window not hit: a checklist card exists before the Stop was sent")
	sccwStopWhileHeld(t, env, gate, sid, sccHumanStop(sid, false), done)

	sccwRequireNoOpenCard(t, env, sid, "after a Stop accepted before set_todos started")
	sccwRequireNextRequestWithoutNote(t, env, model, sid, goal, "next request after the Stop")

	// Control: the same loop and chat do write a card when the model asks.
	sccwNewTurnWritesChecklist(t, env, model, sid, controlGoal, controlItem)
	sccwRequireOneOpenCard(t, env, sid, controlGoal, controlItem)
}

// With an open card of the same goal, the Stop closes it, and the late call
// neither reopens it, changes its items, nor opens another card.
func TestStopClearChecklist_Window_StopClosesExistingCardAndLateCallDoesNotReopen(t *testing.T) {
	const (
		goal    = "scc window existing goal 9b1a"
		oldItem = "scc window existing old step 9b1b"
		newItem = "scc window existing late step 9b1c"
	)
	env, model, gate := sccwNewEnv(t)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, oldItem)
	model.askForChecklist(t, goal, newItem)

	done := sccwStartHeldTurn(t, env, gate, sid)
	sccRequireCardUnchanged(t, env.al, *card, "SETUP: window not hit: the card changed before the Stop was sent")
	sccwStopWhileHeld(t, env, gate, sid, sccHumanStop(sid, false), done)

	sccwRequireNoOpenCard(t, env, sid, "after a Stop with an existing checklist")
	sccRequireDoneCard(t, env.al, card.ID, testDefaultAgentID, sid, goal)
	got, err := env.al.taskStore.Get(card.ID)
	require.NoError(t, err)
	require.Equal(t, card.Todos, got.Todos, "the late call must not change the stopped card's items")
	sccwRequireNextRequestWithoutNote(t, env, model, sid, goal, "next request after the Stop")
}

// The same window with /clear typed while the turn runs.
func TestStopClearChecklist_Window_ClearBeforeSetTodosStartsLeavesNoOpenCard(t *testing.T) {
	const (
		goal        = "scc window clear goal 9c1a"
		item        = "scc window clear step 9c1b"
		controlGoal = "scc window clear control goal 9c1c"
		controlItem = "scc window clear control step 9c1d"
	)
	env, model, gate := sccwNewEnv(t)
	sid := env.newChatSession()
	model.askForChecklist(t, goal, item)

	w := newSessionWorker("agent:"+testDefaultAgentID+":session:"+sid, env.al, func() {})
	go w.runLoop()
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-env.al.bus.OutboundChan():
			case <-stopDrain:
				return
			}
		}
	}()
	t.Cleanup(func() {
		gate.release()
		w.cancel()
		select {
		case <-w.done:
		case <-time.After(10 * time.Second):
		}
		close(stopDrain)
		select {
		case <-drainDone:
		case <-time.After(10 * time.Second):
		}
	})

	require.True(t, w.enqueue(sccHumanMessage(sid, "start the work")))
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("SETUP: window not hit: the set_todos call was never held")
	}
	require.Empty(t, sccScratchpadCardsByOrigin(t, env.al, sid),
		"SETUP: window not hit: a checklist card exists before /clear was sent")

	require.NoError(t, env.al.GetSessionStore().AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:      "sccw-clear-row-1",
		Role:    "user",
		Content: "/clear",
		AgentID: testDefaultAgentID,
	}))
	clearMsg := sccHumanMessage(sid, "/clear")
	clearMsg.TranscriptEntryID = "sccw-clear-row-1"
	require.True(t, w.enqueue(clearMsg))
	sccWaitTurnCancelClaimed(t, env.al, sid, 10*time.Second)
	require.Zero(t, sccClearMarkerCount(t, env.al, sid), "SETUP: window not hit: /clear finished while the turn was held")
	gate.release()

	waitUntilClear(t, "the /clear marker and the worker to settle", 15*time.Second, func() bool {
		return sccClearMarkerCount(t, env.al, sid) == 1 && !w.inTurn.Load()
	})
	sccwRequireNoOpenCard(t, env, sid, "after a /clear accepted before set_todos started")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

	before := model.prov.callCount()
	require.True(t, w.enqueue(sccHumanMessage(sid, "after clear")))
	waitUntilClear(t, "the message after /clear to reach the model", 15*time.Second, func() bool {
		return model.prov.callCount() > before && !w.inTurn.Load()
	})
	require.Equal(t, before+1, model.prov.callCount(), "the next message must make one model request")
	sccRequireNoteAbsent(t, model.prov.requestNumber(t, before+1), goal, "next request after /clear")

	// Control: the same worker and chat do write a card when the model asks.
	model.askForChecklist(t, controlGoal, controlItem)
	require.True(t, w.enqueue(sccHumanMessage(sid, "make a new list")))
	waitUntilClear(t, "the control checklist turn", 15*time.Second, func() bool {
		return len(sccOpenScratchpadCards(t, env.al, testDefaultAgentID, sid)) == 1 && !w.inTurn.Load()
	})
	sccwRequireOneOpenCard(t, env, sid, controlGoal, controlItem)
}

// After the stopped turn, a new turn's set_todos with the same goal opens a new
// card with its own items, and the model is shown it again.
func TestStopClearChecklist_Window_NewTurnSameGoalOpensNewCard(t *testing.T) {
	const (
		goal     = "scc window next goal 9d1a"
		lateItem = "scc window next late step 9d1b"
		newItem  = "scc window next new step 9d1c"
	)
	env, model, gate := sccwNewEnv(t)
	sid := env.newChatSession()
	model.askForChecklist(t, goal, lateItem)

	done := sccwStartHeldTurn(t, env, gate, sid)
	require.Empty(t, sccScratchpadCardsByOrigin(t, env.al, sid),
		"SETUP: window not hit: a checklist card exists before the Stop was sent")
	sccwStopWhileHeld(t, env, gate, sid, sccHumanStop(sid, false), done)

	stoppedCards := make(map[string]bool)
	for _, card := range sccScratchpadCardsByOrigin(t, env.al, sid) {
		stoppedCards[card.ID] = true
	}

	sccwNewTurnWritesChecklist(t, env, model, sid, goal, newItem)
	card := sccwRequireOneOpenCard(t, env, sid, goal, newItem)
	require.False(t, stoppedCards[card.ID], "the new turn must open a new card, not reuse the stopped turn's card")

	resp, req := sccSendExpectOneModelRequest(t, env.al, model.prov, sid, "carry on", "message after the new checklist")
	require.Equal(t, "scc ok", resp)
	sccRequireNotePresent(t, req, goal, newItem, "message after the new checklist")
}

// A Stop by an agent in the same window does not close the checklist. The
// stopped turn may refuse the update that had not started, so an existing card
// keeps exactly its old items or takes exactly the late ones. With no card yet,
// a new turn writes its checklist as usual.
func TestStopClearChecklist_Window_AgentStopLeavesChecklistOpen(t *testing.T) {
	const (
		goal     = "scc window agent goal 9e1a"
		oldItem  = "scc window agent old step 9e1b"
		lateItem = "scc window agent late step 9e1c"
		nextGoal = "scc window agent next goal 9e1d"
		nextItem = "scc window agent next step 9e1e"
	)
	agentStop := func(sid string) StopRequest {
		return StopRequest{
			SessionID: sid,
			By:        steer.Principal{Kind: steer.PrincipalKindAgent, ID: "mia"},
			Channel:   "agent",
		}
	}

	t.Run("existing_card", func(t *testing.T) {
		env, model, gate := sccwNewEnv(t)
		sid := env.newChatSession()
		seeded := env.seedScratchpadCard(testDefaultAgentID, sid, goal, oldItem)
		model.askForChecklist(t, goal, lateItem)

		done := sccwStartHeldTurn(t, env, gate, sid)
		sccRequireCardUnchanged(t, env.al, *seeded, "SETUP: window not hit: the card changed before the Stop was sent")
		sccwStopWhileHeld(t, env, gate, sid, agentStop(sid), done)

		open := sccOpenScratchpadCards(t, env.al, testDefaultAgentID, sid)
		require.Len(t, open, 1, "a Stop by an agent must not close the checklist")
		require.Equal(t, seeded.ID, open[0].ID, "the same card must stay the open one")
		require.Equal(t, goal, open[0].Title)
		late := []task.Todo{{Text: lateItem, Status: task.TodoInProgress, ActiveForm: "Working on " + lateItem}}
		require.Contains(t, [][]task.Todo{seeded.Todos, late}, open[0].Todos,
			"the items must be exactly the old ones or exactly the late ones")

		resp, req := sccSendExpectOneModelRequest(t, env.al, model.prov, sid, "carry on", "next message after an agent Stop")
		require.Equal(t, "scc ok", resp)
		sccRequireNotePresent(t, req, goal, open[0].Todos[0].Text, "next message after an agent Stop")
	})

	t.Run("no_card_yet", func(t *testing.T) {
		env, model, gate := sccwNewEnv(t)
		sid := env.newChatSession()
		model.askForChecklist(t, goal, lateItem)

		done := sccwStartHeldTurn(t, env, gate, sid)
		require.Empty(t, sccScratchpadCardsByOrigin(t, env.al, sid),
			"SETUP: window not hit: a checklist card exists before the Stop was sent")
		sccwStopWhileHeld(t, env, gate, sid, agentStop(sid), done)

		sccwNewTurnWritesChecklist(t, env, model, sid, nextGoal, nextItem)
		sccwRequireOneOpenCard(t, env, sid, nextGoal, nextItem)

		resp, req := sccSendExpectOneModelRequest(t, env.al, model.prov, sid, "carry on", "message after the new checklist")
		require.Equal(t, "scc ok", resp)
		sccRequireNotePresent(t, req, nextGoal, nextItem, "message after the new checklist")
	})
}
