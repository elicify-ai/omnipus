package agent

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	train3RunningContinuationCallID = "continuation-tool-request"
	train3RunningContinuationReply  = "done with the tool"
)

func train3RunningTaskContinuation2305(t *testing.T) (*AgentLoop, string) {
	t.Helper()
	const preparation = "Prepare the first step"
	const initialReply = "The first step is prepared."
	prov := testutil.NewScenario().
		WithToolCall("goal_claim", `{"status":"met","evidence":"The first step is prepared"}`).
		WithText(initialReply).
		WithToolCalls([]providers.ToolCall{autoToolCall(train3RunningContinuationCallID, "dangerous_tool", `{}`)}).
		WithText(train3RunningContinuationReply)
	f := newAtt2181Fixture(t, prov, func(cfg *config.Config) {
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
		offerToolLevels(cfg, "dangerous_tool")
	})
	worker, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	stub := &dangerousStubTool{}
	worker.Tools.Register(stub)
	policy := worker.LoadToolPolicy()
	global := make(map[string]config.ToolPolicy, len(policy.GlobalPolicies)+1)
	for name, value := range policy.GlobalPolicies {
		global[name] = value
	}
	global[stub.Name()] = config.ToolPolicyAsk
	worker.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: global, Policies: policy.Policies})

	judge := bindMetSoftTierJudge(t, f.al)
	judgeInst, ok := f.al.GetRegistry().GetAgent(string(coreagent.IDJudge))
	require.True(t, ok)
	gate := &taskHandbackJudge2305{LLMProvider: judge, started: make(chan struct{}, 1), release: make(chan struct{})}
	judgeInst.Provider = gate
	t.Cleanup(gate.allow)
	answers := newTaskApprovalAnswers2305(t)
	f.al.SetToolApprover(answers)
	one := 1
	tk := createTaskWithGoal(t, f.al, &task.Task{
		Title: preparation, Prompt: preparation, AgentID: testDefaultAgentID, WorkspaceID: att2181Workspace,
		Action: task.ActionLLM, Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{proseCriterion("c1", preparation)},
	}, preparation)
	require.NoError(t, f.te.ExecuteTask(t.Context(), tk.ID, nil))
	select {
	case <-gate.started:
	case <-time.After(15 * time.Second):
		t.Fatal("the real task's first turn did not reach its Judge")
	}
	runChat := f.att2181RunSession(t, tk.ID)
	meta, err := f.al.GetSessionStore().GetMeta(runChat)
	require.NoError(t, err)
	require.Equal(t, tk.ID, meta.TaskID, "the executor's chat belongs to the stored task")
	require.Equal(t, 2, prov.CallCount(), "the worker completed its first turn, not the continuation")
	requireTrain3ContinuationTaskInProgress2305(t, f, tk.ID, runChat)

	driveTrain3RunningContinuation2305(t, f, runChat, stub, answers)
	requireTrain3ContinuationTaskInProgress2305(t, f, tk.ID, runChat)
	gate.allow()
	return f.al, runChat
}

func requireTrain3ContinuationTaskInProgress2305(t *testing.T, f *att2181Fixture, taskID, runChat string) {
	t.Helper()
	stored, err := f.tasks.Get(taskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, stored.Status, "the continuation uses a running task, not a finished task or a missing ID")
	require.Equal(t, runChat, stored.SessionID)
}

func driveTrain3RunningContinuation2305(t *testing.T, f *att2181Fixture, runChat string, stub *dangerousStubTool, answers *taskApprovalAnswers2305) {
	t.Helper()
	scope := "agent:" + testDefaultAgentID + ":session:" + runChat
	_, _, err := f.al.enqueueSteeringMessageEntry(scope, testDefaultAgentID,
		providers.Message{Role: "user", Content: "please use dangerous_tool"}, "", "")
	require.NoError(t, err)
	type outcome struct {
		text string
		err  error
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan outcome, 1)
	settled := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-settled:
		case <-time.After(5 * time.Second):
			t.Error("the continuation did not settle during cleanup")
		}
	})
	go func() {
		defer close(settled)
		text, err := f.al.Continue(ctx, scope, "webchat", "webchat:"+runChat, att2181Workspace)
		done <- outcome{text: text, err: err}
	}()

	var card taskApprovalRequest2305
	select {
	case card = <-answers.requests:
	case early := <-done:
		t.Fatalf("the real task continuation ended without an approval card: reply=%q error=%v", early.text, early.err)
	case <-time.After(15 * time.Second):
		t.Fatal("the real task continuation did not ask in the run chat")
	}
	require.Equal(t, runChat, card.SessionID, "the approval belongs to the task's own chat")
	require.Equal(t, stub.Name(), card.ToolName)
	require.Equal(t, train3RunningContinuationCallID, card.ToolCallID)
	require.NotEmpty(t, card.TurnID)
	require.False(t, stub.wasCalled.Load(), "the pending call must not execute before Yes")
	card.answer <- true
	select {
	case result := <-done:
		require.NoError(t, result.err)
		require.Equal(t, train3RunningContinuationReply, result.text)
	case <-time.After(15 * time.Second):
		t.Fatal("the real task continuation did not finish after Yes")
	}
	require.True(t, stub.wasCalled.Load(), "the approved call executes")
	require.Empty(t, answers.requests, "exactly one card for the continuation")
}
