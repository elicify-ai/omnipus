// New test file: a person's Stop ends this chat's checklist. A Stop that is not
// a person's (agent/system), a redirect's stop half, another chat, a real task
// card and an empty-origin card are covered too.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A person's Stop accepted for this chat closes every open scratchpad card of
// the same agent in this chat, by card id, and the next model request is a new
// one that no longer carries the old checklist note.
func TestStopClearChecklist_PersonStopClosesChecklist(t *testing.T) {
	const (
		goalA = "scc stop goal 7a1c"
		itemA = "scc stop step 7a1d"
		goalB = "scc stop second goal 7a1e"
		itemB = "scc stop second step 7a1f"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before the Stop")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	require.NoError(t, err, "a person's Stop must be accepted")
	require.NoError(t, res.RootErr, "the Stop must not report a root error")
	require.True(t, res.rootStopAccepted(sid), "the Stop must be accepted for the requested chat")
	require.True(t, res.Fired, "the accepted Stop must stop the live turn")
	turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "person Stop")
	sccWaitNoActiveTurn(t, env.al, sid)

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, testDefaultAgentID, sid, goalB)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the stopped chat must carry no checklist note for the next model request")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after the Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goalA, "next message after the Stop")
	sccRequireNoteAbsent(t, req, goalB, "next message after the Stop")
}

// Stop all closes every open card in the requested chat and in the reached
// helper chat, checked by id, while an unreached other chat's card stays
// exactly as it was.
func TestStopClearChecklist_PersonStopAllClosesHelperChecklist(t *testing.T) {
	const (
		parentGoalA = "scc parent goal 8b1c"
		parentItemA = "scc parent step 8b1d"
		parentGoalB = "scc parent second goal 8b1e"
		parentItemB = "scc parent second step 8b1f"
		helperGoal  = "scc helper goal 8b2c"
		helperItem  = "scc helper step 8b2d"
		decoyGoal   = "scc unreached goal 8b3c"
		decoyItem   = "scc unreached step 8b3d"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	parentSID := env.newChatSession()
	decoySID := env.newChatSession()
	parentCardA := env.seedScratchpadCard(testDefaultAgentID, parentSID, parentGoalA, parentItemA)
	parentCardB := env.seedExtraScratchpadCard(testDefaultAgentID, parentSID, parentGoalB, parentItemB)
	decoyCard := env.seedScratchpadCard(testDefaultAgentID, decoySID, decoyGoal, decoyItem)
	require.NotEqual(t, parentCardA.ID, parentCardB.ID)
	parentNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, parentSID)
	require.NotEmpty(t, parentNoteBefore)
	decoyBefore := *decoyCard
	decoyNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, decoySID)
	require.NotEmpty(t, decoyNoteBefore)

	launch, err := NewSteerLauncher(env.al).Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentSID,
		TargetAgentID:     testDefaultAgentID,
		Task:              "research the helper topic",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "scc-call-1"},
	})
	require.NoError(t, err, "SETUP: the helper launch must succeed")
	require.NotEmpty(t, launch.SessionID)
	helperSID := launch.SessionID
	helperCard := env.seedScratchpadCard(testDefaultAgentID, helperSID, helperGoal, helperItem)
	helperNoteBefore := env.al.buildScratchpadNote(testDefaultAgentID, helperSID)
	require.NotEmpty(t, helperNoteBefore)
	require.Contains(t, helperNoteBefore, helperGoal,
		"SETUP: the helper's card must feed its next request before the Stop")

	done := make(chan error, 1)
	go func() {
		_, _, runErr := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(parentSID, "start the parent work"))
		done <- runErr
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), parentNoteBefore, "turn before Stop all")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(parentSID, true))
	require.NoError(t, err, "a person's Stop all must be accepted")
	require.NoError(t, res.RootErr, "Stop all must not report a root error")
	require.True(t, res.rootStopAccepted(parentSID), "Stop all must be accepted for the requested chat")
	require.True(t, res.Fired, "Stop all must stop the live parent turn")
	turnErr := sccWaitTurnDone(t, done, "the stopped parent turn to finish")
	sccRequireTurnCanceled(t, turnErr, "Stop all")
	sccWaitNoActiveTurn(t, env.al, parentSID)

	require.Contains(t, res.Report.Reached, helperSID, "SETUP: Stop all must reach the helper chat")
	require.NotContains(t, res.Report.Reached, decoySID, "SETUP: the unreached chat must not be in the Stop-all reached set")
	for _, u := range res.Report.Unreachable {
		require.NotEqual(t, decoySID, u.ID, "SETUP: the unreached chat must not be a Stop-all target")
	}

	sccWaitCardStatus(t, env.al, parentCardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, parentCardB.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, helperCard.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, parentCardA.ID, testDefaultAgentID, parentSID, parentGoalA)
	sccRequireDoneCard(t, env.al, parentCardB.ID, testDefaultAgentID, parentSID, parentGoalB)
	sccRequireDoneCard(t, env.al, helperCard.ID, testDefaultAgentID, helperSID, helperGoal)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, parentSID),
		"the parent's next request must not carry its old checklist note")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, helperSID),
		"the helper's next request must not carry its old checklist note")

	sccRequireCardUnchanged(t, env.al, decoyBefore, "the unreached chat's card must stay exactly open")
	require.Equal(t, decoyNoteBefore, env.al.buildScratchpadNote(testDefaultAgentID, decoySID),
		"the unreached chat's note text must stay exactly unchanged")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, parentSID, "carry on", "next message in the parent after Stop all")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, parentGoalA, "next message in the parent after Stop all")
	sccRequireNoteAbsent(t, req, parentGoalB, "next message in the parent after Stop all")

	respDecoy, reqDecoy := sccSendExpectOneModelRequest(t, env.al, prov, decoySID, "decoy chat next", "next message in the unreached chat")
	require.Equal(t, "scc ok", respDecoy)
	sccRequireRequestCarriesExactNote(t, reqDecoy, decoyNoteBefore, "next message in the unreached chat")
}

