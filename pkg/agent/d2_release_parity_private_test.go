package agent

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// Release parity for Order 51: a saved helper report must reach the first
// request of a task's second try, not merely appear in the run's chat.
func TestD2ReleaseParity_FirstRetryReceivesSavedHandback(t *testing.T) {
	const report = "helper part done"
	scenario := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("release-d2-delegate", "delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"prepare a short note"}`)}).
		WithText("first try ended without a completion claim").
		WithToolCalls([]providers.ToolCall{autoToolCall("release-d2-claim", "goal_claim", `{"status":"blocked","evidence":"review complete"}`)}).
		WithText("blocked: review complete")
	f := newAtt2181Fixture(t, scenario)
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	helper := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = helper
	t.Cleanup(helper.release2181)

	starts := make(chan Event, 4)
	firstEnded := make(chan Event, 1)
	release := make(chan struct{})
	var barrier, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	f.al.SetEventSyncTap(func(event Event) {
		if event.Meta.AgentID != testDefaultAgentID {
			return
		}
		if event.Kind == EventKindTurnStart {
			starts <- event
			return
		}
		if p, ok := event.Payload.(TurnEndPayload); event.Kind == EventKindTurnEnd && ok && p.SessionID != "" {
			barrier.Do(func() {
				firstEnded <- event
				<-release
			})
		}
	})
	t.Cleanup(func() { f.al.SetEventSyncTap(nil) })
	t.Cleanup(unblock)

	oneAttempt := 1
	tk := createTaskWithGoal(t, f.al, &task.Task{
		Title: "Prepare the note", Prompt: "Prepare the note", AgentID: testDefaultAgentID,
		WorkspaceID: att2181Workspace, Action: task.ActionLLM, Status: task.StatusNext,
		MaxAttempts: &oneAttempt, Criteria: []task.AcceptanceCriterion{proseCriterion("c1", "The note is ready")},
	}, "The result records the source used for the note")
	require.NoError(t, f.te.ExecuteTask(t.Context(), tk.ID, nil))
	require.Eventually(t, func() bool { return helper.enteredCount() == 1 }, 15*time.Second, 20*time.Millisecond, "D2 release setup: helper never started")
	var end Event
	select {
	case end = <-firstEnded:
	case <-time.After(15 * time.Second):
		t.Fatal("D2 release setup: try one did not end")
	}
	turn, ok := end.Payload.(TurnEndPayload)
	require.True(t, ok)
	runChat := turn.SessionID
	stored, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, stored.Status)
	require.Equal(t, stored.SessionID, runChat)
	first := f.prov.AllRequests()
	require.Len(t, first, 2, "D2 release setup: try one must issue delegate and final requests only")
	for _, req := range first {
		for _, m := range req {
			require.NotContains(t, m.Content, report, "the report cannot precede hand-back")
		}
	}

	helper.release2181()
	var wake bus.InboundMessage
	select {
	case wake = <-f.al.bus.InboundChan():
	case <-time.After(15 * time.Second):
		t.Fatal("D2 release setup: helper emitted no hand-back")
	}
	require.Equal(t, runChat, wake.AsyncTranscriptSessionID)
	require.Equal(t, parentWakeSenderPrefix+"handback", wake.Sender.CanonicalID)
	require.Contains(t, wake.Content, report)
	outcome := wake.Metadata["steer_message_id"]
	require.NotEmpty(t, outcome)
	placed, err := f.al.placeSavedWakeInput(t.Context(), runChat, outcome, testDefaultAgentID)
	require.NoError(t, err)
	require.True(t, placed)
	entries, err := f.al.GetSessionStore().ReadTranscript(runChat)
	require.NoError(t, err)
	var saved int
	for _, entry := range entries {
		if entry.ID == "saved-input-"+outcome && strings.Contains(entry.Content, report) {
			saved++
		}
	}
	require.Equal(t, 1, saved, "D2 release control: the run chat physically contains exactly one saved copy before try two")
	require.Len(t, f.prov.AllRequests(), len(first), "D2 release control: try two could not have started before reading chat")
	t.Log("D2 release control: exactly one saved report in the run chat before try two")

	unblock()
	require.Eventually(t, func() bool { return len(f.prov.AllRequests()) > len(first) }, 15*time.Second, 20*time.Millisecond, "D2 release setup: try two never reached the model")
	var firstStart, secondStart Event
	select {
	case firstStart = <-starts:
	default:
		t.Fatal("D2 release setup: no start for try one")
	}
	select {
	case secondStart = <-starts:
	default:
		t.Fatal("D2 release setup: no start for try two")
	}
	require.NotEmpty(t, end.Meta.TurnID)
	require.Equal(t, end.Meta.TurnID, firstStart.Meta.TurnID)
	require.NotEmpty(t, secondStart.Meta.TurnID)
	require.NotEqual(t, firstStart.Meta.TurnID, secondStart.Meta.TurnID)
	retry, ok := secondStart.Payload.(TurnStartPayload)
	require.True(t, ok)
	require.Equal(t, runChat, retry.SessionID)
	second := f.prov.AllRequests()[len(first)]
	var delivered bool
	for _, m := range second {
		if strings.Contains(m.Content, report) {
			delivered = true
		}
	}
	require.True(t, delivered, "D2 release: saved helper text absent from first model request of try two")
	joinGoalFixtureRuns(t, f.al)
}
