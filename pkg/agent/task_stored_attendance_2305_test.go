package agent

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// The missing-task cases and the ordinary revival controls remain in the base suite.
func TestTaskHelper_StoredAttendanceFollowsActiveRun(t *testing.T) {
	for _, next := range []string{"person-revive", "person-steer"} {
		t.Run(next, func(t *testing.T) {
			checkTaskHelperStoredAttendance2305(t, next)
		})
	}
}

func createCheckedAgentTask2305(t *testing.T, al *AgentLoop, agentID, wsID, title string) *task.Task {
	t.Helper()
	one := 1
	tk := &task.Task{Title: title, Prompt: title, AgentID: agentID, WorkspaceID: wsID,
		Action: task.ActionLLM, Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{proseCriterion("c1", title)}}
	require.NoError(t, json.Unmarshal([]byte(`{"ask_before_approval_steps":true}`), tk))
	stored := createTaskWithGoal(t, al, tk, title)
	requireTaskBoxOn2305(t, stored)
	return stored
}

func requireTaskBoxOn2305(t *testing.T, stored *task.Task) {
	t.Helper()
	body, err := json.Marshal(stored)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	got, found := fields["ask_before_approval_steps"]
	if !found {
		t.Fatal("BLOCKED: stored ask_before_approval_steps not implemented — required by #2305 §3 and FR-012")
	}
	require.Equal(t, "true", string(got), "the task's own box remains on")
}

type taskApprovalRequest2305 struct {
	PolicyApprovalReq
	answer chan bool
}

type taskApprovalAnswers2305 struct {
	requests chan taskApprovalRequest2305
	end      chan struct{}
	stop     sync.Once
}

func newTaskApprovalAnswers2305(t *testing.T) *taskApprovalAnswers2305 {
	t.Helper()
	a := &taskApprovalAnswers2305{requests: make(chan taskApprovalRequest2305, 8), end: make(chan struct{})}
	t.Cleanup(func() { a.stop.Do(func() { close(a.end) }) })
	return a
}

func (a *taskApprovalAnswers2305) RequestApproval(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
	pending := taskApprovalRequest2305{PolicyApprovalReq: req, answer: make(chan bool, 1)}
	select {
	case a.requests <- pending:
	case <-ctx.Done():
		return false, "cancel", false
	case <-a.end:
		return false, "cancel", false
	}
	select {
	case yes := <-pending.answer:
		if yes {
			return true, "", false
		}
		return false, "user", false
	case <-ctx.Done():
		return false, "cancel", false
	case <-a.end:
		return false, "cancel", false
	}
}

func awaitTaskApprovalRequest2305(t *testing.T, a *taskApprovalAnswers2305) taskApprovalRequest2305 {
	t.Helper()
	select {
	case req := <-a.requests:
		return req
	case <-time.After(15 * time.Second):
		t.Fatal("the checked task did not raise its approval")
		return taskApprovalRequest2305{}
	}
}

func answerTaskHelperWrite2305(t *testing.T, f *att2181Fixture, a *taskApprovalAnswers2305, root, helperID, callID, dir, text string) {
	t.Helper()
	req := awaitTaskApprovalRequest2305(t, a)
	require.Equal(t, callID, req.ToolCallID)
	require.Equal(t, "write_file", req.ToolName)
	require.Equal(t, att2181HelperAgent, req.AgentID)
	if req.SessionID != root {
		require.Equal(t, helperID, req.SessionID, "the only alternate acting session is this helper")
		meta, err := f.al.GetSessionStore().GetMeta(req.SessionID)
		require.NoError(t, err)
		require.Equal(t, root, meta.ParentSessionID, "the approval's routing chain ends at the task run")
	}
	path := filepath.Join(dir, callID+".txt")
	_, err := os.Lstat(path)
	require.ErrorIs(t, err, fs.ErrNotExist, "no write before approval")
	req.answer <- true
	require.Eventually(t, func() bool {
		got, err := os.ReadFile(path)
		return err == nil && string(got) == text
	}, 5*time.Second, 20*time.Millisecond, "the approved helper writes the exact note")
}

