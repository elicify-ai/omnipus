// New test file: /clear ends this chat's checklist when it really cleared;
// a refused or failed /clear closes nothing.

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// An idle /clear that succeeds closes every open card of this agent in this
// chat, by id; decoys stay exactly as they were, and the next model request is
// a new one without the old checklist note.
func TestStopClearChecklist_ClearIdleClosesChecklist(t *testing.T) {
	const (
		goalA      = "scc clear goal 6c1a"
		itemA      = "scc clear step 6c1b"
		goalB      = "scc clear second goal 6c1c"
		itemB      = "scc clear second step 6c1d"
		otherGoal  = "scc clear other chat goal 6c1e"
		otherItem  = "scc clear other chat step 6c1f"
		legacyGoal = "scc clear legacy goal 6c2a"
		legacyItem = "scc clear legacy step 6c2b"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	otherSID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	otherCard := env.seedScratchpadCard(testDefaultAgentID, otherSID, otherGoal, otherItem)
	realCard := &task.Task{
		Title:           "scc clear real task 6c3a",
		Prompt:          "durable task work",
		Action:          task.ActionLLM,
		AgentID:         testDefaultAgentID,
		CreatedBy:       testDefaultAgentID,
		WorkspaceID:     "default",
		Status:          task.StatusInProgress,
		Priority:        3,
		OriginSessionID: sid,
		Todos: []task.Todo{{
			Text:       "scc clear real step 6c3b",
			Status:     task.TodoInProgress,
			ActiveForm: "Working on clear real step",
		}},
	}
	require.NoError(t, env.al.taskStore.Create(realCard))
	realBefore, err := env.al.taskStore.Get(realCard.ID)
	require.NoError(t, err)
	beforeReal := *realBefore
	legacyCard := env.seedLegacyScratchpadCard(testDefaultAgentID, legacyGoal, legacyItem)

	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)
	otherBefore := *otherCard
	otherNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, otherSID)
	require.NotEmpty(t, otherNoteBefore)
	legacyBefore := *legacyCard
	legacyNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, "")
	require.Contains(t, legacyNoteBefore, legacyGoal)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before /clear")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "turn before /clear")

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "idle /clear")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "Context cleared", "the /clear must succeed")
	require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid), "a successful /clear appends one clear marker")

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, testDefaultAgentID, sid, goalB)
	sccRequireCardUnchanged(t, env.al, otherBefore, "another chat's checklist card must stay exactly open")
	sccRequireCardUnchanged(t, env.al, beforeReal, "a real task card (Scratchpad false) must not be closed by /clear")
	sccRequireCardUnchanged(t, env.al, legacyBefore, "an empty-origin scratchpad card must be left alone by /clear")
	require.Equal(t, otherNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, otherSID),
		"another chat's note text must stay exactly unchanged")
	require.Equal(t, legacyNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, ""),
		"the empty-origin note text must stay exactly unchanged")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "after clear", "next message after /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireNoteAbsent(t, reqNext, goalA, "next message after /clear")
	sccRequireNoteAbsent(t, reqNext, goalB, "next message after /clear")
	sccRequireNoteAbsent(t, reqNext, legacyGoal, "next message after /clear")
}

