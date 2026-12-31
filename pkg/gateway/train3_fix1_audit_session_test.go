package gateway

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// Gate round 1, security S1: the task/plan refusal's tool.policy.ask.denied
// audit row must name the ACTING session (the concrete transcript the call
// was refused in), not the task history scope agent:<agent>:task:<task>
// (adr-057 session-unification spec, regression dataset row 6).
func l1AskDeniedSessionIDs(t *testing.T, h *l11263Harness, tool string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	var ids []string
	for scan.Scan() {
		var rec map[string]any
		require.NoError(t, json.Unmarshal(scan.Bytes(), &rec))
		if rec["event"] != "tool.policy.ask.denied" {
			continue
		}
		fields, ok := rec["fields"].(map[string]any)
		require.True(t, ok)
		if fields["tool_name"] != tool {
			continue
		}
		id, _ := fields["session_id"].(string)
		ids = append(ids, id)
	}
	require.NoError(t, scan.Err())
	return ids
}

func TestTrain3Fix1_TaskRefusalAuditNamesTheActingSession(t *testing.T) {
	initial := l11263Script(l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial})
	created := h.createCheckedTask2305(t)
	h.startScheduled(t, created)
	final := h.awaitTaskNoDrain(t, created.Id)
	h.requireFinishedBeforeSystemWake2305(t, final)
	h.runFinishedRefusalWake2305(t, final.SessionID, l11263Agent)
	h.requireFinishedRefusalAudit2305(t, final.SessionID)
}

func TestTrain3Fix1_TaskHelperRefusalAuditNamesTheHelperSession(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = gate.ch
	leaf := l11263Script()
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
	t.Cleanup(gate.release)
	created := h.createCheckedTask2305(t)
	h.startScheduled(t, created)
	awaitL11263Receipt2305(t, root, "delegate-"+l11263Leaf)
	leafID := l11263DelegateSession(t, root, l11263Leaf)
	h.awaitHelperTerminal(t, leafID)
	gate.release()
	final := h.awaitTaskNoDrain(t, created.Id)
	h.requireFinishedBeforeSystemWake2305(t, final)
	h.requireParent(t, leafID, final.SessionID)
	h.awaitTurnSettled(t, leafID)
	h.runFinishedRefusalWake2305(t, leafID, l11263Leaf)
	h.requireFinishedRefusalAudit2305(t, leafID)
}

func (h *l11263Harness) runFinishedRefusalWake2305(t *testing.T, acting, agentID string) {
	t.Helper()
	probe := l11263Script(l11263Write())
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(agentID)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "system", acting, agentID)
	h.awaitObservedWithoutPrompt(t, probe)
	h.awaitTurnSettled(t, acting)
	h.requireNoApprovals(t)
	h.requireRefusal(t, acting, probe, l11263UnattendedRefusalMessage("write_file",
		map[string]any{"path": l11263File, "content": l11263Content}))
}

func (h *l11263Harness) requireFinishedRefusalAudit2305(t *testing.T, acting string) {
	t.Helper()
	require.Equal(t, []string{acting}, l1AskDeniedSessionIDs(t, h, "write_file"),
		"exactly one refusal audit row names the concrete acting chat, not a parent or routing key")
	f, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	attempted, denied := 0, 0
	for scan.Scan() {
		var rec map[string]any
		require.NoError(t, json.Unmarshal(scan.Bytes(), &rec))
		if rec["event"] == audit.EventToolPolicyDenyAttempted && rec["tool"] == "write_file" {
			attempted++
			fields, ok := rec["details"].(map[string]any)
			require.True(t, ok)
			require.Equal(t, l11263Reason, fields["context"])
		}
		fields, _ := rec["fields"].(map[string]any)
		if rec["event"] == audit.EventToolPolicyAskDenied && fields["tool_name"] == "write_file" {
			denied++
			require.Equal(t, acting, fields["session_id"])
			require.Equal(t, string(audit.AskDenyReasonTaskRun), fields["reason"])
			require.Empty(t, fields["approval_id"])
			require.Empty(t, fields["approver_user_id"])
		}
	}
	require.NoError(t, scan.Err())
	require.Equal(t, 1, attempted)
	require.Equal(t, 1, denied)
}

