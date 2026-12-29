// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// #2305 §10: an unlisted Ask tool waits in the real task run, regardless of who starts it.
package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// The CA's fixed refusal texts (CA 06:35Z/06:37Z/06:40Z,
// decisions/2026-12-16-ca-rulings.md:691/693/695, landed f0a00d3905 "#2181
// B4 round 8c"; originally the #1263 R4 amendment's texts), spelled out here
// rather than read from the implementation's constants: the oracle comes
// from the CA rulings, so an implementation that drops or rewords the row
// fails these tests instead of silently changing with it.
const (
	taskPlanDenialReason     = "auto-denied: approval needed and nobody can be asked in this run"
	taskPlanDenialModelText  = "Nobody can be asked for approval in this run. This call needed approval and was refused. Do not retry; finish what you can and report what was blocked."
	taskPlanDenialTranscript = "Not run: needs approval, and nobody can be asked in this run."
)

const askProbeToolName = "probe_write_report"

// denialWithoutMessage returns the denial map minus its "message" entry — the
// message itself is asserted separately (ScheduledRun variant): the
// amendment's base sentence must survive verbatim and, on the scheduled path,
// spec L199's command naming is appended to it.
func denialWithoutMessage(denial map[string]any) map[string]any {
	trimmed := make(map[string]any, len(denial))
	for k, v := range denial {
		if k != "message" {
			trimmed[k] = v
		}
	}
	return trimmed
}

// askProbeTool is a stand-in for a file-writing tool whose policy is "ask".
type askProbeTool struct {
	tools.BaseTool
	mu       sync.Mutex
	executed int
}

func (p *askProbeTool) Name() string        { return askProbeToolName }
func (p *askProbeTool) Description() string { return "writes report.md (test stand-in)" }
func (p *askProbeTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (p *askProbeTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (p *askProbeTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	p.mu.Lock()
	p.executed++
	p.mu.Unlock()
	return &tools.ToolResult{ForLLM: "report.md written"}
}

func (p *askProbeTool) runs() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.executed
}

const (
	taskControlFileName = "task-run-control.txt"
	taskControlFileText = "allow-ceiling control content\n"
)

// taskRefusalWorker calls the ask probe, then an allow-ceiling control tool
// in the SAME run, then reports blocked with evidence naming both results (a
// blocked claim ends the task, Q2 A). It records every tool result it was
// handed.
type taskRefusalWorker struct {
	mu          sync.Mutex
	calls       int
	toolResults []string
	controlText string
}

func (w *taskRefusalWorker) Chat(
	_ context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	// Merge of release 200d2aac8 (prompt caching appends a volatile tail, so
	// the scripted worker reads the conversation before it) with Train 3's
	// three-step scenario (refused probe, read_file control, claim).
	conversation, err := gatewayConversationBeforeVolatileTail(msgs)
	if err != nil {
		return nil, err
	}
	if last := conversation[len(conversation)-1]; last.Role == "tool" {
		w.toolResults = append(w.toolResults, last.Content)
		switch len(w.toolResults) {
		case 1:
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-control", Type: "function", Name: "read_file",
				Arguments: map[string]any{"path": taskControlFileName},
			}}}, nil
		case 2:
			w.controlText = last.Content
			evidence := "the probe was refused and the control file read: " + w.controlText
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-claim", Type: "function", Name: tools.GoalClaimToolName,
				Arguments: map[string]any{"status": tools.GoalClaimStatusBlocked, "evidence": evidence},
			}}}, nil
		default:
			return &providers.LLMResponse{Content: "Reported."}, nil
		}
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "call-report", Type: "function", Name: askProbeToolName, Arguments: map[string]any{},
	}}}, nil
}

func (w *taskRefusalWorker) GetDefaultModel() string { return "test-model" }

func (w *taskRefusalWorker) snapshot() (int, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls, append([]string(nil), w.toolResults...)
}

type askTaskHarness struct {
	api    *restAPI
	reg    *approvalRegistryV2
	ws     *WSHandler
	worker *taskRefusalWorker
	tool   *askProbeTool
	wsID   string
}

