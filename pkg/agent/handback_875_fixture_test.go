package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

const (
	att875InitialAskID = "bash-875-before"
	att875LaunchID     = "delegate-875-launch"
	att875ResumedAskID = "bash-875-resumed"
	att875ResumedText  = "finished after the hand-back"
	// Script accounting: preparatory goal_claim/Ask, delegate, initial final; then the
	// resumed Ask and its final. Extra requests mean a retry leaked.
	att875InitialCalls = 3
	att875TotalCalls   = att875InitialCalls + 2
)

// att875HandBack retains the identities of the REAL delegate and resumed turn.
// Issue #875 needs a new turn caused by this child's final, not a goal retry
// or an earlier Ask refusal. The event tap observes execution; it alters none.
type att875HandBack struct {
	park          *att2181ParkedHelper
	parentID      string
	childID       string
	finalID       string
	initialTurnID string
	resumedTurnID string
	beforeResume  int
	wake          bus.InboundMessage
	mu            sync.Mutex
	events        []Event
}

func (h *att875HandBack) record(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev)
}

func (h *att875HandBack) parentEvents() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Event
	for _, ev := range h.events {
		// A helper's end frame may carry the parent's reporting session.
		// Count the retained parent's own execution, not routed child frames.
		if ev.Meta.AgentID != testDefaultAgentID {
			continue
		}
		switch payload := ev.Payload.(type) {
		case TurnStartPayload:
			if ev.Kind == EventKindTurnStart && payload.SessionID == h.parentID {
				out = append(out, ev)
			}
		case TurnEndPayload:
			if ev.Kind == EventKindTurnEnd && payload.SessionID == h.parentID {
				out = append(out, ev)
			}
		}
	}
	return out
}

