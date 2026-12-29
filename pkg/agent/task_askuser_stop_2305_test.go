// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Order-legacy-24 addition 12:06Z (replaces item 4; ADR-053 D2): AskUserQuestion
// stays as it is in the release — a task's run asks the agent that gave it the
// work, and only the agent the person talks to asks the person.
//
// The three stop rows therefore test the release routing:
//   - the run's question arrives at the parent (the main chat) with its full
//     text and is not lost;
//   - no card of the run appears;
//   - the first Stop, Stop all and Stop on the task leave no question behind
//     that waits forever;
//   - first Stop still leaves the run's same turn alive; Stop all and Stop on
//     the task stop the run and end its turn.
//
// One more row: the parent CAN pass the question on — its own AskUserQuestion
// with that text gives the person a card the person can answer.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	taskAskUserCallID = "call-askuser"
	taskAskUserJSON   = `{"questions":[{"header":"Scope","question":"Single or multiplayer?","recommended":"Single","options":[{"label":"Single"},{"label":"Multi"}]}]}`

	// What the parent receives from relaySteeredQuestions for taskAskUserJSON.
	taskAskUserRelayedText = "Scope: Single or multiplayer? Options: Single; Multi"

	// The tool result a delegated run gets when its question was relayed
	// upward instead of becoming its own card (pkg/tools/ask_user_question.go).
	taskAskUserRelayedResult = "AskUserQuestion is owner-session-only: the validated question was relayed to this delegated session's parent; no human-facing card was emitted (EC-9)."
)

// taskAskUserScript returns only the tool call: after the relayed error result
// the run asks the model again (second call) and holds there, so its turn
// stays the same live turn until the Stop under test.
func taskAskUserScript() []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall(taskAskUserCallID, tools.AskUserQuestionToolName, taskAskUserJSON)}},
	}
}

func (w *taskCard2305World) useAskUserRegistry(t *testing.T) *askuser.Registry {
	t.Helper()
	// The relayed question wakes the main chat as an ordinary root, so the
	// main session's workspace/agent pair must be eligible for a wake.
	w.al.SetAddressDeps(&fakeAddressDeps{eligible: map[string]bool{
		testHarnessWorkspaceMembershipID + "/omnipus": true,
	}})
	reg := askuser.NewRegistry(w.al.GetSessionStore(), &throughBusResumeDispatcher{msgBus: w.bus}, askuser.Options{})
	// Production wiring (wireSteerCompletionDeps installed the real resolver
	// and upward deliverer): a delegated question reaches the parent as an
	// ordinary inbox message, never a card of the run.
	reg.SetSteerAudienceResolver(w.al.getSteerAudienceResolver(), w.al.getBoundaryObserver(), w.al.getUpwardDeliverer())
	w.al.SetAskUserRegistry(reg)
	t.Cleanup(reg.Quiesce)
	t.Cleanup(func() {
		for _, sid := range w.trackedSessionIDs() {
			reg.CancelOnSessionStop(sid)
		}
		for _, p := range reg.PendingAll() {
			reg.CancelOnSessionStop(p.TranscriptSessionID)
			_ = reg.CancelByUser(p.CardID, "")
		}
	})
	return reg
}

func (w *taskCard2305World) parentQuestion(t *testing.T, sid string) (text, correlationID string, ok bool) {
	t.Helper()
	entries, err := w.al.GetMessageInboxStore().Entries(w.root)
	if err != nil {
		t.Fatalf("read the parent's inbox: %v", err)
	}
	for _, entry := range entries {
		if entry.Kind != session.InboxEntryMessage || entry.Message == nil {
			continue
		}
		q, qerr := entry.Message.AsSessionMessageQuestion()
		if qerr == nil && q.SessionId == sid {
			return q.Text, q.CorrelationId, true
		}
	}
	return "", "", false
}