// A group chat with a second registered participating agent holds cards for
// both. Stop closes every agent's open card there by id, per OriginSessionID.
func TestStopClearChecklist_GroupChatClosesEveryAgentsCard(t *testing.T) {
	const (
		goalA     = "scc group goal 9c1a"
		itemA     = "scc group step 9c1b"
		goalB     = "scc group second goal 9c1c"
		itemB     = "scc group second step 9c1d"
		decoyGoal = "scc group decoy goal 9c1e"
		decoyItem = "scc group decoy step 9c1f"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	env.setGroupParticipants(sid, testDefaultAgentID, sccSecondAgentID)
	decoySID := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedScratchpadCard(sccSecondAgentID, sid, goalB, itemB)
	decoyCard := env.seedScratchpadCard(testDefaultAgentID, decoySID, decoyGoal, decoyItem)
	noteA := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	noteB := env.al.buildScratchpadNote(sccSecondAgentID, sid)
	require.Contains(t, noteA, goalA, "SETUP: the primary agent's group card must feed its request")
	require.Contains(t, noteB, goalB, "SETUP: the second agent's group card must feed its request")
	decoyBefore := *decoyCard
	decoyNote := env.al.buildScratchpadNote(testDefaultAgentID, decoySID)
	require.NotEmpty(t, decoyNote)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the group work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteA, "group chat turn before the Stop")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	require.NoError(t, err)
	require.NoError(t, res.RootErr)
	require.True(t, res.rootStopAccepted(sid))
	require.True(t, res.Fired)
	turnErr := sccWaitTurnDone(t, done, "the stopped group turn to finish")
	sccRequireTurnCanceled(t, turnErr, "group chat Stop")
	sccWaitNoActiveTurn(t, env.al, sid)

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, sccSecondAgentID, sid, goalB)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the primary agent's next group request must not carry the old checklist note")
	require.Empty(t, env.al.buildScratchpadNote(sccSecondAgentID, sid),
		"the second agent's next group request must not carry the old checklist note")
	sccRequireCardUnchanged(t, env.al, decoyBefore, "the group chat's other-chat card must stay exactly open")
	require.Equal(t, decoyNote, env.al.buildScratchpadNote(testDefaultAgentID, decoySID),
		"the other chat's note text must stay exactly unchanged")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next group message after the Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goalA, "next group message after the Stop")
	sccRequireNoteAbsent(t, req, goalB, "next group message after the Stop")
}