// /clear typed while a turn runs stops the turn and clears; every open card in
// the chat is closed by id, decoys stay open, and the next model request is a
// new one without the old checklist note.
func TestStopClearChecklist_ClearWhileBusyClosesChecklist(t *testing.T) {
	const (
		goalA     = "scc busy clear goal 6d1a"
		itemA     = "scc busy clear step 6d1b"
		goalB     = "scc busy clear second goal 6d1c"
		itemB     = "scc busy clear second step 6d1d"
		otherGoal = "scc busy other goal 6d1e"
		otherItem = "scc busy other step 6d1f"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	otherSID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	otherCard := env.seedScratchpadCard(testDefaultAgentID, otherSID, otherGoal, otherItem)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)
	otherBefore := *otherCard
	otherNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, otherSID)
	require.NotEmpty(t, otherNoteBefore)

	w := newSessionWorker("agent:"+testDefaultAgentID+":session:"+sid, env.al, func() {})
	go w.runLoop()
	// Drain outbound messages so the worker's publishes never block. Cleanup
	// cancels and joins the worker BEFORE closing the drain, and waits for the
	// drain goroutine to exit.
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
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "running turn before /clear")
	require.Equal(t, 1, prov.callCount())

	require.NoError(t, env.al.GetSessionStore().AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:      "scc-clear-row-1",
		Role:    "user",
		Content: "/clear",
		AgentID: testDefaultAgentID,
	}))
	clearMsg := sccHumanMessage(sid, "/clear")
	clearMsg.TranscriptEntryID = "scc-clear-row-1"
	require.True(t, w.enqueue(clearMsg))

	waitUntilClear(t, "the /clear marker and the busy worker to settle", 15*time.Second, func() bool {
		return sccClearMarkerCount(t, env.al, sid) == 1 && !w.inTurn.Load()
	})
	require.Equal(t, 1, prov.callCount(), "the busy /clear must not issue a new model request before the next message")

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, testDefaultAgentID, sid, goalB)
	sccRequireCardUnchanged(t, env.al, otherBefore, "another chat's card must stay exactly open after busy /clear")
	require.Equal(t, otherNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, otherSID),
		"another chat's note text must stay exactly unchanged after busy /clear")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

	require.True(t, w.enqueue(sccHumanMessage(sid, "after clear")))
	waitUntilClear(t, "the message after busy /clear to reach the model", 15*time.Second, func() bool {
		return prov.callCount() >= 2 && !w.inTurn.Load()
	})
	require.Equal(t, 2, prov.callCount(), "the next message after busy /clear must issue exactly one new model request")
	reqNext := prov.requestNumber(t, 2)
	sccRequireNoteAbsent(t, reqNext, goalA, "next message after busy /clear")
	sccRequireNoteAbsent(t, reqNext, goalB, "next message after busy /clear")
}

// A /clear refused in a helper chat leaves every card and decoy exactly as it
// was, and the next message still carries the note.
func TestStopClearChecklist_RefusedClearInHelperLeavesChecklistOpen(t *testing.T) {
	const (
		goalA      = "scc helper clear goal 7e1a"
		itemA      = "scc helper clear step 7e1b"
		goalB      = "scc helper clear second goal 7e1c"
		itemB      = "scc helper clear second step 7e1d"
		otherGoal  = "scc helper other goal 7e2a"
		otherItem  = "scc helper other step 7e2b"
		legacyGoal = "scc helper legacy goal 7e3a"
		legacyItem = "scc helper legacy step 7e3b"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	parent := env.newChatSession()
	child := env.newChatSession()
	otherSID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, child, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, child, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	otherCard := env.seedScratchpadCard(testDefaultAgentID, otherSID, otherGoal, otherItem)
	realCard := &task.Task{
		Title:           "scc helper real task 7e4a",
		Prompt:          "durable task work",
		Action:          task.ActionLLM,
		AgentID:         testDefaultAgentID,
		CreatedBy:       testDefaultAgentID,
		WorkspaceID:     "default",
		Status:          task.StatusInProgress,
		Priority:        3,
		OriginSessionID: child,
		Todos: []task.Todo{{
			Text:       "scc helper real step 7e4b",
			Status:     task.TodoInProgress,
			ActiveForm: "Working on helper real step",
		}},
	}
	require.NoError(t, env.al.taskStore.Create(realCard))
	realBefore, err := env.al.taskStore.Get(realCard.ID)
	require.NoError(t, err)
	beforeReal := *realBefore
	legacyCard := env.seedLegacyScratchpadCard(testDefaultAgentID, legacyGoal, legacyItem)

	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, child)
	require.NotEmpty(t, noteBefore)
	otherBefore := *otherCard
	otherNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, otherSID)
	require.NotEmpty(t, otherNoteBefore)
	legacyBefore := *legacyCard
	legacyNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, "")
	require.Contains(t, legacyNoteBefore, legacyGoal)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, child, "hello", "helper turn before the refused /clear")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "helper turn before the refused /clear")
	require.NoError(t, env.al.GetSessionStore().SetMeta(child, session.MetaPatch{ParentSessionID: &parent}),
		"SETUP: mark the chat as a helper chat after its ordinary record exists")

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, child, "/clear", "refused helper /clear")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "nothing was cleared", "the helper chat /clear must refuse and say nothing was cleared")
	require.Contains(t, reply, "helper or task session")
	require.Zero(t, sccClearMarkerCount(t, env.al, child), "a refused /clear must not append a clear marker")

	sccRequireCardUnchanged(t, env.al, *cardA,
		"a refused /clear must leave the helper chat's first checklist card exactly open")
	sccRequireCardUnchanged(t, env.al, *cardB,
		"a refused /clear must leave the helper chat's second checklist card exactly open")
	sccRequireCardUnchanged(t, env.al, otherBefore, "another chat's card must stay exactly open after refused /clear")
	sccRequireCardUnchanged(t, env.al, beforeReal, "a real task card must stay exactly open after refused /clear")
	sccRequireCardUnchanged(t, env.al, legacyBefore, "an empty-origin card must stay exactly unchanged after refused /clear")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, child),
		"a refused /clear must leave the helper chat's note text exactly unchanged")
	require.Equal(t, otherNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, otherSID))
	require.Equal(t, legacyNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, ""))
	require.Equal(t, 1, prov.callCount(), "the refused /clear must not issue a model request")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, child, "carry on", "next message after refused /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after refused /clear")
}

