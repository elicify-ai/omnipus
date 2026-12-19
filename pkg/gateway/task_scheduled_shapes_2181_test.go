package gateway

// F-3 option A (CA 01:26Z, #cross-team 1583656734780690613): the four
// scheduled-start TASK-route shapes the R5 audit left open
// (/workspace/logs/2181/build/R5-AUDIT-final-sonnet-546ad2372c.md F-3) —
// (1) a MAIN-mode task, (2) nested task helpers, (3) Auto ON with an
// ask-listed tool, (4) per-chat Auto off. Every test starts the task the way
// the scheduler does — the real TaskExecutor.ExecuteTask dispatch entry,
// which stamps RunKindScheduled (pkg/agent/task_executor.go::ExecuteTask),
// exactly as the scheduled AskTool pair does
// (task_run_ask_approval_test.go::startBuilderTaskScheduled) — with nobody
// able to answer, and asserts the unattended refusal using the CA ruling
// texts as literals, never production constants:
//
//	CA 06:35Z — decisions/2026-12-16-ca-rulings.md:691 — the transcript sentence
//	CA 06:37Z — decisions/2026-12-16-ca-rulings.md:693 — the model-facing text
//	CA 06:40Z — decisions/2026-12-16-ca-rulings.md:695 — the structured reason
//
// (landed in f0a00d3905 "#2181 B4 round 8c"). Zero approval cards and zero
// approver calls are asserted in every test; for shape 3 Auto must not settle
// the ask-listed call and the victim stays preserved.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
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
const (
	// CA 06:35Z (decisions/2026-12-16-ca-rulings.md:691): the refusal sentence
	// the settled transcript row carries.
	sched2181Sentence = "Not run: needs approval, and nobody can be asked in this run."
	// CA 06:37Z (decisions/2026-12-16-ca-rulings.md:693): the model-facing
	// refusal text, which opens every refusal message.
	sched2181ModelText = "Nobody can be asked for approval in this run. This call needed approval and was refused. Do not retry; finish what you can and report what was blocked."
	// CA 06:40Z (decisions/2026-12-16-ca-rulings.md:695): the structured
	// denial reason.
	sched2181DenialReason = "auto-denied: approval needed and nobody can be asked in this run"
)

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

func (c *countingApprover2181) requireZeroCalls(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.Zero(t, c.calls,
		"CA 06:37Z: nobody can be asked in this run — the approval decision path must never be consulted")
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

// requireScheduledRefusal2181 is this file's unattended-refusal oracle, owned
// by the CA rulings: the structured model result (CA 06:37Z text opening the
// message, CA 06:40Z reason, permanent), the denial-table row carrying the
// ruled texts, the probe never executed, and exactly one settled transcript
// row carrying the CA 06:35Z sentence.
func requireScheduledRefusal2181(t *testing.T, h *l11263Harness, runSession string, worker *l11263Provider, callID, tool string, args map[string]any, wantMessage, probeFile string) {
	t.Helper()
	result, ok := worker.result(callID)
	require.True(t, ok, "worker must receive an immediate tool result, never remain parked on Ask")
	var denial map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &denial), "refusal must be a structured tool result: %s", result)
	require.Equal(t, map[string]any{
		"error": "permission_denied", "tool": tool, "reason": sched2181DenialReason,
		"permanent": true, "message": wantMessage,
	}, denial, "CA 06:37Z/06:40Z: the model-facing refusal is exact and permanently denied")
	message, ok := denial["message"].(string)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(message, sched2181ModelText),
		"CA 06:37Z: the ruled model text must open the refusal message")
	cls, known := agent.ClassifyDenial(sched2181DenialReason)
	require.True(t, known, "CA 06:40Z: a dedicated denial-table row, not unknown-reason fallback")
	require.Equal(t, agent.DenialClass{Reason: sched2181DenialReason, Permanent: true, ModelMessage: sched2181ModelText, TranscriptText: sched2181Sentence}, cls)
	if probeFile != "" {
		require.NoFileExists(t, filepath.Join(h.workDir, probeFile), "refused call must never execute")
	}
	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(runSession)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == callID {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "one settled visible row, not missing or still pending")
	require.Equal(t, "denied", calls[0].Status)
	require.Equal(t, tool, calls[0].Tool)
	require.Equal(t, map[string]any{"error": true, "text": sched2181Sentence, "reason": sched2181DenialReason, "permanent": true}, calls[0].Result,
		"CA 06:35Z: the transcript row carries the ruled refusal sentence")
}