// Stopping one chat of an agent leaves the same agent's card in another chat
// open, and that other chat still gets its note.
func TestStopClearChecklist_PersonStopLeavesOtherChatOpen(t *testing.T) {
	const (
		goalA = "scc shared goal 1d1a"
		itemA = "scc shared step 1d1b"
		goalB = "scc other chat goal 1d1c"
		itemB = "scc other chat step 1d1d"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sidA := env.newChatSession()
	sidB := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sidA, goalA, itemA)
	cardB := env.seedScratchpadCard(testDefaultAgentID, sidB, goalB, itemB)
	noteA := env.al.buildScratchpadNote(testDefaultAgentID, sidA)
	noteB := env.al.buildScratchpadNote(testDefaultAgentID, sidB)
	require.Contains(t, noteA, goalA)
	require.Contains(t, noteB, goalB)
	beforeB := *cardB

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sidA, "start chat A"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteA, "chat A turn before the Stop")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(sidA, false))
	require.NoError(t, err)
	require.NoError(t, res.RootErr)
	require.True(t, res.rootStopAccepted(sidA))
	require.True(t, res.Fired)
	turnErr := sccWaitTurnDone(t, done, "the stopped chat A turn to finish")
	sccRequireTurnCanceled(t, turnErr, "chat A Stop")
	sccWaitNoActiveTurn(t, env.al, sidA)

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sidA, goalA)
	sccRequireCardUnchanged(t, env.al, beforeB, "the other chat's card must stay open")
	require.Equal(t, noteB, env.al.buildScratchpadNote(testDefaultAgentID, sidB),
		"the other chat's note text must stay exactly unchanged")

	respA, reqA := sccSendExpectOneModelRequest(t, env.al, prov, sidA, "chat A next", "chat A next request after the Stop")
	require.Equal(t, "scc ok", respA)
	sccRequireNoteAbsent(t, reqA, goalA, "chat A next request after the Stop")

	respB, reqB := sccSendExpectOneModelRequest(t, env.al, prov, sidB, "start chat B", "chat B request after chat A's Stop")
	require.Equal(t, "scc ok", respB)
	sccRequireRequestCarriesExactNote(t, reqB, noteB, "chat B request after chat A's Stop")
}

// A scratchpad card with an empty OriginSessionID belongs to no chat and is
// left alone by both Stop and /clear.
func TestStopClearChecklist_EmptyOriginCardLeftAlone(t *testing.T) {
	const (
		legacyGoal = "scc legacy goal 2e1a"
		legacyItem = "scc legacy step 2e1b"
		chatGoal   = "scc chat goal 2e2a"
		chatItem   = "scc chat step 2e2b"
	)

	t.Run("Stop", func(t *testing.T) {
		prov := newSccBlockingFirstProvider()
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		chatCard := env.seedScratchpadCard(testDefaultAgentID, sid, chatGoal, chatItem)
		legacyCard := env.seedLegacyScratchpadCard(testDefaultAgentID, legacyGoal, legacyItem)
		chatNote := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.Contains(t, chatNote, chatGoal)
		require.NotContains(t, chatNote, legacyGoal,
			"SETUP: an empty-origin card is not this chat's note")
		legacyBefore := *legacyCard
		legacyNote := env.al.buildScratchpadNote(testDefaultAgentID, "")
		require.Contains(t, legacyNote, legacyGoal, "SETUP: an empty-origin card feeds the empty-session note")

		done := make(chan error, 1)
		go func() {
			_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
			done <- err
		}()
		sccAwaitEntered(t, prov)
		sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), chatNote, "turn before the Stop")

		res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
		require.NoError(t, err)
		require.NoError(t, res.RootErr)
		require.True(t, res.rootStopAccepted(sid))
		require.True(t, res.Fired)
		turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
		sccRequireTurnCanceled(t, turnErr, "Stop with empty-origin card")
		sccWaitNoActiveTurn(t, env.al, sid)

		sccWaitCardStatus(t, env.al, chatCard.ID, task.StatusDone, 3*time.Second)
		sccRequireDoneCard(t, env.al, chatCard.ID, testDefaultAgentID, sid, chatGoal)
		sccRequireCardUnchanged(t, env.al, legacyBefore,
			"a card with an empty OriginSessionID must be left alone by a Stop")
		require.Equal(t, legacyNote, env.al.buildScratchpadNote(testDefaultAgentID, ""),
			"the empty-origin card's note text must stay exactly unchanged after a Stop")

		resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after the Stop")
		require.Equal(t, "scc ok", resp)
		sccRequireNoteAbsent(t, req, chatGoal, "next message after the Stop")
	})

	t.Run("clear", func(t *testing.T) {
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		chatCard := env.seedScratchpadCard(testDefaultAgentID, sid, chatGoal, chatItem)
		legacyCard := env.seedLegacyScratchpadCard(testDefaultAgentID, legacyGoal, legacyItem)
		chatNote := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.Contains(t, chatNote, chatGoal)
		legacyBefore := *legacyCard
		legacyNote := env.al.buildScratchpadNote(testDefaultAgentID, "")
		require.Contains(t, legacyNote, legacyGoal)

		resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before /clear")
		require.Equal(t, "scc ok", resp)
		sccRequireRequestCarriesExactNote(t, req, chatNote, "turn before /clear")

		reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "/clear")
		require.NoError(t, clearErr)
		require.Contains(t, reply, "Context cleared")
		require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid))

		sccWaitCardStatus(t, env.al, chatCard.ID, task.StatusDone, 3*time.Second)
		sccRequireDoneCard(t, env.al, chatCard.ID, testDefaultAgentID, sid, chatGoal)
		sccRequireCardUnchanged(t, env.al, legacyBefore,
			"a card with an empty OriginSessionID must be left alone by /clear")
		require.Equal(t, legacyNote, env.al.buildScratchpadNote(testDefaultAgentID, ""),
			"the empty-origin card's note text must stay exactly unchanged after /clear")

		respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "after clear", "next message after /clear")
		require.Equal(t, "scc ok", respNext)
		sccRequireNoteAbsent(t, reqNext, chatGoal, "next message after /clear")
	})
}