// sccFailingCommitStore wraps the real session store and fails the window
// commit, so a /clear fails after classification and before the marker.
type sccFailingCommitStore struct {
	*session.UnifiedStore
	err error
}

func (s *sccFailingCommitStore) CommitWindow(
	context.Context,
	string,
	memory.WindowState,
	memory.WindowState,
) error {
	return s.err
}

// A /clear that fails closes nothing: every card and decoy stays exactly as it
// was, and the next message is a new request that still carries the note.
func TestStopClearChecklist_FailedClearLeavesChecklistOpen(t *testing.T) {
	const (
		goalA     = "scc failed clear goal 7f1a"
		itemA     = "scc failed clear step 7f1b"
		goalB     = "scc failed clear second goal 7f1c"
		itemB     = "scc failed clear second step 7f1d"
		otherGoal = "scc failed other goal 7f2a"
		otherItem = "scc failed other step 7f2b"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	otherSID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	otherCard := env.seedScratchpadCard(testDefaultAgentID, otherSID, otherGoal, otherItem)
	realCard := &task.Task{
		Title:           "scc failed real task 7f3a",
		Prompt:          "durable task work",
		Action:          task.ActionLLM,
		AgentID:         testDefaultAgentID,
		CreatedBy:       testDefaultAgentID,
		WorkspaceID:     "default",
		Status:          task.StatusInProgress,
		Priority:        3,
		OriginSessionID: sid,
		Todos: []task.Todo{{
			Text:       "scc failed real step 7f3b",
			Status:     task.TodoInProgress,
			ActiveForm: "Working on failed real step",
		}},
	}
	require.NoError(t, env.al.taskStore.Create(realCard))
	realBefore, err := env.al.taskStore.Get(realCard.ID)
	require.NoError(t, err)
	beforeReal := *realBefore

	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)
	otherBefore := *otherCard
	otherNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, otherSID)
	require.NotEmpty(t, otherNoteBefore)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before the failed /clear")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "turn before the failed /clear")

	inst, ok := env.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	orig := inst.Sessions
	inst.Sessions = &sccFailingCommitStore{
		UnifiedStore: env.al.GetSessionStore(),
		err:          errors.New("simulated clear failure"),
	}
	t.Cleanup(func() { inst.Sessions = orig })

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "failed /clear")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "simulated clear failure", "the failed /clear must be reported")
	require.Zero(t, sccClearMarkerCount(t, env.al, sid), "a failed /clear must not append a clear marker")

	inst.Sessions = orig
	sccRequireCardUnchanged(t, env.al, *cardA,
		"a failed /clear must leave the chat's first checklist card exactly open")
	sccRequireCardUnchanged(t, env.al, *cardB,
		"a failed /clear must leave the chat's second checklist card exactly open")
	sccRequireCardUnchanged(t, env.al, otherBefore, "another chat's card must stay exactly open after failed /clear")
	sccRequireCardUnchanged(t, env.al, beforeReal, "a real task card must stay exactly open after failed /clear")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"a failed /clear must leave the checklist note text exactly unchanged")
	require.Equal(t, otherNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, otherSID))
	require.Equal(t, 1, prov.callCount(), "the failed /clear must not issue a model request")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after failed /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after failed /clear")
}