// newAtt875HandBackTree completes the initial scheduled run through the real
// goal_claim and Judge path before releasing the helper. The task's own work
// is preparing the helper request: it claims that preparation before launching
// the follow-on helper, so the claim is not made over a live child. The real
// delegate still runs in that initial turn. Joining the executor prevents
// goal-loop retries from consuming the resumed Ask script; releasing the child
// only afterwards makes its final start a fresh turn, not join a live one.
func newAtt875HandBackTree(t *testing.T, title, auditDir string, firstYes bool) (*att2181Fixture, *task.Task, string) {
	t.Helper()
	scenario := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			{ID: "claim-875-prepared", Function: &providers.FunctionCall{Name: "goal_claim",
				Arguments: `{"status":"met","evidence":"Prepared helper request: do the helper part"}`}},
			// The person answers this first card. Neither answer is the
			// automatic refusal expected after the finished run wakes.
			{ID: att875InitialAskID, Function: &providers.FunctionCall{Name: att2181AskTool,
				Arguments: `{"command":"` + att2181AskCommand + `"}`}},
		}).
		WithToolCalls([]providers.ToolCall{{ID: att875LaunchID, Function: &providers.FunctionCall{Name: "delegate",
			Arguments: `{"agent_id":"` + att2181HelperAgent + `","task":"do the helper part"}`}}}).
		WithText("parent launch complete; helper request dispatched").
		WithToolCalls([]providers.ToolCall{{ID: att875ResumedAskID,
			Function: &providers.FunctionCall{Name: att2181AskTool,
				Arguments: `{"command":"` + att2181AskCommand + `"}`}}}).
		WithText(att875ResumedText)
	f := newAtt2181Fixture(t, scenario, func(cfg *config.Config) {
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
	})
	answer := "deny"
	if firstYes {
		answer = "hold"
	}
	f.approver = newAtt2181Approver(answer)
	t.Cleanup(f.approver.release2181)
	f.al.SetToolApprover(f.approver)
	judge := bindMetSoftTierJudge(t, f.al)
	h := &att875HandBack{park: &att2181ParkedHelper{release: make(chan struct{})}}
	f.handback = h
	f.al.SetEventSyncTap(h.record)
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	helperInst.Provider = h.park
	t.Cleanup(h.park.release2181)
	if auditDir != "" {
		// Install before ExecuteTask launches any reader goroutine.
		f.al.auditLogger = newAuditLoggerForCancelTest(t, auditDir)
	}

	oneAttempt := 1
	draft := &task.Task{
		Title: title, Prompt: "dispatch the helper", Description: "issue #875 hand-back fixture",
		AgentID: testDefaultAgentID, Action: task.ActionLLM, Priority: 3,
		WorkspaceID: att2181Workspace, Status: task.StatusNext, MaxAttempts: &oneAttempt,
		// Task-owned goal criteria are supplied at creation, not authored by
		// the session-owned set_goal tool during this run.
		Criteria: []task.AcceptanceCriterion{planProseCriterion("the helper request is prepared")},
	}
	require.NoError(t, json.Unmarshal([]byte(`{"ask_before_approval_steps":true}`), draft))
	tk := createTaskWithGoal(t, f.al, draft, "the helper request is prepared")
	stored, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	requireTaskBoxOn2305(t, stored)
	require.NoError(t, f.te.ExecuteTask(context.Background(), tk.ID, nil))
	if firstYes {
		require.Eventually(t, func() bool { return len(f.approver.recorded()) != 0 },
			15*time.Second, 20*time.Millisecond, "the first Bash must ask before it can run")
		requests := f.approver.recorded()
		require.Len(t, requests, 1)
		require.Equal(t, att875InitialAskID, requests[0].ToolCallID)
		require.Equal(t, f.att2181RunSession(t, tk.ID), requests[0].SessionID)
		require.Zero(t, f.stub.executionCount2181(), "the tool must not run before the first Yes")
		f.approver.release2181() // Yes once, without an allowance.
	}
	require.Eventually(t, func() bool { return h.park.enteredCount() >= 1 },
		15*time.Second, 20*time.Millisecond, "the delegated helper never reached its provider")
	// Join the executor, not merely its intermediate task-status write.
	f.te.wg.Wait()
	h.parentID = f.att2181RunSession(t, tk.ID)
	// Read the identity returned by the real delegate tool, not a guessed
	// child chosen later from whichever completion happened to arrive.
	for _, request := range f.prov.AllRequests() {
		for _, msg := range request {
			if msg.Role == "tool" && msg.ToolCallID == att875LaunchID {
				var launch struct {
					SessionID string `json:"session_id"`
				}
				require.NoError(t, json.Unmarshal([]byte(strings.SplitN(msg.Content, "\n", 2)[0]), &launch))
				h.childID = launch.SessionID
			}
		}
	}
	require.NotEmpty(t, h.childID, "issue #875: real delegate returned no retained child identity")
	child, err := f.al.GetSessionLifecycleStore().Load(h.childID)
	require.NoError(t, err)
	require.Equal(t, h.parentID, child.SteeringSessionID())
	require.Equal(t, att2181HelperAgent, child.AgentID)
	require.NotNil(t, child.Origin)
	require.Equal(t, session.OriginKindDelegate, child.Origin.Kind)
	require.Equal(t, att875LaunchID, child.Origin.CallID)
	h.finalID = fmt.Sprintf("%s:%d:final", h.childID, child.Generation)
	finished, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusDone, finished.Status, "issue #875 setup: initial task must finish normally, without retries")
	require.Equal(t, 0, finished.AttemptCount)
	require.Equal(t, 1, judge.callCount(), "the initial task claim must really be judged once")
	require.Equal(t, att875InitialCalls, f.prov.CallCount(), "issue #875: task retries consumed the post-hand-back Ask early")
	require.Len(t, f.prov.AllRequests(), att875InitialCalls, "no provider-exhaustion retry may hide in the initial run")
	initial := h.parentEvents()
	require.Len(t, initial, 2, "issue #875: initial parent must have exactly one start and one end")
	require.Equal(t, EventKindTurnStart, initial[0].Kind)
	require.Equal(t, EventKindTurnEnd, initial[1].Kind)
	initialEnd, ok := initial[1].Payload.(TurnEndPayload)
	require.True(t, ok, "issue #875: initial parent end must carry a TurnEnd payload")
	require.Equal(t, TurnEndStatusCompleted, initialEnd.Status)
	h.initialTurnID = initial[0].Meta.TurnID
	require.NotEmpty(t, h.initialTurnID)
	require.Equal(t, h.initialTurnID, initial[1].Meta.TurnID)
	requests := f.approver.recorded()
	require.Len(t, requests, 1, "the first turn must raise exactly one approval for the checked task")
	require.Equal(t, h.parentID, requests[0].SessionID)
	require.Equal(t, h.initialTurnID, requests[0].TurnID)
	require.Equal(t, att875InitialAskID, requests[0].ToolCallID)
	require.Equal(t, att2181AskTool, requests[0].ToolName)
	if firstYes {
		require.Equal(t, 1, f.stub.executionCount2181(), "the first Yes lets exactly one Bash execute")
		result, seen := handbackToolReceipt2305(f.prov, att875InitialAskID)
		require.True(t, seen, "the first approved result reaches the model")
		require.Equal(t, "bash stub executed", result)
	} else {
		denial := requireHandBackBashRefused2305(t, f.prov, att875InitialAskID)
		require.Equal(t, "user", denial["reason"], "the first refusal must be the person's No")
		require.False(t, f.stub.wasCalled2181(), "Bash must not execute after the first No")
	}
	return f, tk, h.parentID
}