func checkTaskHelperStoredAttendance2305(t *testing.T, next string) {
	t.Helper()
	child := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("first-note", "write_file", `{"path":"first-note.txt","content":"first note"}`)}).
		WithText("first round complete").
		WithToolCalls([]providers.ToolCall{autoToolCall("second-note", "write_file", `{"path":"second-note.txt","content":"second note"}`)}).
		WithText("second round complete")
	f := newAtt2181Fixture(t, testutil.NewScenario())
	parent, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	park := &att2181ParkedHelper{release: make(chan struct{})}
	parent.Provider = park
	t.Cleanup(park.release2181)
	worker, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	worker.Provider = child
	policy := worker.LoadToolPolicy()
	global := make(map[string]config.ToolPolicy, len(policy.GlobalPolicies))
	for name, value := range policy.GlobalPolicies {
		global[name] = value
	}
	global["write_file"] = config.ToolPolicyAsk
	worker.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: global, Policies: policy.Policies})

	answers := newTaskApprovalAnswers2305(t)
	f.al.SetToolApprover(answers)
	tk := createCheckedAgentTask2305(t, f.al, testDefaultAgentID, att2181Workspace, "Prepare two notes")
	require.NoError(t, f.te.ExecuteTask(t.Context(), tk.ID, nil))
	require.Eventually(t, func() bool { return park.enteredCount() == 1 }, 15*time.Second, 20*time.Millisecond, "the real parent task must be active")
	root := f.att2181RunSession(t, tk.ID)
	meta, err := f.al.GetSessionStore().GetMeta(root)
	require.NoError(t, err)
	require.Equal(t, tk.ID, meta.TaskID)
	launcher := NewSteerLauncher(f.al)
	ctx := tools.WithRunningTaskID(t.Context(), tk.ID)
	ctx = tools.WithTranscriptSessionID(ctx, root)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	launch, err := launcher.Launch(ctx, steer.LaunchRequest{SteeringSessionID: root,
		TargetAgentID: att2181HelperAgent, Task: "Prepare the first note", Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "notes-helper"}})
	require.NoError(t, err)
	lifecycle := f.al.GetSessionLifecycleStore()
	require.NoError(t, lifecycle.Mutate(launch.SessionID, func(r *session.LifecycleRecord) error {
		r.Unattended = true // The helper was stored with this mark before the new rule.
		return nil
	}))
	work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	_, err = launcher.Dispatch(t.Context(), launch.SessionID, launch.Generation)
	require.NoError(t, err)
	answerTaskHelperWrite2305(t, f, answers, root, launch.SessionID, "first-note", work, "first note")
	first := waitForGeneration(t, f.al, launch.SessionID, launch.Generation)
	require.Equal(t, launch.Generation, first.Generation)
	require.True(t, first.Unattended, "the original stored mark is retained")

	switch next {
	case "person-revive":
		gen, reviveErr := f.al.steerCanceller().Revive(t.Context(), first.SessionID, steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person"})
		require.NoError(t, reviveErr)
		require.Equal(t, first.Generation+1, gen)
		_, err = launcher.Dispatch(t.Context(), first.SessionID, gen)
		require.NoError(t, err)
	case "person-steer":
		items := []steeringQueueItem{{message: providers.Message{Role: "user", Content: "Prepare the second note"}, correlationID: "second-note-request"}}
		require.NoError(t, f.al.processFinishingItems(t.Context(), first, nil, items, true))
	}
	answerTaskHelperWrite2305(t, f, answers, root, launch.SessionID, "second-note", work, "second note")
	second := waitForGeneration(t, f.al, first.SessionID, first.Generation+1)
	require.Equal(t, first.Generation+1, second.Generation, "the person starts a real new helper round")
	require.True(t, second.Unattended, "the next round does not clear the stored mark")
	require.Equal(t, 4, child.CallCount())
	require.Empty(t, answers.requests, "exactly one card per helper round")
	stored, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, stored.Status, "both rounds occurred while the real task was active")
	requireTaskBoxOn2305(t, stored)
}