// A group chat with a second registered participating agent: /clear closes
// every agent's open card there by id, and leaves another chat's card open.
func TestStopClearChecklist_GroupChatClearClosesEveryAgentsCard(t *testing.T) {
	const (
		goalA     = "scc group clear goal 7a1a"
		itemA     = "scc group clear step 7a1b"
		goalB     = "scc group clear second goal 7a1c"
		itemB     = "scc group clear second step 7a1d"
		otherGoal = "scc group clear other goal 7a1e"
		otherItem = "scc group clear other step 7a1f"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	env.setGroupParticipants(sid, testDefaultAgentID, sccSecondAgentID)
	otherSID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedScratchpadCard(sccSecondAgentID, sid, goalB, itemB)
	otherCard := env.seedScratchpadCard(testDefaultAgentID, otherSID, otherGoal, otherItem)
	noteA := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	noteB := env.al.buildScratchpadNote(sccSecondAgentID, sid)
	require.Contains(t, noteA, goalA)
	require.Contains(t, noteB, goalB)
	otherBefore := *otherCard
	otherNote := env.al.buildScratchpadNote(testDefaultAgentID, otherSID)
	require.NotEmpty(t, otherNote)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello group", "group turn before /clear")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteA, "group turn before /clear")

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "group /clear")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "Context cleared")
	require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid))

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, sccSecondAgentID, sid, goalB)
	sccRequireCardUnchanged(t, env.al, otherBefore, "another chat's card must stay exactly open after group /clear")
	require.Equal(t, otherNote, env.al.buildScratchpadNote(testDefaultAgentID, otherSID),
		"another chat's note text must stay exactly unchanged after group /clear")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the primary agent's next group request must not carry the old checklist note")
	require.Empty(t, env.al.buildScratchpadNote(sccSecondAgentID, sid),
		"the second agent's next group request must not carry the old checklist note")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "after group clear", "next group message after /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestOmitsExactNote(t, reqNext, noteA, "next group message after /clear")
	sccRequireNoteAbsent(t, reqNext, goalA, "next group message after /clear")
	sccRequireNoteAbsent(t, reqNext, goalB, "next group message after /clear")
}

