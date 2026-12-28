//go:build goolm && stdjson

package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func taskSkillAnswers2305(t *testing.T, run func(*testing.T, bool)) {
	t.Helper()
	t.Run("no", func(t *testing.T) { run(t, false) })
	t.Run("yes", func(t *testing.T) { run(t, true) })
}

// E1 runs in the existing Dataset D1 matrix, with independent Yes and No fixtures.
func checkTaskSkillLoad2305(t *testing.T, row epRow, yes bool) {
	t.Helper()
	w := newEPWorld(t, row, epOptions{skillCall: true, unattended: true})
	a := newTaskApprovalAnswers2305(t)
	w.al.SetToolApprover(a)
	tk := createCheckedAgentTask2305(t, w.al, epAgent, testHarnessWorkspaceMembershipID, "Load "+w.slug+".")
	require.NoError(t, GetTaskExecutor(w.al).ExecuteTask(t.Context(), tk.ID, nil))
	req := awaitTaskApprovalRequest2305(t, a)
	current, err := GetTaskStore(w.al).Get(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, current.SessionID)
	meta, err := w.al.GetSessionStore().GetMeta(current.SessionID)
	require.NoError(t, err)
	require.Equal(t, tk.ID, meta.TaskID, "the checked task owns this run chat")
	assertTaskSkillRequest2305(t, req, row, current.SessionID, w.slug)
	require.Equal(t, epCallID, req.ToolCallID)
	_, delivered := w.toolResult(epCallID)
	require.False(t, delivered, "the Skill call still waits")
	require.NotContains(t, w.allRequestText(), epSentinel)
	require.Empty(t, loadedTaskSkillRows2305(w), "there is no load before an answer")
	req.answer <- yes
	require.Eventually(t, func() bool { _, reached := w.toolResult(epCallID); return reached }, 15*time.Second, 20*time.Millisecond, "the answer reaches the original model")
	waitForUnattendedRunEnd(t, w.al, tk.ID)
	requests := w.provider.AllRequests()
	require.GreaterOrEqual(t, len(requests), 2)
	var results []providers.Message
	for _, msg := range requests[1] {
		if msg.Role == "tool" {
			results = append(results, msg)
		}
	}
	require.Len(t, results, 1, "one result for the one Skill call")
	require.Equal(t, epCallID, results[0].ToolCallID)
	if yes {
		require.Contains(t, results[0].Content, epSentinel)
		require.Len(t, loadedTaskSkillRows2305(w), 1)
	} else {
		require.NotContains(t, results[0].Content, epSentinel)
		require.NotContains(t, w.allRequestText(), epSentinel)
		require.Empty(t, loadedTaskSkillRows2305(w), "No leaves the skill unloaded")
	}
	require.Empty(t, a.requests, "exactly one card for the original load")
}

// E5 starts at a real task's model tool call, not with a hand-set task attendance flag.
func checkTaskSkillDelegation2305(t *testing.T, row epRow, yes bool) {
	t.Helper()
	const callID = "delegate-notes"
	const work = "Prepare the assigned note as a helper."
	w := newEPWorld(t, row, epOptions{unattended: true})
	w.al.SetSteerSessionLauncher(NewSteerLauncher(w.al))
	wireSteerCompletionDeps(t, w.al)
	a := newTaskApprovalAnswers2305(t)
	w.al.SetToolApprover(a)
	inst, ok := w.al.GetRegistry().GetAgent(epAgent)
	require.True(t, ok)
	args, err := json.Marshal(map[string]string{"agent_id": epAgent, "task": work, "requested_skill": w.slug})
	require.NoError(t, err)
	w.provider = testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall(callID, "delegate", string(args))}).
		WithText("The note is ready.").
		WithText("The note is ready.")
	inst.Provider = w.provider
	require.Zero(t, epSteeredRecords(t, w.al))
	tk := createCheckedAgentTask2305(t, w.al, epAgent, testHarnessWorkspaceMembershipID, "Delegate the skill work")
	require.NoError(t, GetTaskExecutor(w.al).ExecuteTask(t.Context(), tk.ID, nil))
	var pending taskApprovalRequest2305
	if row.want == "ask_pending" {
		require.Eventually(t, func() bool {
			_, returned := w.toolResult(callID)
			return len(a.requests) != 0 || returned
		}, 15*time.Second, 20*time.Millisecond, "the checked task's delegate call must raise a card")
		result, returned := w.toolResult(callID)
		require.False(t, returned, "delegate must wait for an answer, not return %q", result)
		pending = awaitTaskApprovalRequest2305(t, a)
	}
	var root string
	require.Eventually(t, func() bool {
		stored, err := GetTaskStore(w.al).Get(tk.ID)
		if err != nil {
			return false
		}
		root = stored.SessionID
		return root != ""
	}, 5*time.Second, 20*time.Millisecond, "the store binds the real run chat")
	if row.want == "ask_pending" {
		assertTaskSkillRequest2305(t, pending, row, root, w.slug)
		require.Zero(t, countTaskSkillChildren2305(t, w, root), "no helper exists while the approval is open")
		require.NotContains(t, w.allRequestText(), epSentinel)
		require.Empty(t, loadedTaskSkillRows2305(w))
		pending.answer <- yes
	}
	require.Eventually(t, func() bool { _, reached := w.toolResult(callID); return reached }, 15*time.Second, 20*time.Millisecond, "the original caller receives the delegate result")
	result, _ := w.toolResult(callID)
	if yes {
		var launch generated.DelegateSessionResponse
		require.NoError(t, json.Unmarshal([]byte(strings.SplitN(result, "\n", 2)[0]), &launch))
		require.NotEmpty(t, launch.SessionId)
		child, err := w.al.GetSessionLifecycleStore().Load(launch.SessionId)
		require.NoError(t, err)
		require.Equal(t, root, child.SteeringSessionID())
		require.NotNil(t, child.Origin)
		require.Equal(t, callID, child.Origin.CallID)
		require.Eventually(t, func() bool { return taskSkillReachedHelper2305(w, work) }, 15*time.Second, 20*time.Millisecond, "the helper's own first turn receives the instructions")
		require.Equal(t, 1, countTaskSkillChildren2305(t, w, root))
		require.Len(t, loadedTaskSkillRows2305(w), 1)
	} else {
		require.Contains(t, result, w.slug, "the refusal names the skill")
		require.Zero(t, countTaskSkillChildren2305(t, w, root), "No leaves no helper")
		require.NotContains(t, w.allRequestText(), epSentinel)
		require.Empty(t, loadedTaskSkillRows2305(w))
	}
	require.Empty(t, a.requests, "exactly one card for Ask; none for Allow")
}