// A real task card (Scratchpad false) of the same chat is not the checklist
// and is never closed by a Stop that closes the scratchpad card.
func TestStopClearChecklist_RealTaskCardNotClosed(t *testing.T) {
	const (
		goal = "scc scratch goal 3f1a"
		item = "scc scratch step 3f1b"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	scratchCard := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	realCard := &task.Task{
		Title:           "scc real task 3f2a",
		Prompt:          "durable task work",
		Action:          task.ActionLLM,
		AgentID:         testDefaultAgentID,
		CreatedBy:       testDefaultAgentID,
		WorkspaceID:     "default",
		Status:          task.StatusInProgress,
		Priority:        3,
		OriginSessionID: sid,
		Todos: []task.Todo{{
			Text:       "real task step 3f2b",
			Status:     task.TodoInProgress,
			ActiveForm: "Working on real task step",
		}},
	}
	require.NoError(t, env.al.taskStore.Create(realCard))
	realBefore, err := env.al.taskStore.Get(realCard.ID)
	require.NoError(t, err)
	beforeReal := *realBefore

	done := make(chan error, 1)
	go func() {
		_, _, runErr := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- runErr
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before the Stop")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	require.NoError(t, err)
	require.NoError(t, res.RootErr)
	require.True(t, res.rootStopAccepted(sid))
	require.True(t, res.Fired)
	turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "Stop with real task card")
	sccWaitNoActiveTurn(t, env.al, sid)

	sccWaitCardStatus(t, env.al, scratchCard.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, scratchCard.ID, testDefaultAgentID, sid, goal)
	sccRequireCardUnchanged(t, env.al, beforeReal,
		"a real task card (Scratchpad false) must not be closed by a Stop")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after the Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goal, "next message after the Stop")
}