func (w *taskCard2305World) awaitParentQuestion(t *testing.T, sid string) (string, string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if text, corr, ok := w.parentQuestion(t, sid); ok {
			return text, corr
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the task run's AskUserQuestion (%s) did not arrive at the parent's inbox", sid)
	return "", ""
}

func (w *taskCard2305World) requireParentQuestion(t *testing.T, sid, wantText, wantCorr string) {
	t.Helper()
	text, corr, ok := w.parentQuestion(t, sid)
	require.True(t, ok, "the task run's question must not be lost: missing from the parent's inbox")
	require.Equal(t, wantText, text, "the parent must receive the task run's question with its full text")
	require.Equal(t, wantCorr, corr)
}

// startAskingTask starts a real task run whose first model call asks a
// question, and returns once the relayed question is at the parent, the run's
// tool result says it was relayed (no card), and the run carries on into its
// second model call on the same live turn.
func (w *taskCard2305World) startAskingTask(t *testing.T, reg *askuser.Registry) (sid, text, corr string) {
	t.Helper()
	sid = w.startTask(t)
	w.provider.setScript(sid, taskAskUserScript())
	text, corr = w.awaitParentQuestion(t, sid)
	require.Equal(t, taskAskUserRelayedText, text,
		"the task run's question must arrive at the parent with its full text")
	require.NotEmpty(t, corr, "the relayed question must carry its correlation id")
	require.Eventually(t, func() bool { return w.provider.callCount(sid) >= 2 },
		15*time.Second, 20*time.Millisecond,
		"the task's run must carry on after the relay: its question is not left waiting for an answer")
	require.Equal(t, taskAskUserRelayedResult, w.provider.resultForCall(sid, taskAskUserCallID),
		"the task's run must be told its question was relayed to the parent, not given a card of its own")
	_, hasCard := reg.PendingForSession(sid)
	require.False(t, hasCard, "no card of the task's run may appear")
	require.Equal(t, 0, reg.PendingCount(), "no card of the task's run may appear")
	require.Eventually(t, func() bool {
		ts := w.turnStateFor(sid)
		return ts != nil && ts.IsAlive()
	}, 15*time.Second, 20*time.Millisecond, "the task's run must hold a live turn after carrying on")
	return sid, text, corr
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

// Row 1: first Stop in the main chat leaves the run and its same turn alone;
// the question stays at the parent and no card of the run waits behind.
func TestTaskAskUserQuestion2305_FirstStopInMainLeavesRelayedQuestionAtParentNotCard(t *testing.T) {
	w := newTaskCard2305World(t)
	reg := w.useAskUserRegistry(t)
	sid, text, corr := w.startAskingTask(t, reg)
	before := w.turnStateFor(sid)
	require.NotNil(t, before, "the task's turn must be registered before the first Stop")
	require.True(t, before.IsAlive(), "the task's turn must be alive before the first Stop")
	require.Equal(t, 2, w.provider.callCount(sid), "fixture: the run holds its second model call on the same turn")

	res := w.stopMain(t, false)
	require.NotContains(t, res.Report.Reached, sid, "a first Stop in the main chat must not reach the task's run")
	require.False(t, w.stopped(t, sid), "the task's run is not stopped by a first Stop in the main chat")
	after := w.turnStateFor(sid)
	require.NotNil(t, after, "the task's turn must stay registered after the first Stop")
	require.Same(t, before, after, "the task's turn after the first Stop must be the same turn as before")
	require.True(t, after.IsAlive(), "the task's turn must stay alive after the first Stop")
	require.False(t, after.cancelFired.Load(), "the first Stop must not cancel the task's turn")
	require.False(t, after.hardAbortRequested(), "the first Stop must not hard-abort the task's turn")
	require.Equal(t, 2, w.provider.callCount(sid), "the first Stop must not ask the model again")
	w.requireParentQuestion(t, sid, text, corr)
	require.Equal(t, 0, reg.PendingCount(), "the first Stop must leave no question card waiting")
	_, hasCard := reg.PendingForSession(w.root)
	require.False(t, hasCard, "the parent holds the question as a message, not a card")
}

// Row 2: Stop all in the main chat stops the run and its turn, keeps the
// relayed question at the parent, and leaves no question card waiting.
func TestTaskAskUserQuestion2305_StopAllInMainStopsRunAndLeavesNoWaitingQuestion(t *testing.T) {
	w := newTaskCard2305World(t)
	reg := w.useAskUserRegistry(t)
	sid, text, corr := w.startAskingTask(t, reg)
	before := w.turnStateFor(sid)
	require.NotNil(t, before, "the task's turn must be registered before Stop all")
	require.True(t, before.IsAlive(), "the task's turn must be alive before Stop all")

	w.stopMain(t, true)
	require.True(t, w.stopped(t, sid), "Stop all in the main chat must stop the task's run")
	require.Eventually(t, func() bool { return w.turnStateFor(sid) == nil },
		15*time.Second, 25*time.Millisecond, "Stop all must end the task's turn")
	w.requireParentQuestion(t, sid, text, corr)
	require.Equal(t, 0, reg.PendingCount(), "Stop all must leave no question card waiting")
	_, hasCard := reg.PendingForSession(sid)
	require.False(t, hasCard, "no card of the task's run may appear")
	_, hasCard = reg.PendingForSession(w.root)
	require.False(t, hasCard, "the parent holds the question as a message, not a card")
}

// Row 3: Stop on the task stops the run and its turn, keeps the relayed
// question at the parent, and leaves no question card waiting.
func TestTaskAskUserQuestion2305_StopOnTaskStopsRunAndLeavesNoWaitingQuestion(t *testing.T) {
	w := newTaskCard2305World(t)
	reg := w.useAskUserRegistry(t)
	sid, text, corr := w.startAskingTask(t, reg)
	before := w.turnStateFor(sid)
	require.NotNil(t, before, "the task's turn must be registered before Stop on the task")
	require.True(t, before.IsAlive(), "the task's turn must be alive before Stop on the task")

	w.stopTask(t, sid)
	require.True(t, w.stopped(t, sid), "Stop on the task must stop the task's run")
	require.Eventually(t, func() bool { return w.turnStateFor(sid) == nil },
		15*time.Second, 25*time.Millisecond, "Stop on the task must end the task's turn")
	w.requireParentQuestion(t, sid, text, corr)
	require.Equal(t, 0, reg.PendingCount(), "Stop on the task must leave no question card waiting")
	_, hasCard := reg.PendingForSession(sid)
	require.False(t, hasCard, "no card of the task's run may appear")
	_, hasCard = reg.PendingForSession(w.root)
	require.False(t, hasCard, "the parent holds the question as a message, not a card")
}

// Row 4: the parent CAN pass the question on — after receiving the run's
// relayed question, its own AskUserQuestion with that text gives the person a
// card the person can answer.
func TestTaskAskUserQuestion2305_ParentPassesQuestionOnGivesAnswerableCard(t *testing.T) {
	w := newTaskCard2305World(t)
	reg := w.useAskUserRegistry(t)
	runSid, text, _ := w.startAskingTask(t, reg)
	require.Equal(t, taskAskUserRelayedText, text, "the parent received the run's question")

	w.provider.setScript(w.root, taskAskUserScript())
	_, _, err := w.al.processMessage(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: "chat", SessionID: w.root,
		Content: "Ask me what the task asked.", GatewayUserID: w.owner, OperatorPrompt: true,
		Metadata: map[string]string{"agent_id": "omnipus"},
	})
	require.NoError(t, err, "the parent's own AskUserQuestion turn must park on a card")
	var card *askuser.PendingSet
	require.Eventually(t, func() bool {
		p, ok := reg.PendingForSession(w.root)
		if ok {
			card = p
		}
		return ok
	}, 15*time.Second, 20*time.Millisecond, "the parent's own AskUserQuestion must give the person a card")
	require.Len(t, card.Questions, 1)
	require.Equal(t, "Scope", card.Questions[0].Header)
	require.Equal(t, "Single or multiplayer?", card.Questions[0].Question)
	require.Len(t, card.Questions[0].Options, 2)
	require.Equal(t, "Single", card.Questions[0].Options[0].Label)
	require.Equal(t, "Multi", card.Questions[0].Options[1].Label)
	_, runHasCard := reg.PendingForSession(runSid)
	require.False(t, runHasCard, "the task's run still has no card of its own")
	require.Equal(t, 1, reg.PendingCount(), "only the parent's card exists")

	require.NoError(t, reg.Submit(card.CardID, w.root, card.Owner,
		[]askuser.SubmittedAnswer{{Header: "Scope", Selected: []string{"Single"}}}),
		"the person must be able to answer the parent's card")
	msg := w.takeAskResume(t, w.root, card.CardID)
	require.Contains(t, msg.Content, "Answers to your questions (card_id="+card.CardID+")")
	_, stillPending := reg.PendingForSession(w.root)
	require.False(t, stillPending, "the answered parent card is consumed")
	require.Equal(t, 0, reg.PendingCount())
}