func newAskTaskHarness(t *testing.T) *askTaskHarness {
	t.Helper()
	worker := &taskRefusalWorker{}
	builder := config.AgentConfig{
		ID: "builder", Name: "Builder",
		Tools: &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{
			// The probe is the Ask call under test; read_file is the positive
			// control — an explicitly allowed call in the SAME run that must
			// keep executing past the refusal. (With no entry anywhere,
			// read_file would resolve fail-closed deny — Hard Constraint #6 —
			// and could not serve as the control.)
			Policies: map[string]config.ToolPolicy{
				askProbeToolName: config.ToolPolicyAsk,
				"read_file":      config.ToolPolicyAllow,
			},
		}},
	}
	api := newTestRestAPIAlignedStoresWithProvider(t, worker, builder)
	probe := &askProbeTool{}
	api.agentLoop.RegisterTool(probe)
	// Skills & Tools C-6, D7 row 9/18: the registered probe is outside the
	// static catalog and run_task starts Hidden on a fresh install, while this
	// harness's subject is the Ask refusal inside a real task run — the
	// fixture's levels gain both at Full.
	offerToolLevels(api.agentLoop.GetConfig(), askProbeToolName, "run_task")
	reg := newApprovalRegistryV2(64, 10*time.Minute)
	// Production wires the same registry into both the approver adapter and
	// the WS handler (gateway.go); the handler reads it for the reconnect
	// snapshot.
	wsHandler := &WSHandler{agentLoop: api.agentLoop, approvalRegV2: reg}
	api.agentLoop.SetToolApprover(newPolicyApproverAdapter(reg, wsHandler))
	// The gateway's REAL main resolver on the executor — the exact pair
	// gateway_boot wires. Without it the run session launches parentless and
	// the person-run card walk lands on the run chat for the wrong reason
	// (no chain to walk), hiding the live H-3a defect the person forms below
	// exist to catch.
	api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: api})
	wsID := ensureTestWorkspace(t, api)
	setWorkspaceCoreTeam(t, api, wsID, []string{"mia", "builder"})
	t.Cleanup(func() {
		for _, e := range reg.pendingApprovals() {
			reg.resolve(e.ApprovalID, ApprovalActionCancel, false)
		}
		api.taskExecutor.Drain(10 * time.Second)
	})
	return &askTaskHarness{api: api, reg: reg, ws: wsHandler, worker: worker, tool: probe, wsID: wsID}
}

// writeTaskControlFile seeds the allow-ceiling control call's target inside
// the task's own workspace work folder.
func writeTaskControlFile(t *testing.T, h *askTaskHarness) {
	t.Helper()
	workDir, err := workspace.EnsureWorkDir(h.api.homePath, h.wsID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(workDir, taskControlFileName), []byte(taskControlFileText), 0o600))
}

// startBuilderTask creates a task for builder over REST and starts it.
func (h *askTaskHarness) startBuilderTask(t *testing.T) gen.Task {
	t.Helper()
	created := postTaskForAgent(t, h.api, h.wsID, "builder")
	advanceTaskToNext(t, h.api, created.Id)
	w := patchTask(t, h.api, created.Id, `{"status":"in_progress"}`)
	require.Equal(t, http200, w.Code, "starting the task must be accepted; body=%s", w.Body.String())
	return created
}

const http200 = 200

// startBuilderTaskScheduled creates the task over REST, advances it to Next,
// and starts it the way production starts a scheduled run: the real
// scheduler dispatch entry (TaskExecutor.ExecuteTask), which records
// RunKindScheduled itself (task_executor.go::ExecuteTask) — the kind is
// pinned here, never faked by the test.
func (h *askTaskHarness) startBuilderTaskScheduled(t *testing.T) gen.Task {
	t.Helper()
	created := postTaskForAgent(t, h.api, h.wsID, "builder")
	advanceTaskToNext(t, h.api, created.Id)
	require.NoError(t, h.api.taskExecutor.ExecuteTask(context.Background(), created.Id, nil),
		"the scheduler dispatch entry must accept the task")
	// The dispatch opens the run asynchronously; wait for the record before
	// pinning its kind (bounded wait, not an absence oracle — the kind assert
	// below is the oracle).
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
	return created
}