func (h *l11263Harness) checkTaskBox2305(t *testing.T, id string) {
	t.Helper()
	w := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, w.Code, "turn on the task's box before starting: %s", w.Body.String())
	readTaskField2305(t, h, id, true)
}

func (h *l11263Harness) createCheckedTask2305(t *testing.T) gen.Task {
	t.Helper()
	created := h.createTask(t, "")
	h.checkTaskBox2305(t, created.Id)
	return created
}

func (h *l11263Harness) startCheckedRoute2305(t *testing.T, route string) string {
	t.Helper()
	if route == "plan" {
		return h.startCheckedPlanForReentry2305(t).Id
	}
	require.Equal(t, "board", route)
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	return created.Id
}

func awaitL11263Receipt2305(t *testing.T, worker *l11263Provider, callID string) string {
	t.Helper()
	var text string
	require.Eventually(t, func() bool {
		var ok bool
		text, ok = worker.result(callID)
		return ok
	}, 15*time.Second, 10*time.Millisecond, "the real model received the result of %s", callID)
	return text
}

func checkStoredTaskBox2305(t *testing.T, tk any) {
	t.Helper()
	encoded, err := json.Marshal(tk)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(encoded, &body))
	value, ok := body["ask_before_approval_steps"]
	if !ok {
		t.Fatal("BLOCKED: stored ask_before_approval_steps not implemented — required by #2305 §3, FR-012")
	}
	require.Equal(t, true, value)
}

func (h *l11263Harness) requireActiveTaskCard2305(t *testing.T, id string) {
	t.Helper()
	current, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, current.Status, "the original task is still running while its card waits")
	pending := h.reg.pendingApprovals()
	require.Len(t, pending, 1, "exactly one task approval is still pending")
	h.awaitApprovalWaits(t, pending[0])
}

func (h *l11263Harness) approveTaskWrite2305(t *testing.T, id, run string) *approvalEntry {
	t.Helper()
	entry := h.awaitOneAskApproval(t)
	h.approvePendingTaskWrite2305(t, id, run, entry)
	return entry
}

func (h *l11263Harness) approvePendingTaskWrite2305(t *testing.T, id, run string, entry *approvalEntry) {
	t.Helper()
	h.requireApprovalFrameTargets(t, entry, run, "the running task owns the card")
	h.requireActiveTaskCard2305(t, id)
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File), "the task has not written the probe before Yes")
	h.answerApproval(t, entry, ApprovalActionApprove)
}

func (h *l11263Harness) requireWrittenTaskProbe2305(t *testing.T, worker *l11263Provider, entry *approvalEntry) {
	t.Helper()
	result := awaitL11263Receipt2305(t, worker, entry.ToolCallID)
	require.Contains(t, result, "File written:")
	require.Contains(t, result, l11263File)
	require.NotContains(t, result, "permission_denied")
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err)
	require.Equal(t, l11263Content, string(data))
	h.awaitTurnSettled(t, entry.SessionID)
	rows, err := h.api.agentLoop.GetSessionStore().ReadTranscript(entry.SessionID)
	require.NoError(t, err)
	settled := 0
	for _, row := range rows {
		for _, call := range row.ToolCalls {
			if string(call.ID) == entry.ToolCallID {
				settled++
				require.Equal(t, "write_file", call.Tool)
				require.NotEqual(t, "denied", call.Status)
				require.NotEqual(t, "pending", call.Status)
			}
		}
	}
	require.Equal(t, 1, settled, "the approved write has one settled chat row")
	h.requireOneApprovalEntryTotal(t)
}