// Every item of the checklist is already completed, then a successful idle
// /clear runs: the card is closed in the store and the note built for the next
// turn of the same chat holds nothing of the old list.
func TestStopClearChecklist_AllCompletedClearIdleClosesChecklist(t *testing.T) {
	const (
		goal  = "scc all-done clear goal 8a1a"
		item1 = "scc all-done clear step 8a1b"
		item2 = "scc all-done clear step 8a1c"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedAllDoneScratchpadCard(testDefaultAgentID, sid, goal, item1, item2)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteBefore, goal)
	require.Contains(t, noteBefore, item1)
	require.Contains(t, noteBefore, item2)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "continue the task", "turn before all-done idle /clear")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "turn before all-done idle /clear")

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "all-done idle /clear")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "Context cleared", "the /clear must succeed")
	require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid), "a successful /clear appends one clear marker")

	sccWaitCardStatus(t, env.al, card.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, card.ID, testDefaultAgentID, sid, goal)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the note built for the next turn of this chat must hold nothing of the old completed checklist")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "new task", "next message after all-done idle /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestOmitsExactNote(t, reqNext, noteBefore, "next message after all-done idle /clear")
	sccRequireNoteAbsent(t, reqNext, goal, "next message after all-done idle /clear")
	sccRequireNoteAbsent(t, reqNext, item1, "next message after all-done idle /clear")
	sccRequireNoteAbsent(t, reqNext, item2, "next message after all-done idle /clear")
	sccRequireCardUnchanged(t, env.al, func() task.Task {
		tk, err := env.al.taskStore.Get(card.ID)
		require.NoError(t, err)
		return *tk
	}(), "the old all-done card must stay closed after the next turn")
}

// Every item already completed, then /clear typed while a turn is running:
// the card is closed and the next model request holds nothing of the old list.
func TestStopClearChecklist_AllCompletedClearWhileBusyClosesChecklist(t *testing.T) {
	const (
		goal  = "scc all-done busy clear goal 8b1a"
		item1 = "scc all-done busy clear step 8b1b"
		item2 = "scc all-done busy clear step 8b1c"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedAllDoneScratchpadCard(testDefaultAgentID, sid, goal, item1, item2)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteBefore, goal)
	require.Contains(t, noteBefore, item1)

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
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "running turn before all-done busy /clear")
	require.Equal(t, 1, prov.callCount())

	require.NoError(t, env.al.GetSessionStore().AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:      "scc-all-done-clear-row-1",
		Role:    "user",
		Content: "/clear",
		AgentID: testDefaultAgentID,
	}))
	clearMsg := sccHumanMessage(sid, "/clear")
	clearMsg.TranscriptEntryID = "scc-all-done-clear-row-1"
	require.True(t, w.enqueue(clearMsg))

	waitUntilClear(t, "the all-done /clear marker and the busy worker to settle", 15*time.Second, func() bool {
		return sccClearMarkerCount(t, env.al, sid) == 1 && !w.inTurn.Load()
	})
	require.Equal(t, 1, prov.callCount(), "the busy /clear must not issue a new model request before the next message")

	sccWaitCardStatus(t, env.al, card.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, card.ID, testDefaultAgentID, sid, goal)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the note built after an all-done busy /clear must hold nothing of the old checklist")

	require.True(t, w.enqueue(sccHumanMessage(sid, "after clear")))
	waitUntilClear(t, "the message after all-done busy /clear to reach the model", 15*time.Second, func() bool {
		return prov.callCount() >= 2 && !w.inTurn.Load()
	})
	require.Equal(t, 2, prov.callCount(), "the next message after all-done busy /clear must issue exactly one new model request")
	reqNext := prov.requestNumber(t, 2)
	sccRequireRequestOmitsExactNote(t, reqNext, noteBefore, "next message after all-done busy /clear")
	sccRequireNoteAbsent(t, reqNext, goal, "next message after all-done busy /clear")
	sccRequireNoteAbsent(t, reqNext, item1, "next message after all-done busy /clear")
	sccRequireNoteAbsent(t, reqNext, item2, "next message after all-done busy /clear")
}

