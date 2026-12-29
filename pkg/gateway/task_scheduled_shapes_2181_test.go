package gateway

// #2305 §10: four real scheduled task routes. Each asks in the task run chat.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// The CA rulings' fixed refusal texts, spelled out here rather than read from
// the implementation's constants (tool_denial.go::autoDenyTaskPlanReason and
// the denial table): the oracle comes from the CA 06:35Z/06:37Z/06:40Z
// rulings, so an implementation that drops or rewords the row fails these
// tests instead of silently changing with it.

// startScheduled2181 dispatches the task the way the scheduler does — the
// real TaskExecutor.ExecuteTask entry (RunKindScheduled), the same dispatch
// the scheduled AskTool pair uses — and pins the scheduled kind on the run
// record before any oracle runs (the kind assert is the oracle; the bounded
// wait is not an absence oracle).
func startScheduled2181(t *testing.T, h *l11263Harness, created gen.Task) string {
	t.Helper()
	require.NoError(t, h.api.taskExecutor.ExecuteTask(context.Background(), created.Id, nil),
		"the scheduler dispatch entry must accept the task")
	var runKind task.RunKind
	require.Eventually(t, func() bool {
		runs, err := agent.GetTaskStore(h.api.agentLoop).ListRuns(created.Id)
		if err != nil || len(runs) == 0 {
			return false
		}
		runKind = runs[0].Kind
		return true
	}, 10*time.Second, 20*time.Millisecond, "the scheduled start must open a run")
	require.Equal(t, task.RunKindScheduled, runKind,
		"the scheduled variant must be started by the real scheduler dispatch entry (RunKindScheduled), not a faked kind")
	return h.awaitTaskRunSession(t, created.Id)
}

// countingApprover2181 wraps the harness's real policy approver and counts
// consultations — the D-08 instrument: under the unattended refusal an ask is
// decided before any approver is consulted, so the count must stay zero.
type countingApprover2181 struct {
	inner agent.PolicyApprover
	mu    sync.Mutex
	calls int
}

func (c *countingApprover2181) RequestApproval(ctx context.Context, req agent.PolicyApprovalReq) (bool, string, bool) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return c.inner.RequestApproval(ctx, req)
}

func (c *countingApprover2181) requireOneCall(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.Equal(t, 1, c.calls, "one call reaches the real policy approver")
}

// installCountingApprover2181 re-installs the harness's approver wrapped in a
// call counter. Policy, registry and settlement stay the real production
// stack; only the observation is added.
func installCountingApprover2181(t *testing.T, h *l11263Harness) *countingApprover2181 {
	t.Helper()
	counting := &countingApprover2181{inner: newPolicyApproverAdapter(h.reg, h.ws)}
	h.api.agentLoop.SetToolApprover(counting)
	return counting
}

// A scheduled MAIN child asks in its real run chat.
func TestScheduledTask2181_MainMode_AsksInRunChat(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	counting := installCountingApprover2181(t, h)
	created := h.createCheckedTask2305(t)
	runSession := startScheduled2181(t, h, created)
	meta, err := h.api.agentLoop.GetSessionStore().GetMeta(runSession)
	require.NoError(t, err)
	mainID, err := session.MainSessionID(testHarnessWorkspaceMembershipID, l11263Agent)
	require.NoError(t, err)
	require.Equal(t, mainID, meta.ParentSessionID,
		"must drive the real MAIN child branch, not another isolated run")
	entry := h.approveTaskWrite2305(t, created.Id, runSession)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireWrittenTaskProbe2305(t, worker, entry)
	counting.requireOneCall(t)
}

// The nested leaf acts; the root task chat owns the card.
func TestScheduledTask2181_NestedHelpers_LeafAsksInRunChat(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Middle), l11263Claim())
	root.steps[1].wait = gate.ch
	middle := l11263Script(l11263Delegate(l11263Leaf), l11263Call("report-child", "message_parent", map[string]any{"kind": "progress", "text": "child probe observed"}))
	middle.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{
		l11263Agent: root, l11263Middle: middle, l11263Leaf: leaf,
	})
	counting := installCountingApprover2181(t, h)
	t.Cleanup(gate.release)
	created := h.createCheckedTask2305(t)
	runSession := startScheduled2181(t, h, created)
	awaitL11263Receipt2305(t, root, "delegate-"+l11263Middle)
	awaitL11263Receipt2305(t, middle, "delegate-"+l11263Leaf)
	h.requireTaskOrigin(t, runSession)
	middleID := l11263DelegateSession(t, root, l11263Middle)
	leafID := l11263DelegateSession(t, middle, l11263Leaf)
	h.requireParent(t, middleID, runSession)
	h.requireParent(t, leafID, middleID)
	entry := h.awaitOneAskApproval(t)
	require.Equal(t, leafID, entry.SessionID, "the nested leaf made the call")
	h.approvePendingTaskWrite2305(t, created.Id, runSession, entry)
	h.requireWrittenTaskProbe2305(t, leaf, entry)
	h.awaitHelperTerminal(t, leafID)
	// The middle (and the gated root claim behind it) is parked on THIS gate —
	// release before awaiting their settlement, exactly as the person-run
	// nested-helpers test orders it; awaiting the middle before release would
	// deadlock the fixture, not prove a product fact.
	gate.release()
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID, "the parent finishes the same run after the leaf's approval")
	h.awaitHelperTerminal(t, middleID)
	h.requireOneApprovalEntryTotal(t)
	counting.requireOneCall(t)
}

// Auto leaves this destructive action to the person. A No preserves the victim.
func TestScheduledTask2181_AutoOnAskList_NoPreservesVictim(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
	})
	counting := installCountingApprover2181(t, h)
	t.Cleanup(gate.release)
	victim := h.createTask(t, "")
	worker.steps = []l11263ModelStep{
		{call: l11263Call("ask-list", "delete_task", map[string]any{"task_id": victim.Id}), wait: gate.ch},
		{call: l11263Claim()},
	}
	created := h.createTask(t, "")
	runSession := startScheduled2181(t, h, created)
	gate.release()
	entry := h.awaitOneAskApprovalFor(t, "delete_task")
	require.Equal(t, victim.Id, entry.Args["task_id"])
	h.requireApprovalFrameTargets(t, entry, runSession, "the scheduled run owns the card")
	h.requireActiveTaskCard2305(t, created.Id)
	_, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "the victim remains until an answer")
	h.answerApproval(t, entry, ApprovalActionDeny)
	result := awaitL11263Receipt2305(t, worker, "ask-list")
	require.Contains(t, result, "permission_denied")
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID, "No lets the same run continue")
	h.requireTaskOrigin(t, runSession)
	preserved, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "No prevents deletion")
	require.Equal(t, victim.Id, preserved.ID)
	h.requireOneApprovalEntryTotal(t)
	counting.requireOneCall(t)
}

// The run asks with Auto off in its chat and the box on.
func TestScheduledTask2181_PerChatAutoOff_AsksInRunChat(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	worker.steps[0].wait = gate.ch // model-edge barrier, not a policy stub
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	counting := installCountingApprover2181(t, h)
	t.Cleanup(gate.release)
	created := h.createCheckedTask2305(t)
	runSession := startScheduled2181(t, h, created)
	require.True(t, h.api.agentLoop.SessionModes().Set(runSession, false))
	gate.release()
	entry := h.approveTaskWrite2305(t, created.Id, runSession)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireWrittenTaskProbe2305(t, worker, entry)
	counting.requireOneCall(t)
}