// A Stop that is not a person's (recorded as an agent or as the system) leaves
// the chat's checklist open.
func TestStopClearChecklist_NonPersonStopLeavesChecklistOpen(t *testing.T) {
	cases := []struct {
		name string
		by   steer.Principal
	}{
		{"agent", steer.Principal{Kind: steer.PrincipalKindAgent, ID: "mia"}},
		{"system", steer.Principal{Kind: steer.PrincipalKind("system"), ID: "system"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const (
				goalA = "scc nonperson goal 4a1a"
				itemA = "scc nonperson step 4a1b"
				goalB = "scc nonperson second goal 4a1c"
				itemB = "scc nonperson second step 4a1d"
			)
			prov := newSccBlockingFirstProvider()
			env := newSccEnvWithProvider(t, prov)
			sid := env.newChatSession()
			cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
			cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
			require.NotEqual(t, cardA.ID, cardB.ID)
			beforeA := *cardA
			beforeB := *cardB
			noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
			require.NotEmpty(t, noteBefore)

			done := make(chan error, 1)
			go func() {
				_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
				done <- err
			}()
			sccAwaitEntered(t, prov)
			sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before the non-person Stop")

			res, err := env.al.StopSession(context.Background(), StopRequest{
				SessionID: sid,
				By:        tc.by,
				Channel:   "agent",
			})
			require.NoError(t, err)
			require.NoError(t, res.RootErr)
			require.True(t, res.rootStopAccepted(sid))
			require.True(t, res.Fired)
			turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
			sccRequireTurnCanceled(t, turnErr, "non-person Stop")
			sccWaitNoActiveTurn(t, env.al, sid)

			sccRequireCardUnchanged(t, env.al, beforeA,
				"a Stop that is not a person's must leave the checklist open")
			sccRequireCardUnchanged(t, env.al, beforeB,
				"a Stop that is not a person's must leave every open card unchanged")
			require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
				"a non-person Stop must leave the checklist note text unchanged")

			resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after a non-person Stop")
			require.Equal(t, "scc ok", resp)
			sccRequireRequestCarriesExactNote(t, req, noteBefore, "next message after a non-person Stop")
		})
	}
}

// The stop half of a redirect is not a person's Stop: the checklist stays open
// and the continuation turn still carries it.
func TestStopClearChecklist_RedirectStopHalfLeavesChecklistOpen(t *testing.T) {
	const (
		goal = "scc redirect goal 5b1a"
		item = "scc redirect step 5b1b"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before the redirect")

	err := env.al.RedirectSessionTurn(context.Background(), sid, "use the new plan instead", "webchat:scc-person", "webchat")
	require.NoError(t, err, "the redirect must be accepted")
	sccWaitCalls(t, prov, 2, 10*time.Second)
	sccWaitTurnDone(t, done, "the stopped turn of the redirect to finish")
	sccWaitNoActiveTurn(t, env.al, sid)
	require.Equal(t, 2, prov.callCount(), "the redirect must issue exactly one continuation request")
	req2 := prov.requestNumber(t, 2)
	sccRequireRequestContainsText(t, req2, "use the new plan instead", "redirect continuation request")
	sccRequireRequestCarriesExactNote(t, req2, noteBefore, "redirect continuation request")
	sccRequireCardUnchanged(t, env.al, beforeCard,
		"the stop half of a redirect must leave the checklist open")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the redirect must leave the checklist note text unchanged")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after the redirect")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "next message after the redirect")
}

// The /stop text command goes through the normal message path, stops the live
// turn and closes every open card of this chat.
func TestStopClearChecklist_StopCommandClosesChecklist(t *testing.T) {
	const (
		goalA = "scc slash stop goal 6c1a"
		itemA = "scc slash stop step 6c1b"
		goalB = "scc slash stop second goal 6c1c"
		itemB = "scc slash stop second step 6c1d"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
	cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
	require.NotEqual(t, cardA.ID, cardB.ID)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before /stop")
	callsBefore := prov.callCount()

	reply, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "/stop"))
	require.NoError(t, err, "/stop through the message path must be handled without error")
	require.Contains(t, reply, "Stop requested.", "/stop must report the accepted Stop reply")
	require.Equal(t, callsBefore, prov.callCount(), "/stop itself must not issue a model request")

	turnErr := sccWaitTurnDone(t, done, "the /stop-stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "/stop text command")
	sccWaitNoActiveTurn(t, env.al, sid)

	sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
	sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
	sccRequireDoneCard(t, env.al, cardB.ID, testDefaultAgentID, sid, goalB)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after /stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goalA, "next message after /stop")
	sccRequireNoteAbsent(t, req, goalB, "next message after /stop")
}