func (f *att2181Fixture) awaitAtt875Final(t *testing.T) {
	t.Helper()
	h := f.handback
	h.park.release2181()
	select {
	case h.wake = <-f.al.bus.InboundChan():
	case <-time.After(15 * time.Second):
		t.Fatal("issue #875: real helper final hand-back missing for retained child and parent")
	}
	require.Equal(t, "system", h.wake.Channel)
	require.Equal(t, parentWakeSenderPrefix+"handback", h.wake.Sender.CanonicalID,
		"issue #875: real helper final hand-back required, not a task-loop wake")
	require.Equal(t, h.parentID, h.wake.AsyncTranscriptSessionID, "hand-back must resume the retained parent")
	require.Equal(t, testDefaultAgentID, h.wake.AsyncOriginAgentID)
	require.Equal(t, h.finalID, h.wake.Metadata["steer_message_id"], "hand-back must name the retained child's final")
	messages, _, more, err := f.al.GetMessageInboxStore().Drain(h.parentID, h.childID, "", 10)
	require.NoError(t, err)
	require.False(t, more)
	require.Len(t, messages, 1, "issue #875: real helper final hand-back must be in the parent's inbox")
	final, err := messages[0].AsSessionMessageHandback()
	require.NoError(t, err)
	require.Equal(t, generated.SessionMessageHandbackModeFinal, final.Mode)
	require.Equal(t, h.childID, final.SessionId)
	require.Equal(t, h.finalID, final.MessageId)
	require.Equal(t, att2181HelperAgent, final.SenderIdentity)
	require.Equal(t, "helper part done", final.ResultSoFar)
}

func (f *att2181Fixture) driveAtt875HandBack(t *testing.T) {
	t.Helper()
	h := f.handback
	require.NotNil(t, h)
	h.beforeResume = len(f.prov.AllRequests())
	require.Equal(t, att875InitialCalls, h.beforeResume, "issue #875: post-hand-back Ask must not be consumed before release")
	f.awaitAtt875Final(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	response, err := f.al.processSystemMessage(ctx, h.wake)
	require.NoError(t, err, "the parent's post-hand-back turn failed: %v", err)
	require.Equal(t, att875ResumedText, response, "issue #875: the actual resumed turn must return a healthy final")
	require.Equal(t, att875TotalCalls, f.prov.CallCount(), "the parent's post-hand-back turn must consume exactly its Ask and final responses")
	require.Len(t, f.prov.AllRequests(), att875TotalCalls, "a provider-exhaustion error is not a healthy resumed turn")
	require.Zero(t, f.prov.Remaining())
	events := h.parentEvents()
	require.Len(t, events, 4, "issue #875: hand-back must start and finish one fresh parent turn")
	require.Equal(t, EventKindTurnStart, events[2].Kind)
	require.Equal(t, EventKindTurnEnd, events[3].Kind)
	h.resumedTurnID = events[2].Meta.TurnID
	require.NotEmpty(t, h.resumedTurnID)
	require.NotEqual(t, h.initialTurnID, h.resumedTurnID)
	require.Equal(t, h.resumedTurnID, events[3].Meta.TurnID)
	resumedEnd, ok := events[3].Payload.(TurnEndPayload)
	require.True(t, ok, "issue #875: resumed parent end must carry a TurnEnd payload")
	require.Equal(t, TurnEndStatusCompleted, resumedEnd.Status,
		"issue #875: resumed parent turn must complete, not end on an exhausted script or error")
	requireHandBackBashRefused2305(t, f.prov, att875ResumedAskID)
	t.Logf("issue #875: hand-back child=%s parent=%s final=%s resumed_turn=%s completed", h.childID, h.parentID, h.finalID, h.resumedTurnID)
}

func requireHandBackBashRefused2305(t *testing.T, prov *testutil.ScenarioProvider, callID string) map[string]any {
	t.Helper()
	payload, seen := handbackToolReceipt2305(prov, callID)
	require.True(t, seen, "the refusal for %s must reach the model", callID)
	var denial map[string]any
	require.NoError(t, json.Unmarshal([]byte(payload), &denial))
	require.Equal(t, "permission_denied", denial["error"], "the result for %s must be a refusal", callID)
	require.Equal(t, att2181AskTool, denial["tool"])
	return denial
}
