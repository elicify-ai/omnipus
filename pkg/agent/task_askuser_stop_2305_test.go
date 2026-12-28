// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Order-legacy-23 item 8: one row for the open question (report-5.md, "What a
// first Stop in a chat can still take away from a task's run", table no. 1):
//
// "a task's run waits on AskUserQuestion and its card stands in the agent's
// main chat. The first Stop there must leave it, and it can still be
// answered; Stop all and Stop on the task end it."
//
// The row is written from the order, not from the code. On 825045b508ca a
// task run is a steered child of the main session, so AskUserQuestion refuses
// it as delegated (CreatePending relays the question upward and emits no
// card); the test below does not adapt the row. It fails with a named FINDING
// at startAskUserTask, and the three rows under it run unchanged once a card
// exists.
//
// Faults that must turn each row red once the card exists:
//   - first Stop keeps it: CancelOnSessionStop matching the pending set by the
//     main chat's session (its standing chat) instead of the run's own session
//     or routing key cancels it on the first Stop;
//   - Stop all ends it: a Stop all that only cancels the main chat's own key
//     and never the run's key leaves the card pending;
//   - Stop on the task ends it: cancelling only by routing key, without the
//     transcript-session fallback, leaves the run's card pending.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	taskAskUserCallID = "call-askuser"
	taskAskUserJSON   = `{"questions":[{"header":"Scope","question":"Single or multiplayer?","recommended":"Single","options":[{"label":"Single"},{"label":"Multi"}]}]}`
)

func taskAskUserScript() []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall(taskAskUserCallID, tools.AskUserQuestionToolName, taskAskUserJSON)}},
		{Content: "I will carry on with what I know.", FinishReason: "stop"},
	}
}

// taskAskUserDeliverer2305 stands in for the gateway's upward deliverer: a
// delegated question is relayed to the parent as an ordinary message, never a
// card (production's SetSteerAudienceResolver wiring).
type taskAskUserDeliverer2305 struct {
	mu     sync.Mutex
	events []steer.UpwardEvent
}

func (d *taskAskUserDeliverer2305) Deliver(_ context.Context, event steer.UpwardEvent) (steer.Delivery, error) {
	d.mu.Lock()
	d.events = append(d.events, event)
	d.mu.Unlock()
	return steer.Delivery{MessageID: event.ChildSessionID + ":question", Outcome: steer.DeliveryWoke}, nil
}

func (d *taskAskUserDeliverer2305) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.events)
}

func (w *taskCard2305World) useAskUserRegistry(t *testing.T) (*askuser.Registry, *taskAskUserDeliverer2305) {
	t.Helper()
	deliverer := &taskAskUserDeliverer2305{}
	reg := askuser.NewRegistry(w.al.GetSessionStore(), &throughBusResumeDispatcher{msgBus: w.bus}, askuser.Options{})
	reg.SetSteerAudienceResolver(nil, nil, deliverer)
	w.al.SetAskUserRegistry(reg)
	t.Cleanup(reg.Quiesce)
	return reg, deliverer
}

// startAskUserTask starts a real task run whose first model call asks a
// question, and waits for its pending card in the registry. When no card
// exists (today's delegated refusal) it fails with the named FINDING.
func (w *taskCard2305World) startAskUserTask(
	t *testing.T, reg *askuser.Registry, deliverer *taskAskUserDeliverer2305,
) (string, *askuser.PendingSet) {
	t.Helper()
	sid := w.startTask(t)
	w.provider.setScript(sid, taskAskUserScript())
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if pending, ok := reg.PendingForSession(sid); ok {
			return sid, pending
		}
		if w.provider.callCount(sid) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	result := w.provider.resultForCall(sid, taskAskUserCallID)
	runState := "no lifecycle record"
	if rec, err := w.al.GetSessionLifecycleStore().Load(sid); err == nil {
		runState = string(rec.State)
	}
	t.Fatalf("FINDING (order-legacy-23 #8; report-5 step 1 table, open question no. 1): a task's run waiting on AskUserQuestion produced no pending card in the agent's main chat — %d model call(s) were made, the tool answered %q, relayed upward question(s): %d, the run's lifecycle state: %s. A task run is a steered child of the main session, so CreatePending relaying the question upward and emitting no card leaves the card out of the main chat; the order's row requires the first Stop there to leave the card, the card to be answerable, and Stop all / Stop on the task to end it. The row is not adapted.",
		w.provider.callCount(sid), result, deliverer.count(), runState)
	return sid, nil
}

func (w *taskCard2305World) takeAskResume(t *testing.T, sid, cardID string) bus.InboundMessage {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case msg := <-w.bus.InboundChan():
			if msg.SessionID == sid && strings.Contains(msg.Content, "card_id="+cardID) {
				return msg
			}
		case <-deadline:
			t.Fatalf("answering the card %s did not publish the resume message for session %s", cardID, sid)
			return bus.InboundMessage{}
		}
	}
}

// Row 1 (order-legacy-23 item 8): a task's run waits on AskUserQuestion and
// its card stands in the agent's main chat. The first Stop there must leave
// the card, and it must still be answerable.
func TestTaskAskUserCard2305_FirstStopInMainKeepsCardAndItCanBeAnswered(t *testing.T) {
	w := newTaskCard2305World(t)
	reg, deliverer := w.useAskUserRegistry(t)
	sid, pending := w.startAskUserTask(t, reg, deliverer)
	callsBefore := w.provider.callCount(sid)

	w.stopMain(t, false)
	kept, ok := reg.PendingForSession(sid)
	require.True(t, ok, "the first Stop in the main chat must leave the task's AskUserQuestion card pending")
	require.Equal(t, pending.CardID, kept.CardID)
	require.False(t, w.stopped(t, sid), "the task's run is not stopped by a first Stop in the main chat")

	err := reg.Submit(kept.CardID, sid, kept.Owner, []askuser.SubmittedAnswer{{Header: "Scope", Selected: []string{"Single"}}})
	require.NoError(t, err, "the question kept by the first Stop must still accept an answer")
	msg := w.takeAskResume(t, sid, kept.CardID)
	require.Contains(t, msg.Content, "Answers to your questions (card_id="+kept.CardID+")")
	require.Equal(t, callsBefore, w.provider.callCount(sid), "answering the parked question dispatches a resume, not a direct model call")
	_, ok = reg.PendingForSession(sid)
	require.False(t, ok, "the answered card is consumed")
}

// Row 2 (order-legacy-23 item 8): Stop all in the main chat ends the task's
// AskUserQuestion card.
func TestTaskAskUserCard2305_StopAllInMainEndsCard(t *testing.T) {
	w := newTaskCard2305World(t)
	reg, deliverer := w.useAskUserRegistry(t)
	sid, _ := w.startAskUserTask(t, reg, deliverer)

	w.stopMain(t, true)
	_, ok := reg.PendingForSession(sid)
	require.False(t, ok, "Stop all in the main chat must end the task's AskUserQuestion card")
}

// Row 3 (order-legacy-23 item 8): Stop on the task ends its AskUserQuestion
// card.
func TestTaskAskUserCard2305_StopOnTaskEndsCard(t *testing.T) {
	w := newTaskCard2305World(t)
	reg, deliverer := w.useAskUserRegistry(t)
	sid, _ := w.startAskUserTask(t, reg, deliverer)

	w.stopTask(t, sid)
	_, ok := reg.PendingForSession(sid)
	require.False(t, ok, "Stop on the task must end its AskUserQuestion card")
}
