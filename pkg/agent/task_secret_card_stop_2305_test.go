// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Order-legacy-23 items 6 and 9 (secret card of a task): join-all order-5.md
// step 1 builds the same rule for a task's request_secret card as for its
// sign-in card (report-5.md "For the test author"):
//
//   - first Stop in the main chat keeps the card pending and the task's turn
//     alone, and the card can still be answered;
//   - a submitted card's waiting continuation is not vetoed;
//   - Stop all in the main chat ends both card and turn;
//   - Stop on the task ends both;
//   - a helper of the chat itself (no task) still ends on the first Stop;
//   - a chain of parents that cannot be read still ends the card, with a
//     warning;
//   - a continued Stop (req.Continue) counts as not a first Stop: the card
//     ends.
//
// Expected RED on 825045b508ca for the answer row: the first Stop stamps the
// main chat's lifecycle record stopped, so Registry.Submit refuses the kept
// card with "root session is stopped or unavailable" (submitSecret names the
// finding; the row is not adapted).

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const taskCard2305SecretValue = "FAKE-2305-TASK-CARD-SECRET"

func (w *taskCard2305World) raiseRootSecretCard(t *testing.T, ownerSession string) secretrequest.Record {
	t.Helper()
	rec, err := w.al.SecretRequests().Create(context.Background(), ownerSession, "omnipus", w.root, "",
		secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "raising the task's secret card in the main chat")
	require.Equal(t, "pending", rec.Card.State)
	return rec
}

// submitSecret enters the fake secret on the card, as the person's answer
// does through Registry.Submit. A refusal is the named finding: the first
// Stop marked the main chat stopped, so Submit refuses (and ends) a card that
// belongs to the task's run.
func (w *taskCard2305World) submitSecret(t *testing.T, cardID string) {
	t.Helper()
	values := map[string]string{"api_key": taskCard2305SecretValue}
	submitted, err := w.al.SecretRequests().Submit(cardID, w.owner, gen.SecretSubmitRequest{Values: &values})
	if err != nil {
		state, reason := "unknown", ""
		if got, gerr := w.al.SecretRequests().Get(cardID, w.owner); gerr == nil {
			state, reason = got.Card.State, got.ReasonCode
		}
		mainState := "no lifecycle record"
		if lrec, lerr := w.al.GetSessionLifecycleStore().Load(w.root); lerr == nil {
			mainState = fmt.Sprintf("%v (stopped=%v)", lrec.State, lrec.Stopped())
		}
		t.Fatalf("FINDING (order-legacy-23 #6; join-all order-5 step 1): the first Stop in the main chat kept the task's request_secret card pending, but answering it is refused: %v; card state %q reason %q; the main chat's lifecycle record is %s — the first Stop stamped the main chat stopped, so Submit's root-session check refuses (and ends) the task's run card as \"root session is stopped or unavailable\". The rule requires that the card can still be answered after the first Stop.",
			err, state, reason, mainState)
	}
	require.Equal(t, "submitted", submitted.Card.State, "the answer to the kept secret card must be accepted")
}

func (w *taskCard2305World) takeWake(t *testing.T, cardID string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case msg := <-w.bus.InboundChan():
			if msg.Metadata[secretResumeMetadataKey] == cardID {
				return
			}
		case <-deadline:
			t.Fatalf("answering the secret card %s did not publish its continuation", cardID)
		}
	}
}

// Row 1 (order-legacy-23 item 6): pending request_secret card of a task's run
// in the main chat, first Stop there: card stays pending, run's turn stays
// alive, and the card can still be answered.
//
// Fault that must turn it red: a first Stop that ends the task's card through
// the registry's Stop (instead of StopLeaving with the run left out), or a
// stopSecretCards call with firstStop true where the run counts as the stopped
// chat's own; the pending-state assertion fails first.
func TestTaskSecretCard2305_FirstStopInMainKeepsCardAndItCanBeAnswered(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)

	res := w.stopMain(t, false)
	require.NotContains(t, res.Report.Reached, sid, "a first Stop in the main chat must not reach the task's run")
	got, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "pending", got.Card.State, "the first Stop in the main chat keeps the task's secret card pending")
	require.False(t, w.stopped(t, sid), "the task's run is not stopped by a first Stop in the main chat")
	ts := w.al.getActiveTurnState(sid)
	require.NotNil(t, ts, "the task's turn must stay registered after the first Stop")
	require.True(t, ts.IsAlive(), "the task's turn must stay alive after the first Stop")
	require.False(t, ts.cancelFired.Load(), "the first Stop must not cancel the task's turn")
	require.Equal(t, 1, w.provider.callCount(sid), "the first Stop must not ask the model again")

	w.submitSecret(t, rec.Card.RequestId)
	require.Equal(t, "submitted", w.cardState(t, rec.Card.RequestId), "the kept card must accept the answer")
}

