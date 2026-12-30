package agent

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func TestD2RetryFirstRequestGetsSavedHelperReport(t *testing.T) {
	const report = "D2 fixture report: the mauve sundial has seven glass teeth."
	const title = "Check the helper's inventory note"
	const firstTryRequests = 2          // The delegate call and the ordinary text reply.
	const waitBudget = 15 * time.Second // Deadlock guard, not an ordering control.
	f := newAtt2181Fixture(t, testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("d2-delegate", "delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"Inspect the inventory"}`)}).
		WithText("I have asked the helper to inspect the inventory.").
		// The retry makes a blocked claim only to settle the fixture, without a Judge or approval.
		WithToolCalls([]providers.ToolCall{autoToolCall("d2-finish", "goal_claim", `{"status":"blocked","evidence":"Fixture run is finished."}`)}).
		WithText("I cannot complete the inventory check."))
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok, "D2_FIXTURE: helper agent is not registered")
	helper := &d2CompareHelper{
		att2181ParkedHelper: &att2181ParkedHelper{release: make(chan struct{})},
		entered:             make(chan struct{}), report: report,
	}
	helperInst.Provider = helper

	type observation struct {
		event    Event
		requests [][]providers.Message
	}
	observed := make(chan observation, 8)
	firstEndGate := make(chan struct{})
	releaseFirstEnd := sync.OnceFunc(func() { close(firstEndGate) })
	f.al.SetEventSyncTap(func(e Event) {
		if e.Meta.AgentID != testDefaultAgentID {
			return
		}
		if e.Kind != EventKindTurnStart && e.Kind != EventKindTurnEnd &&
			!(e.Kind == EventKindLLMResponse && e.Meta.Iteration == 1) {
			return
		}
		select {
		case observed <- observation{e, f.prov.AllRequests()}:
		case <-t.Context().Done():
			return
		}
		if e.Kind == EventKindTurnEnd {
			select {
			case <-firstEndGate:
			case <-t.Context().Done():
			}
		}
	})
	t.Cleanup(func() {
		helper.release2181()
		releaseFirstEnd()
		f.al.SetEventSyncTap(nil)
		f.te.Drain(waitBudget)
		joinGoalFixtureRuns(t, f.al)
		require.Empty(t, f.approver.recorded(), "D2_FIXTURE: an approval was requested")
	})

	oneRun := 1 // Only one outer run; the two tries must be turns within it.
	tk := createTaskWithGoal(t, f.al, &task.Task{
		Title: title, Prompt: title, AgentID: testDefaultAgentID, WorkspaceID: att2181Workspace,
		Action: task.ActionLLM, Status: task.StatusNext, MaxAttempts: &oneRun,
		Criteria: []task.AcceptanceCriterion{proseCriterion("c1", title)},
	}, title)
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	next := func(kind EventKind) observation {
		select {
		case got := <-observed:
			require.Equal(t, kind, got.event.Kind, "D2_FIXTURE: unexpected parent event (turn %q)", got.event.Meta.TurnID)
			return got
		case <-ctx.Done():
			t.Fatalf("D2_FIXTURE: waiting for parent event %v: %v", kind, ctx.Err())
			return observation{}
		}
	}

	require.NoError(t, f.te.ExecuteTask(ctx, tk.ID, nil), "D2_FIXTURE: start task")
	first := next(EventKindTurnStart)
	firstResponse := next(EventKindLLMResponse)
	end := next(EventKindTurnEnd)
	firstTurnID := first.event.Meta.TurnID
	require.NotEmpty(t, firstTurnID, "D2_FIXTURE: first turn has no ID")
	require.Equal(t, firstTurnID, firstResponse.event.Meta.TurnID, "D2_FIXTURE: first response belongs to another turn")
	require.Len(t, firstResponse.requests, 1, "D2_FIXTURE: first response must follow exactly one provider request")
	require.Equal(t, firstTurnID, end.event.Meta.TurnID, "D2_FIXTURE: held end belongs to another turn")
	firstStart, ok := first.event.Payload.(TurnStartPayload)
	require.True(t, ok, "D2_FIXTURE: missing first turn start payload")
	firstEnd, ok := end.event.Payload.(TurnEndPayload)
	require.True(t, ok, "D2_FIXTURE: missing first turn end payload")
	require.Equal(t, TurnEndStatusCompleted, firstEnd.Status, "D2_FIXTURE: first try did not end normally")
	require.Len(t, end.requests, firstTryRequests, "D2_FIXTURE: unexpected first-try provider request count")

	stored, err := f.tasks.Get(tk.ID)
	require.NoError(t, err, "D2_FIXTURE: reload active task")
	require.Equal(t, task.StatusInProgress, stored.Status, "D2_FIXTURE: task must still be active")
	runChat := stored.SessionID
	require.NotEmpty(t, runChat, "D2_FIXTURE: task has no run session")
	require.Equal(t, runChat, firstStart.SessionID, "D2_FIXTURE: first start is not in the task's run")
	require.Equal(t, runChat, firstEnd.SessionID, "D2_FIXTURE: held end is not in the task's run")
	select {
	case <-helper.entered:
	case <-ctx.Done():
		t.Fatalf("D2_FIXTURE: delegated helper did not enter its provider: %v", ctx.Err())
	}
	helper.release2181()

	var wake bus.InboundMessage
	select {
	case wake = <-f.al.bus.InboundChan():
	case <-ctx.Done():
		t.Fatalf("D2_FIXTURE: no helper hand-back while the first turn end was held: %v", ctx.Err())
	}
	require.Equal(t, "system", wake.Channel, "D2_FIXTURE: wrong wake channel")
	require.Equal(t, parentWakeSenderPrefix+"handback", wake.Sender.CanonicalID, "D2_FIXTURE: not a helper hand-back")
	require.Equal(t, runChat, wake.AsyncTranscriptSessionID, "D2_FIXTURE: hand-back is for another run")
	require.Equal(t, testDefaultAgentID, wake.AsyncOriginAgentID, "D2_FIXTURE: hand-back is for another agent")
	require.Contains(t, wake.Content, report, "D2_FIXTURE: hand-back lacks the invented report")
	outcomeID := wake.Metadata["steer_message_id"]
	require.NotEmpty(t, outcomeID, "D2_FIXTURE: hand-back has no saved outcome ID")
	placed, err := f.al.placeSavedWakeInput(ctx, runChat, outcomeID, testDefaultAgentID)
	require.NoError(t, err, "D2_FIXTURE: place the saved hand-back")
	require.True(t, placed, "D2_FIXTURE: hand-back was not newly placed")

	store := f.al.GetSessionStore()
	savedID := "saved-input-" + outcomeID
	addr, isPlaced, err := store.SavedChatInput(runChat, savedID)
	require.NoError(t, err, "D2_FIXTURE: read back the saved hand-back address")
	require.Equal(t, savedID, addr.EntryID, "D2_FIXTURE: run does not have the saved outcome")
	require.True(t, isPlaced, "D2_FIXTURE: saved outcome is not placed in the run")
	archive, err := store.ReadArchive(ctx, runChat)
	require.NoError(t, err, "D2_FIXTURE: read back the run's saved input content")
	foundSavedReport := false
	for _, msg := range archive {
		if strings.Contains(msg.Content, report) {
			foundSavedReport = true
			break
		}
	}
	require.True(t, foundSavedReport, "D2_FIXTURE: the run archive does not contain the report")

	hasReport := func(request []providers.Message) bool {
		return slices.ContainsFunc(request, func(msg providers.Message) bool { return strings.Contains(msg.Content, report) })
	}
	priorRequests := f.prov.AllRequests()
	require.Len(t, priorRequests, firstTryRequests, "D2_FIXTURE: provider called again before the first turn end was released")
	for i, request := range priorRequests {
		require.False(t, hasReport(request), "D2_FIXTURE: report already in first-try request %d", i+1)
	}
	releaseFirstEnd()

	second := next(EventKindTurnStart)
	secondStart, ok := second.event.Payload.(TurnStartPayload)
	require.True(t, ok, "D2_FIXTURE: missing second turn start payload")
	require.Equal(t, runChat, secondStart.SessionID, "D2_FIXTURE: second try started in another run")
	secondTurnID := second.event.Meta.TurnID
	require.NotEmpty(t, secondTurnID, "D2_FIXTURE: second turn has no ID")
	require.NotEqual(t, firstTurnID, secondTurnID, "D2_FIXTURE: retry did not get a new turn ID")
	require.Len(t, second.requests, firstTryRequests, "D2_FIXTURE: a provider call slipped in before the retry start")

	// The synchronous iteration-one response names this turn. Exactly one new
	// Chat call between the two snapshots identifies its actual first request.
	response := next(EventKindLLMResponse)
	require.Equal(t, secondTurnID, response.event.Meta.TurnID, "D2_FIXTURE: first retry response belongs to another turn")
	require.Len(t, response.requests, len(second.requests)+1, "D2_FIXTURE: cannot identify a unique first retry provider request")
	firstRetryRequest := response.requests[len(second.requests)]
	require.True(t, hasReport(firstRetryRequest),
		"D2_FIRST_RETRY_REQUEST_MISSING_REPORT: expected %q in provider request %d for run %q, turn %q; report absent",
		report, len(second.requests)+1, runChat, secondTurnID)
}

// Keep the shared helper's release gate and replace only its made-up reply.
type d2CompareHelper struct {
	*att2181ParkedHelper
	entered chan struct{}
	once    sync.Once
	report  string
}

func (h *d2CompareHelper) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	h.once.Do(func() { close(h.entered) })
	resp, err := h.att2181ParkedHelper.Chat(ctx, msgs, defs, model, opts)
	if err != nil {
		return nil, err
	}
	answer := *resp
	answer.Content = h.report
	return &answer, nil
}