// Shape 1 — MAIN-mode task: a scheduled-start task whose assignee owns a
// visible main runs as a MAIN child (task_run_mode.go deriveTaskRunMode; the
// resolver is wired per test exactly as the person-run MAIN test does), and
// its ask-policy write_file is still refused with the CA texts — a MAIN child
// of an unattended run is nobody's chat to answer in.
func TestScheduledTask2181_MainMode_Refused_NoCard_NoApprover(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	counting := installCountingApprover2181(t, h)
	created := h.createTask(t, "")
	runSession := startScheduled2181(t, h, created)
	meta, err := h.api.agentLoop.GetSessionStore().GetMeta(runSession)
	require.NoError(t, err)
	mainID, err := session.MainSessionID(testHarnessWorkspaceMembershipID, l11263Agent)
	require.NoError(t, err)
	require.Equal(t, mainID, meta.ParentSessionID,
		"must drive the real MAIN child branch, not another isolated run")
	final := h.awaitTask(t, created.Id)
	requireScheduledRefusal2181(t, h, runSession, worker, "approval-write", "write_file",
		map[string]any{"path": l11263File, "content": l11263Content},
		l11263UnattendedRefusalMessage("write_file", map[string]any{"path": l11263File, "content": l11263Content}), l11263File)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireNoApprovals(t)
	counting.requireZeroCalls(t)
}

// Shape 2 — nested task helpers: a scheduled-start root delegates
// root→middle→leaf; the delegated leaf's ask-policy write_file is refused
// with the CA texts — the unattended rule reaches the whole run's helper
// chain — with no card anywhere in the chain and no approver call.
func TestScheduledTask2181_NestedHelpers_LeafRefused_NoCard_NoApprover(t *testing.T) {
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
	created := h.createTask(t, "")
	runSession := startScheduled2181(t, h, created)
	h.awaitObservedWithoutPrompt(t, leaf)
	h.requireTaskOrigin(t, runSession)
	middleID := l11263DelegateSession(t, root, l11263Middle)
	leafID := l11263DelegateSession(t, middle, l11263Leaf)
	h.requireParent(t, middleID, runSession)
	h.requireParent(t, leafID, middleID)
	requireScheduledRefusal2181(t, h, leafID, leaf, "approval-write", "write_file",
		map[string]any{"path": l11263File, "content": l11263Content},
		l11263UnattendedRefusalMessage("write_file", map[string]any{"path": l11263File, "content": l11263Content}), l11263File)
	h.awaitHelperTerminal(t, leafID)
	// The middle (and the gated root claim behind it) is parked on THIS gate —
	// release before awaiting their settlement, exactly as the person-run
	// nested-helpers test orders it; awaiting the middle before release would
	// deadlock the fixture, not prove a product fact.
	gate.release()
	h.awaitTask(t, created.Id)
	h.awaitHelperTerminal(t, middleID)
	h.requireNoApprovals(t)
	counting.requireZeroCalls(t)
}

// Shape 3 — Auto ON with an ask-listed tool: Auto-approve is on for the run,
// but delete_task is ask-LISTED (pkg/tools/auto_approve.go — "Auto never runs
// them without a person's approval, and an unattended run refuses them"), so
// Auto must not settle it; the scheduled start means nobody can answer and
// the call is refused with the CA texts while the victim task stays
// preserved.
func TestScheduledTask2181_AutoOnAskList_Refused_VictimPreserved_NoApprover(t *testing.T) {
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
	h.awaitTask(t, created.Id)
	requireScheduledRefusal2181(t, h, runSession, worker, "ask-list", "delete_task",
		map[string]any{"task_id": victim.Id},
		l11263UnattendedRefusalMessage("delete_task", map[string]any{"task_id": victim.Id}), "")
	h.requireTaskOrigin(t, runSession)
	preserved, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "always-ask destructive tool must not execute under Auto")
	require.Equal(t, victim.Id, preserved.ID)
	h.requireNoApprovals(t)
	counting.requireZeroCalls(t)
}

// Shape 4 — per-chat Auto off under a scheduled task: Auto is on globally,
// the run chat's Auto is switched off before the first model turn (the
// supported off switch, SessionModes; the model-edge barrier keeps the flip
// ahead of the turn), so the ask-policy write_file falls to the approval
// path — and nobody can answer in an unattended run: refused with the CA
// texts, no card, no approver call.
func TestScheduledTask2181_PerChatAutoOff_Refused_NoCard_NoApprover(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	worker.steps[0].wait = gate.ch // model-edge barrier, not a policy stub
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	counting := installCountingApprover2181(t, h)
	t.Cleanup(gate.release)
	created := h.createTask(t, "")
	runSession := startScheduled2181(t, h, created)
	require.True(t, h.api.agentLoop.SessionModes().Set(runSession, false))
	gate.release()
	final := h.awaitTask(t, created.Id)
	requireScheduledRefusal2181(t, h, runSession, worker, "approval-write", "write_file",
		map[string]any{"path": l11263File, "content": l11263Content},
		l11263UnattendedRefusalMessage("write_file", map[string]any{"path": l11263File, "content": l11263Content}), l11263File)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireNoApprovals(t)
	counting.requireZeroCalls(t)
}