func countTaskSkillChildren2305(t *testing.T, w *epWorld, root string) int {
	t.Helper()
	// The task root can itself be launched by the task executor, so count
	// children of the observed run, not all steering records in the store.
	require.NotEmpty(t, root)
	children, err := w.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: root})
	require.NoError(t, err)
	return len(children)
}

func taskSkillReachedHelper2305(w *epWorld, work string) bool {
	for _, request := range w.provider.AllRequests() {
		for _, message := range request {
			if message.Role == "user" && strings.HasPrefix(message.Content, work) && strings.Contains(message.Content, epSentinel) {
				return true
			}
		}
	}
	return false
}

// This is the legacy launcher-level no-person control, not a heartbeat scheduler test.
func checkNoPersonSkillDelegation2305(t *testing.T, row epRow, yes bool) {
	t.Helper()
	w := newEPWorld(t, row, epOptions{})
	d := newEPDelegation(t, w, false)
	d.root = newTestSteeringSessionOwnedBy(t, w.al, testHarnessWorkspaceMembershipID, epAgent)
	d.ctx = tools.WithAutoDenyAsk(d.ctx, true)
	res, err := d.launch(w.slug)
	if yes {
		require.NoError(t, err)
		require.NotEmpty(t, res.SessionID)
		require.Equal(t, 1, epSteeredRecords(t, w.al))
		rec, loadErr := w.al.GetSessionLifecycleStore().Load(res.SessionID)
		require.NoError(t, loadErr)
		require.True(t, rec.Unattended, "the no-person control carries the stored mark")
		require.NoError(t, d.runChild(res))
		require.Contains(t, w.allRequestText(), epSentinel)
	} else {
		require.ErrorContains(t, err, w.slug, "the refusal names the skill")
		require.Equal(t, steer.LaunchResult{}, res)
		require.Zero(t, epSteeredRecords(t, w.al), "the refusal creates no helper")
		require.NotContains(t, w.allRequestText(), epSentinel)
		require.Empty(t, loadedTaskSkillRows2305(w))
	}
	require.Empty(t, w.approver.requests(), "the no-person setup raises no card")
}

func assertTaskSkillRequest2305(t *testing.T, req taskApprovalRequest2305, row epRow, root, slug string) {
	t.Helper()
	require.Equal(t, root, req.SessionID, "the request belongs to the task's run chat")
	require.Equal(t, "Skill", req.ToolName)
	require.Equal(t, slug, req.Args["name"])
	require.Equal(t, row.openChecks(), epOpenChecks(t, req.PolicyApprovalReq))
}

func loadedTaskSkillRows2305(w *epWorld) []map[string]any {
	var matching []map[string]any
	for _, row := range w.loadRows() {
		details, _ := row["details"].(map[string]any)
		if details["slug"] == w.slug && details["outcome"] == string(audit.SkillCallOutcomeLoaded) {
			matching = append(matching, row)
		}
	}
	return matching
}