// After an all-completed card is closed by idle /clear, the agent calls
// set_todos again with the SAME goal: a new card with the new items is
// created and the old card stays closed.
func TestStopClearChecklist_AllCompletedClearThenSameGoalSetTodosCreatesNewCard(t *testing.T) {
	const (
		goal     = "scc same goal after clear 8c1a"
		oldItem1 = "scc same goal old step 8c1b"
		oldItem2 = "scc same goal old step 8c1c"
		newItem1 = "scc same goal new step 8c1d"
		newItem2 = "scc same goal new step 8c1e"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	oldCard := env.seedAllDoneScratchpadCard(testDefaultAgentID, sid, goal, oldItem1, oldItem2)
	noteOld := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteOld, oldItem1)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "continue the task", "turn before all-done clear and same-goal set_todos")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteOld, "turn before all-done clear and same-goal set_todos")

	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "all-done /clear before same-goal set_todos")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "Context cleared")
	require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid))
	sccWaitCardStatus(t, env.al, oldCard.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, oldCard.ID, testDefaultAgentID, sid, goal)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

	newCard := env.callSetTodosTool(testDefaultAgentID, sid, goal, string(task.TodoInProgress), newItem1, newItem2)
	require.NotEqual(t, oldCard.ID, newCard.ID, "a new set_todos for the same goal must create a new card after the old one was closed")
	require.Equal(t, task.StatusInProgress, newCard.Status, "the new card must be open")
	require.Equal(t, goal, newCard.Title)
	require.Equal(t, sid, newCard.OriginSessionID)
	require.True(t, newCard.Scratchpad)
	require.Len(t, newCard.Todos, 2)
	require.Equal(t, newItem1, newCard.Todos[0].Text)
	require.Equal(t, task.TodoInProgress, newCard.Todos[0].Status)
	require.Equal(t, newItem2, newCard.Todos[1].Text)
	require.Equal(t, task.TodoInProgress, newCard.Todos[1].Status)
	sccRequireDoneCard(t, env.al, oldCard.ID, testDefaultAgentID, sid, goal)

	noteNew := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteNew, goal)
	require.Contains(t, noteNew, newItem1)
	require.Contains(t, noteNew, newItem2)
	require.NotContains(t, noteNew, oldItem1, "the new note must not hold the old completed item")
	require.NotContains(t, noteNew, oldItem2, "the new note must not hold the old completed item")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "work on it again", "next message after same-goal set_todos")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestCarriesExactNote(t, reqNext, noteNew, "next message after same-goal set_todos")
	sccRequireNoteAbsent(t, reqNext, oldItem1, "next message after same-goal set_todos")
	sccRequireNoteAbsent(t, reqNext, oldItem2, "next message after same-goal set_todos")
}

// Counterpart: every item completed and neither Stop nor /clear happens;
// the card and the note stay exactly as they are across turns.
func TestStopClearChecklist_AllCompletedWithoutStopOrClearKeepsList(t *testing.T) {
	const (
		goal  = "scc all-done no action goal 8d1a"
		item1 = "scc all-done no action step 8d1b"
		item2 = "scc all-done no action step 8d1c"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedAllDoneScratchpadCard(testDefaultAgentID, sid, goal, item1, item2)
	before := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteBefore, goal)
	require.Contains(t, noteBefore, item1)
	require.Contains(t, noteBefore, item2)

	resp1, req1 := sccSendExpectOneModelRequest(t, env.al, prov, sid, "first turn", "first turn with all-done list and no Stop or /clear")
	require.Equal(t, "scc ok", resp1)
	sccRequireRequestCarriesExactNote(t, req1, noteBefore, "first turn with all-done list and no Stop or /clear")
	sccRequireCardUnchanged(t, env.al, before, "the all-done card must stay exactly as it was without Stop or /clear")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the all-done note must stay exactly as it was without Stop or /clear")

	resp2, req2 := sccSendExpectOneModelRequest(t, env.al, prov, sid, "second turn", "second turn with all-done list and no Stop or /clear")
	require.Equal(t, "scc ok", resp2)
	sccRequireRequestCarriesExactNote(t, req2, noteBefore, "second turn with all-done list and no Stop or /clear")
	sccRequireCardUnchanged(t, env.al, before, "the all-done card must still be exactly as it was after another turn")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the all-done note must still be exactly as it was after another turn")
}