// Row 2 (order-legacy-23 item 6): the same card already submitted, its
// continuation waiting: the first Stop does not veto the continuation.
//
// Fault that must turn it red: StopLeaving without the first-Stop leave list
// sets ResumeStopped=true on the submitted card of the task's run.
func TestTaskSecretCard2305_FirstStopInMainDoesNotVetoSubmittedContinuation(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)
	w.submitSecret(t, rec.Card.RequestId)
	w.takeWake(t, rec.Card.RequestId) // the continuation waits before the Stop

	w.stopMain(t, false)
	got, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", got.Card.State)
	require.False(t, got.ResumeStopped, "the first Stop must not veto the submitted card's waiting continuation")
	require.False(t, w.stopped(t, sid), "the task's run is not stopped by a first Stop in the main chat")
}

// Row 3 (order-legacy-23 item 6): Stop all in the main chat ends both the
// task's secret card and its turn.
//
// Fault that must turn it red: a firstStop mark surviving on the context of
// Stop all (or StopLeaving called with the leave list for Stop all) leaves the
// card pending; a Stop all that does not reach the task's run leaves its turn
// alive.
func TestTaskSecretCard2305_StopAllInMainEndsCardAndTurn(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)

	w.stopMain(t, true)
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"Stop all in the main chat must end the task's secret card")
	require.True(t, w.stopped(t, sid), "Stop all must stop the task's run")
	require.Eventually(t, func() bool { return w.al.getActiveTurnState(sid) == nil },
		15*time.Second, 25*time.Millisecond, "Stop all must end the task's turn")
}

// Row 4 (order-legacy-23 item 6): Stop on the task ends both its secret card
// and its turn.
//
// Fault that must turn it red: leaving the stopped session's own card out of
// StopLeaving (or a Stop on the task that does not reach the run's card)
// leaves the card pending; not reaching the turn leaves it alive.
func TestTaskSecretCard2305_StopOnTaskEndsCardAndTurn(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)

	w.stopTask(t, sid)
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"Stop on the task must end its secret card")
	require.True(t, w.stopped(t, sid), "Stop on the task must stop the task's run")
	require.Eventually(t, func() bool { return w.al.getActiveTurnState(sid) == nil },
		15*time.Second, 25*time.Millisecond, "Stop on the task must end its turn")
}

// Row 5 (order-legacy-23 item 6; order-5 step 1): a helper of the chat itself
// (no task) still ends on the first Stop in that chat.
//
// Fault that must turn it red: inOtherTaskRun returning true for a helper with
// no task run leaves the helper's card pending after the first Stop.
func TestTaskSecretCard2305_HelperOfChatWithoutTaskEndsOnFirstStop(t *testing.T) {
	w := newTaskCard2305World(t)
	child := w.launchHelper(t, w.root, "chat-secret-helper")
	rec := w.raiseRootSecretCard(t, child.SessionID)

	w.stopMain(t, false)
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"a helper of the chat itself (no task) ends as before on a first Stop")
}

// Row 6 (order-legacy-23 item 6; order-5 step 1): a chain of parents that
// cannot be read still ends the card as before, with a warning.
//
// Fault that must turn it red: treating an inOtherTaskRun read error as
// "another task's run" leaves the card pending instead of ending it.
func TestTaskSecretCard2305_UnreadableChainEndsCardOnFirstStop(t *testing.T) {
	w := newTaskCard2305World(t)
	taskSid := w.startTask(t)
	child := w.launchHelper(t, taskSid, "task-run-helper")
	rec := w.raiseRootSecretCard(t, child.SessionID)
	empty := ""
	require.NoError(t, w.al.GetSessionStore().SetMeta(child.SessionID, session.MetaPatch{ParentSessionID: &empty}),
		"fixture: make the helper's chain unreadable (a helper without a parent chat)")

	w.stopMain(t, false)
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"a chain of parents that cannot be read ends the helper's secret card as before, with a warning")
}

// Item 9 (order-legacy-23): a continued Stop (req.Continue) counts as NOT a
// first Stop: the task's secret card ends.
//
// Fault that must turn it red: StopRequest.firstStop() ignoring req.Continue
// keeps the card pending by leaving the task's run alone on the continued
// Stop.
func TestTaskSecretCard2305_ContinuedStopEndsCard(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)

	w.continueStopMain(t)
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"a continued Stop is not a first Stop: the task's secret card ends")
}