// An accepted Stop on an idle chat still closes its open checklist cards.
func TestStopClearChecklist_AcceptedIdleStopClosesChecklist(t *testing.T) {
	t.Run("after_turn", func(t *testing.T) {
		const (
			goalA = "scc idle after turn goal 6d1a"
			itemA = "scc idle after turn step 6d1b"
			goalB = "scc idle after turn second goal 6d1c"
			itemB = "scc idle after turn second step 6d1d"
		)
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		cardA := env.seedScratchpadCard(testDefaultAgentID, sid, goalA, itemA)
		cardB := env.seedExtraScratchpadCard(testDefaultAgentID, sid, goalB, itemB)
		require.NotEqual(t, cardA.ID, cardB.ID)
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)

		respTurn, reqTurn := sccSendExpectOneModelRequest(t, env.al, prov, sid, "finish a turn first", "turn before idle Stop")
		require.Equal(t, "scc ok", respTurn)
		sccRequireRequestCarriesExactNote(t, reqTurn, noteBefore, "turn before idle Stop")
		sccWaitNoActiveTurn(t, env.al, sid)
		require.Equal(t, 1, prov.callCount())

		res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
		require.NoError(t, err, "an accepted Stop on an idle chat must not error")
		require.NoError(t, res.RootErr)
		require.True(t, res.rootStopAccepted(sid), "the idle Stop must be accepted for the requested chat")

		sccWaitCardStatus(t, env.al, cardA.ID, task.StatusDone, 3*time.Second)
		sccWaitCardStatus(t, env.al, cardB.ID, task.StatusDone, 3*time.Second)
		sccRequireDoneCard(t, env.al, cardA.ID, testDefaultAgentID, sid, goalA)
		sccRequireDoneCard(t, env.al, cardB.ID, testDefaultAgentID, sid, goalB)
		require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))

		resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after accepted idle Stop")
		require.Equal(t, "scc ok", resp)
		sccRequireNoteAbsent(t, req, goalA, "next message after accepted idle Stop")
		sccRequireNoteAbsent(t, req, goalB, "next message after accepted idle Stop")
	})

	t.Run("fresh_chat", func(t *testing.T) {
		const (
			goal = "scc idle fresh goal 6e1a"
			item = "scc idle fresh step 6e1b"
		)
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)

		res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
		require.NoError(t, err, "an accepted Stop on a fresh idle chat must not error")
		require.NoError(t, res.RootErr)
		require.True(t, res.rootStopAccepted(sid), "the idle Stop must be accepted for the requested chat")
		require.Equal(t, 0, prov.callCount(), "the accepted idle Stop itself must not call the model")

		sccWaitCardStatus(t, env.al, card.ID, task.StatusDone, 3*time.Second)
		sccRequireDoneCard(t, env.al, card.ID, testDefaultAgentID, sid, goal)
		require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))
		require.Equal(t, 0, prov.callCount(), "settling the accepted idle Stop must not call the model")
	})
}

