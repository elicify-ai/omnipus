package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// S-35: the real /loop parser and scheduler reach the asking action; only
// model/clock and an unexpected-card recorder are at the process boundary.
func TestAskStaysRefused_LoopTick(t *testing.T) {
	const agentID, victimID = "native-agent", "s35-loop-probe"
	model := testutil.NewScenario().WithToolCall("delete_task", `{"task_id":"s35-loop-probe"}`).WithText("Loop probe finished.")
	al, _ := newGoalLoopTestLoop(t, model, func(cfg *config.Config) {
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
		everyToolFull(cfg)
	})
	inst, ok := al.GetRegistry().GetAgent(agentID)
	require.True(t, ok)
	_, ok = inst.Tools.Get("delete_task")
	require.True(t, ok, "the real asking action is registered")
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	store, sid := newGoalTestSession(t, al, agentID)
	wsID := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(sid, session.MetaPatch{WorkspaceID: &wsID}))
	tasks := GetTaskStore(al)
	require.NoError(t, tasks.CreateByAgent(&task.Task{ID: victimID, Title: "Disposable loop target", Action: task.ActionLLM, AgentID: agentID, WorkspaceID: wsID}, agentID))
	ls, clk := newLoopSchedulerForTest(t, al)
	al.SetLoopScheduler(ls)
	opts := processOptions{TranscriptStore: store, TranscriptSessionID: sid, Channel: "webchat", ChatID: "c1", SessionKey: "sk1", UserInitiated: true}
	matched, handled, reply := al.applyLoopCommandPrompt(context.Background(), bus.InboundMessage{Content: "/loop every 5m try the disposable task action", UserInitiated: true}, inst, &opts)
	require.True(t, matched && handled)
	require.Contains(t, reply, "Loop started")
	require.Empty(t, model.AllRequests(), "the destructive action must come from the tick, not initial setup")
	clk.Advance(5 * time.Minute)
	ls.RunDueJobs(clk.Now())
	ls.WaitForLane()
	meta, err := store.GetMeta(sid)
	require.NoError(t, err)
	require.EqualValues(t, 1, meta.LoopRunCount)
	requests := model.AllRequests()
	require.Len(t, requests, 2, "the tick finishes and returns its refusal to the model")
	var denials []gen.PermissionDenied
	for _, msg := range requests[1] {
		if msg.Role == "tool" {
			var denial gen.PermissionDenied
			require.NoError(t, json.Unmarshal([]byte(msg.Content), &denial))
			denials = append(denials, denial)
		}
	}
	require.Len(t, denials, 1)
	require.Equal(t, "permission_denied", denials[0].Error)
	require.Equal(t, "delete_task", denials[0].Tool)
	require.Equal(t, "auto-denied: ask-policy tool not allowed in a headless scheduled run", denials[0].Reason)
	_, err = tasks.Get(victimID)
	require.NoError(t, err, "the refused loop action leaves the target intact")
	require.Empty(t, approver.requests(), "the tick never attempts to ask a person")
}