// awaitTerminal waits for the task to end WITHOUT the scheduled-run
// no-pending guard: the person-started form EXPECTS an approval to be
// pending along the way (B4), so requireNoPendingApproval would fire wrongly.
func (h *askTaskHarness) awaitTerminal(t *testing.T, id string) gen.Task {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var cur gen.Task
	for time.Now().Before(deadline) {
		cur = getTaskFull(t, h.api, id)
		if cur.Status == gen.TaskStatusFailed || cur.Status == gen.TaskStatusDone {
			h.api.taskExecutor.Drain(10 * time.Second)
			return cur
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not end; status=%s", id, cur.Status)
	return cur
}

// requireExactlyOneApprovalEntry pins B4's "exactly one approval": the
// registry holds exactly one entry for the harness's Ask call — pending or
// already resolved — never zero (the superseded never-ask) and never two.
func (h *askTaskHarness) requireExactlyOneApprovalEntry(t *testing.T) {
	t.Helper()
	h.reg.mu.Lock()
	defer h.reg.mu.Unlock()
	require.Len(t, h.reg.entries, 1,
		"B4: exactly ONE approval for the person-started run's Ask call, resolved once")
}

// requireOneApprovalFrame reads a connected tab's frames until its first
// tool_approval_required frame (up to 10 s), keeps reading for a short settle
// window to catch a second one, requires exactly one and returns it. The card
// is sent after the approval is registered, so the tab may not have it yet when
// the caller sees the pending entry.
func requireOneApprovalFrame(t *testing.T, wc *wsConn, label string) map[string]any {
	t.Helper()
	var found map[string]any
	count := 0
	wait := time.After(10 * time.Second)
	for waiting := true; waiting; {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame["type"] == "tool_approval_required" {
				count++
				found = frame
				if count == 1 {
					wait = time.After(500 * time.Millisecond) // settle window for a second card
				}
			}
		case <-wait:
			waiting = false
		}
	}
	require.Equal(t, 1, count, "%s: exactly one tool_approval_required frame (B4), got %d", label, count)
	return found
}

// requireNoPendingApproval is the amendment's fail-fast guard: a pending Ask
// inside a task chain is the superseded behaviour itself, so its appearance
// is an immediate named failure carrying the evidence — never a timeout.
func (h *askTaskHarness) requireNoPendingApproval(t *testing.T) {
	t.Helper()
	if pending := h.reg.pendingApprovals(); len(pending) != 0 {
		e := pending[0]
		t.Fatalf("#1263 R1/R5 violated: a task run raised an approval prompt instead of refusing at once: "+
			"tool=%s agent=%s session=%s approval=%s", e.ToolName, e.AgentID, e.SessionID, e.ApprovalID)
	}
}

// awaitTerminalRefused waits for the task to end, failing fast on any pending
// approval along the way. The deadline is a deadlock guard, never an absence
// oracle: the refusal is asserted from the worker's tool result, not from the
// clock.
func (h *askTaskHarness) awaitTerminalRefused(t *testing.T, id string) gen.Task {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var cur gen.Task
	for time.Now().Before(deadline) {
		h.requireNoPendingApproval(t)
		cur = getTaskFull(t, h.api, id)
		if cur.Status == gen.TaskStatusFailed || cur.Status == gen.TaskStatusDone {
			h.api.taskExecutor.Drain(10 * time.Second)
			return cur
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not end; status=%s", id, cur.Status)
	return cur
}

// requireNoApprovalEntries asserts the registry never held an entry for this
// harness — not even one that resolved before inspection.
func (h *askTaskHarness) requireNoApprovalEntries(t *testing.T) {
	t.Helper()
	h.reg.mu.Lock()
	defer h.reg.mu.Unlock()
	// Empty, not Go-zero: the registry may keep an initialized (but empty)
	// entry map, which still registers nothing.
	require.Empty(t, h.reg.entries, "a task run must never register an approval entry, resolved or not (R1/R5)")
}

// assertNoApprovalFrame drains a connected tab's frame buffer and fails if a
// tool_approval_required frame is anywhere in it.
func assertNoApprovalFrame(t *testing.T, wc *wsConn, tab int) {
	t.Helper()
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			require.NotEqual(t, "tool_approval_required", frame["type"],
				"tab %d received an approval frame for a task run (R1/R5): %s", tab, raw)
		default:
			return
		}
	}
}

// Given a task whose worker calls an "ask" tool and then an allow-ceiling
// control tool in the same run, STARTED BY A PERSON over REST (today's
// Start Task), with a browser tab connected
// When the run executes
// Then B4 (founder B4 answer A 10 Dec 2026; CA ruling 09:55Z; spec L199)
// holds: the Ask call raises exactly ONE approval, raised in the run's OWN
// chat (frame target = the run session, the H-3a rule), no refusal is handed
// to the worker, the person's approve lets the probe execute, the run
// continues past it (the control call runs), and the registry ends with
// exactly one entry.
func TestTaskRun_AskTool_PersonRun_AsksOnce_InRunChat_NoRefusal_RunContinues(t *testing.T) {
	h := newAskTaskHarness(t)
	writeTaskControlFile(t, h)
	tabs := apprResAttachConns(t, h.ws, 1)
	created := h.startBuilderTask(t)

	var entry *approvalEntry
	require.Eventually(t, func() bool {
		pending := h.reg.pendingApprovals()
		if len(pending) >= 1 {
			entry = pending[0]
			return true
		}
		return false
	}, 20*time.Second, 20*time.Millisecond,
		"B4 (founder B4 answer A 10 Dec 2026; CA ruling 09:55Z; spec L199): the person-started "+
			"run's ask-policy call must raise an approval in the run's own chat — today (c744c5451) "+
			"it is refused instead with \"auto-denied: ask-policy tool not allowed in a task or plan run\"")
	require.Len(t, h.reg.pendingApprovals(), 1, "B4: exactly ONE approval for that Ask call")
	runSession := getTaskSessionID(t, h.api, created.Id)
	require.Equal(t, runSession, entry.SessionID,
		"B4: the ONE approval is raised in the run's OWN chat (the acting session is the run session); got %q",
		entry.SessionID)

	frame := requireOneApprovalFrame(t, tabs[0], "the person's tab")
	require.Equal(t, entry.ApprovalID, frame["approval_id"], "the frame is the Ask call's approval")
	targetChat := frame["root_session_id"]
	if targetChat == nil {
		targetChat = frame["session_id"]
	}
	require.Equal(t, runSession, targetChat,
		"B4: the card's target chat is the run's own chat (frame root_session_id ?? session_id, the H-3a rule); got %v",
		targetChat)

	ok, _ := h.reg.resolveAnswer(entry.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
	require.True(t, ok, "the production resolution entry settles the pending approval")

	final := h.awaitTerminal(t, created.Id)
	_, results := h.worker.snapshot()
	require.GreaterOrEqual(t, len(results), 2, "the worker was handed the probe result and the control result")
	assert.NotContains(t, results[0], "permission_denied",
		"B4: no refusal is handed to the worker for the person-started run's Ask call")
	assert.Contains(t, results[0], "report.md written", "the approved probe executed")
	assert.Contains(t, results[1], taskControlFileText,
		"the allow-ceiling control call in the SAME run executed (the run continues)")
	assert.Equal(t, 1, h.tool.runs(), "the approved ask tool runs exactly once")
	require.NotNil(t, final.Result)
	assert.Contains(t, *final.Result, taskControlFileText, "the task's claim evidence names the control result")
	h.requireExactlyOneApprovalEntry(t)
	assert.Equal(t, gen.TaskStatusFailed, final.Status,
		"the worker's script still ends the run with a blocked claim, not pending approval")
}

// Yes runs the unlisted tool and the task continues.
func TestTaskRun_AskTool_ScheduledRun_YesRunsOnceAndContinues(t *testing.T) {
	checkScheduledGenericAsk2305(t, true)
}

// Given the same person-started task with a browser tab connected
// When the run executes and the person answers
// Then exactly one tool_approval_required frame targeted the run chat (the
// H-3a rule), the registry ends with exactly one entry, and the transcript
// keeps one settled row for the call that is NOT the amendment's denial row
// — a person-run row records an executed call, not "Not run:".
func TestTaskRun_AskTool_PersonRun_AsksOnce_FrameTargetsRunChat_RowNotDenied(t *testing.T) {
	h := newAskTaskHarness(t)
	tabs := apprResAttachConns(t, h.ws, 1)
	created := h.startBuilderTask(t)

	var appr *approvalEntry
	require.Eventually(t, func() bool {
		pending := h.reg.pendingApprovals()
		if len(pending) >= 1 {
			appr = pending[0]
			return true
		}
		return false
	}, 20*time.Second, 20*time.Millisecond,
		"B4 (founder B4 answer A 10 Dec 2026; CA ruling 09:55Z; spec L199): the person-started "+
			"run's ask-policy call must raise an approval — today (c744c5451) it is refused instead")
	runSession := getTaskSessionID(t, h.api, created.Id)
	require.Equal(t, runSession, appr.SessionID,
		"B4: the ONE approval is raised in the run's OWN chat; got %q", appr.SessionID)
	frame := requireOneApprovalFrame(t, tabs[0], "the person's tab")
	require.Equal(t, appr.ApprovalID, frame["approval_id"], "the frame is the Ask call's approval")
	targetChat := frame["root_session_id"]
	if targetChat == nil {
		targetChat = frame["session_id"]
	}
	require.Equal(t, runSession, targetChat,
		"B4: the card's target chat is the run's own chat (the H-3a rule); got %v", targetChat)

	ok, _ := h.reg.resolveAnswer(appr.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
	require.True(t, ok, "the production resolution entry settles the pending approval")

	final := h.awaitTerminal(t, created.Id)
	h.requireExactlyOneApprovalEntry(t)

	sessionID := getTaskSessionID(t, h.api, created.Id)
	rows, err := h.api.agentLoop.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	var probeRows []session.ToolCall
	for _, entry := range rows {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == "call-report" {
				probeRows = append(probeRows, call)
			}
		}
	}
	require.Len(t, probeRows, 1, "one settled visible row for the call, not missing and not pending")
	assert.Equal(t, askProbeToolName, probeRows[0].Tool)
	assert.NotEqual(t, "denied", probeRows[0].Status,
		"B4: the person-run row is not the amendment's denial row")
	rowJSON, mErr := json.Marshal(probeRows[0].Result)
	require.NoError(t, mErr)
	assert.NotContains(t, string(rowJSON), taskPlanDenialReason,
		"B4: the person-run row does not carry the scheduled-run denial reason")
	assert.Equal(t, gen.TaskStatusFailed, final.Status)
}

// No leaves one settled row and the task continues.
func TestTaskRun_AskTool_ScheduledRun_NoSettlesOneRowAndContinues(t *testing.T) {
	checkScheduledGenericAsk2305(t, false)
}

func checkScheduledGenericAsk2305(t *testing.T, yes bool) {
	t.Helper()
	h := newAskTaskHarness(t)
	writeTaskControlFile(t, h)
	tabs := apprResAttachConns(t, h.ws, 1)
	created := h.startBuilderTaskScheduled(t) // Box stays off: this test tool is unlisted.
	var entry *approvalEntry
	require.Eventually(t, func() bool {
		pending := h.reg.pendingApprovals()
		if len(pending) == 0 {
			return false
		}
		entry = pending[0]
		return true
	}, 20*time.Second, 20*time.Millisecond, "the unlisted tool must ask even with the box off")
	require.Len(t, h.reg.pendingApprovals(), 1)
	require.Equal(t, askProbeToolName, entry.ToolName)
	run := getTaskSessionID(t, h.api, created.Id)
	require.Equal(t, run, entry.SessionID)
	frame := requireOneApprovalFrame(t, tabs[0], "scheduled task card")
	require.Equal(t, entry.ApprovalID, frame["approval_id"])
	target := frame["root_session_id"]
	if target == nil {
		target = frame["session_id"]
	}
	require.Equal(t, run, target)
	stored, err := agent.GetTaskStore(h.api.agentLoop).Get(created.Id)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, stored.Status)
	require.Zero(t, h.tool.runs(), "the probe has not executed before the answer")
	action, executions := ApprovalActionDeny, 0
	if yes {
		action, executions = ApprovalActionApprove, 1
	}
	ok, _ := h.reg.resolveAnswer(entry.ApprovalID, action, false, "mia", nil, 0)
	require.True(t, ok)
	final := h.awaitTerminal(t, created.Id)
	require.Equal(t, run, getTaskSessionID(t, h.api, created.Id))
	require.Equal(t, executions, h.tool.runs())
	h.requireExactlyOneApprovalEntry(t)
	_, results := h.worker.snapshot()
	require.GreaterOrEqual(t, len(results), 2)
	require.Contains(t, results[1], taskControlFileText, "even No lets the run continue to the next tool")
	require.Equal(t, gen.TaskStatusFailed, final.Status, "the scripted blocked claim ends the task")
	rows, err := h.api.agentLoop.GetSessionStore().ReadTranscript(run)
	require.NoError(t, err)
	settled := 0
	for _, row := range rows {
		for _, call := range row.ToolCalls {
			if string(call.ID) != "call-report" {
				continue
			}
			settled++
			require.Equal(t, askProbeToolName, call.Tool)
			require.NotEqual(t, "pending", call.Status)
			if yes {
				require.NotEqual(t, "denied", call.Status)
				require.Contains(t, results[0], "report.md written")
			} else {
				require.Equal(t, "denied", call.Status)
				require.Contains(t, results[0], "permission_denied")
				require.Equal(t, "user", call.Result["reason"], "No, not automatic refusal, settled this row")
			}
		}
	}
	require.Equal(t, 1, settled)
}