// A Stop that is refused or reaches nothing leaves the checklist exactly as it
// is; the next model request is a new one that still carries the note.
func TestStopClearChecklist_RefusedOrUnreachableStopLeavesChecklistAsIs(t *testing.T) {
	t.Run("unauthenticated_slash_stop", func(t *testing.T) {
		const (
			goal = "scc refused stop goal 6f1a"
			item = "scc refused stop step 6f1b"
		)
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		beforeCard := *card
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)

		respTurn, reqTurn := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before refused /stop")
		require.Equal(t, "scc ok", respTurn)
		sccRequireRequestCarriesExactNote(t, reqTurn, noteBefore, "turn before refused /stop")
		callsBefore := prov.callCount()

		msg := sccHumanMessage(sid, "/stop")
		msg.Sender.CanonicalID = ""
		reply, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), msg)
		require.NoError(t, err, "the refused /stop is a client reply, not a transport error")
		require.Contains(t, reply, "Stop requires an authenticated sender",
			"the blank-sender /stop must be refused, not accepted")
		require.Equal(t, callsBefore, prov.callCount(), "the refused /stop must not issue a model request")

		sccRequireCardUnchanged(t, env.al, beforeCard, "a refused /stop must leave the checklist card as it was")
		require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
			"a refused /stop must leave the checklist note text as it was")

		respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after refused /stop")
		require.Equal(t, "scc ok", respNext)
		sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after refused /stop")
	})

	t.Run("unreadable_stop_target", func(t *testing.T) {
		const (
			goal = "scc unreadable stop goal 6f2a"
			item = "scc unreadable stop step 6f2b"
		)
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		beforeCard := *card
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)

		respTurn, reqTurn := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before unreadable Stop target")
		require.Equal(t, "scc ok", respTurn)
		sccRequireRequestCarriesExactNote(t, reqTurn, noteBefore, "turn before unreadable Stop target")

		path := filepath.Join(env.lifecycle.Dir(), sid+".jsonl")
		original, readErr := os.ReadFile(path)
		require.NoError(t, readErr, "SETUP: the chat's lifecycle record must exist after a real turn")
		restored := false
		restore := func() {
			if restored {
				return
			}
			restored = true
			require.NoError(t, os.WriteFile(path, original, 0o600), "SETUP: restore the lifecycle record")
		}
		t.Cleanup(restore)
		require.NoError(t, os.WriteFile(path, []byte("{\n"), 0o600), "SETUP: corrupt the Stop target record")
		_, stopErr := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
		restore()
		require.Error(t, stopErr, "a Stop whose target record cannot be read must be refused")

		sccRequireCardUnchanged(t, env.al, beforeCard, "a refused Stop must leave the checklist card as it was")
		require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
			"a refused Stop must leave the checklist note text as it was")

		respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after unreadable Stop target")
		require.Equal(t, "scc ok", respNext)
		sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after unreadable Stop target")
	})

	t.Run("tree_without_lifecycle_store", func(t *testing.T) {
		const (
			goal = "scc unreachable tree goal 6f3a"
			item = "scc unreachable tree step 6f3b"
		)
		prov := &sccProvider{}
		env := newSccEnvWithProvider(t, prov)
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		beforeCard := *card
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)

		respTurn, reqTurn := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before unreachable tree Stop")
		require.Equal(t, "scc ok", respTurn)
		sccRequireRequestCarriesExactNote(t, reqTurn, noteBefore, "turn before unreachable tree Stop")
		callsBefore := prov.callCount()

		t.Cleanup(func() { env.al.SetSessionMessagingStores(env.inbox, env.lifecycle) })
		env.al.SetSessionMessagingStores(env.inbox, nil)
		_, _, stopErr := env.al.RequestScopedCancelForSession(context.Background(), sid, "scc-person-1", "web", "tree")
		env.al.SetSessionMessagingStores(env.inbox, env.lifecycle)
		require.Error(t, stopErr, "a tree Stop without a lifecycle store must refuse and reach nothing")
		require.Equal(t, callsBefore, prov.callCount(), "the refused tree Stop must not issue a model request")

		sccRequireCardUnchanged(t, env.al, beforeCard, "a Stop that reaches nothing must leave the checklist card as it was")
		require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
			"a Stop that reaches nothing must leave the checklist note text as it was")

		respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after unreachable tree Stop")
		require.Equal(t, "scc ok", respNext)
		sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after unreachable tree Stop")
	})
}

// Every item of the checklist is already completed, then a person Stop stops
// a live turn: the card is closed in the store and the next model request of
// the same chat holds nothing of the old list.
func TestStopClearChecklist_AllCompletedPersonStopClosesChecklist(t *testing.T) {
	const (
		goal  = "scc all-done stop goal 8e1a"
		item1 = "scc all-done stop step 8e1b"
		item2 = "scc all-done stop step 8e1c"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedAllDoneScratchpadCard(testDefaultAgentID, sid, goal, item1, item2)
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.Contains(t, noteBefore, goal)
	require.Contains(t, noteBefore, item1)
	require.Contains(t, noteBefore, item2)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before all-done person Stop")

	res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	require.NoError(t, err, "a person Stop must be accepted")
	require.NoError(t, res.RootErr, "the Stop must not report a root error")
	require.True(t, res.rootStopAccepted(sid), "the Stop must be accepted for the requested chat")
	require.True(t, res.Fired, "the accepted Stop must stop the live turn")
	turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "all-done person Stop")
	sccWaitNoActiveTurn(t, env.al, sid)

	sccWaitCardStatus(t, env.al, card.ID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, card.ID, testDefaultAgentID, sid, goal)
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the stopped chat must carry no note from the old all-completed checklist")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after all-done person Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestOmitsExactNote(t, req, noteBefore, "next message after all-done person Stop")
	sccRequireNoteAbsent(t, req, goal, "next message after all-done person Stop")
	sccRequireNoteAbsent(t, req, item1, "next message after all-done person Stop")
	sccRequireNoteAbsent(t, req, item2, "next message after all-done person Stop")
}
