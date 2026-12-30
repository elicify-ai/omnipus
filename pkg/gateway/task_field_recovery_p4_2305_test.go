package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	_ "unsafe" // test-only alias to the existing session filesystem seam

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

//go:linkname taskFieldSessionWrite2305 github.com/elicify-ai/omnipus/pkg/session.writeFileAtomicFn
var taskFieldSessionWrite2305 func(string, []byte, os.FileMode) error

const offWriteFailure2305 = "fixture could not save Auto-approve Off"

// Fault only identity writes that would persist Off for this target.
// Retrying that same failed write must not permit an unprotected dispatch.
func faultAutoOffIdentity2305(t *testing.T, targetAgent string) func() []string {
	t.Helper()
	original := taskFieldSessionWrite2305
	require.NotNil(t, original, "session identity writer test seam")
	var mu sync.Mutex
	var ids []string
	t.Cleanup(func() { taskFieldSessionWrite2305 = original })
	taskFieldSessionWrite2305 = func(path string, data []byte, mode os.FileMode) error {
		if filepath.Base(path) == "meta.json" {
			var identity struct {
				ID    string `json:"id"`
				Agent string `json:"agent_id"`
				Off   bool   `json:"auto_approve_off"`
			}
			if json.Unmarshal(data, &identity) == nil && identity.Agent == targetAgent && identity.Off {
				mu.Lock()
				ids = append(ids, identity.ID)
				mu.Unlock()
				return errors.New(offWriteFailure2305)
			}
		}
		return original(path, data, mode)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ids...)
	}
}

func TestTaskRun_AskBeforeApprovalStepsCannotStartOnPersistenceFailure(t *testing.T) {
	t.Run("root", func(t *testing.T) {
		writes := faultAutoOffIdentity2305(t, l11263Agent)
		root := l11263Script(taskMailCall2305("2305-root-fault-mail", "Unsafe root send"), l11263Claim())
		h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: root})
		id := checkedRecoveryTask2305(t, h)
		start := patchTask(t, h.api, id, `{"status":"in_progress"}`)
		readback := getTaskRec(t, h.api, id)
		require.NotEmpty(t, writes(), "the exact session Off write must be attempted and rejected")
		require.GreaterOrEqual(t, start.Code, http.StatusBadRequest, "the failed start must return an error")
		var launchError gen.ErrorResponse
		require.NoError(t, json.Unmarshal(start.Body.Bytes(), &launchError), "read the public launch error")
		require.Equal(t, http.StatusOK, readback.Code, "read back the task after the failed start")
		var visibleTask gen.Task
		require.NoError(t, json.Unmarshal(readback.Body.Bytes(), &visibleTask))
		var taskResult string
		// The task result field displays a failure result only in Failed state.
		if visibleTask.Status == gen.TaskStatusFailed && visibleTask.Result != nil {
			taskResult = *visibleTask.Result
		}
		require.True(t, hasTaskStartReason2305(launchError.Error) || hasTaskStartReason2305(taskResult),
			"S-21: the person must see a reason, not just a failed-start notice; error=%q result=%q", launchError.Error, taskResult)
		stored, err := h.api.taskStore.Get(id)
		require.NoError(t, err)
		require.NotEqual(t, task.StatusInProgress, stored.Status, "no running task is advertised after the failure")
		require.Zero(t, l11263ModelCalls(root), "a rejected Off write must precede the first model step")
		require.Empty(t, mail.snapshot())
		require.Empty(t, h.reg.pendingApprovals())
	})
	t.Run("helper", func(t *testing.T) {
		writes := faultAutoOffIdentity2305(t, l11263Leaf)
		probe := map[string]any{"fields": []any{"title"}}
		gate := newL11263Latch()
		root := l11263Script(l11263Delegate(l11263Leaf), l11263Call("2305-parent-continues", "get_task", probe), l11263Claim())
		root.steps[1].wait = gate.ch
		leaf := l11263Script(taskMailCall2305("2305-helper-fault-mail", "Unsafe helper send"))
		h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
		t.Cleanup(gate.release)
		id := checkedRecoveryTask2305(t, h)
		probe["task_id"] = id
		start := patchTask(t, h.api, id, `{"status":"in_progress"}`)
		require.Equal(t, http.StatusOK, start.Code, "only the helper write fails: %s", start.Body.String())
		callID := "delegate-" + l11263Leaf
		failure := requireToolReceipt2305(t, root, callID)
		ids := writes()
		require.NotEmpty(t, ids, "a real helper identity write failed")
		require.NotEmpty(t, strings.TrimSpace(failure), "S-21: the calling agent receives a nonblank result from delegate")
		requireDelegateError2305(t, h, h.awaitTaskRunSession(t, id), callID)
		for _, sid := range ids {
			require.NotEmpty(t, sid)
			_, err := h.api.agentLoop.GetSessionStore().GetMeta(sid)
			require.Error(t, err, "the failed helper cannot leave a readable chat")
			_, err = h.api.agentLoop.GetSessionLifecycleStore().Load(sid)
			require.Error(t, err, "the failed helper cannot leave a launch record")
		}
		gate.release()
		var result map[string]any
		require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, root, "2305-parent-continues")), &result))
		require.Equal(t, id, result["id"], "the original run continues with a real tool")
		h.awaitTask(t, id)
		require.Zero(t, l11263ModelCalls(leaf))
		require.Empty(t, mail.snapshot())
	})
}

// S-21 promises the cause, not verbatim filesystem text. The release's
// bare failure notice and its retry/log advice do not state a cause.
func hasTaskStartReason2305(text string) bool {
	normalized := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	normalized = strings.Trim(normalized, " .:;!?")
	switch normalized {
	case "", "internal server error", "the task could not be started",
		"check the agent and try again; details are in the server log",
		"the task could not be started. check the agent and try again; details are in the server log":
		return false
	default:
		return true
	}
}

func requireDelegateError2305(t *testing.T, h *l11263Harness, runChat, callID string) {
	t.Helper()
	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(runChat)
	require.NoError(t, err)
	var statuses []string
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == callID && call.Tool == "delegate" {
				statuses = append(statuses, call.Status)
			}
		}
	}
	require.Equal(t, []string{"error"}, statuses, "S-21: the very delegate call the parent saw must return a tool error")
}

func checkedRecoveryTask2305(t *testing.T, h *l11263Harness) string {
	t.Helper()
	id := h.createTask(t, "").Id
	w := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	readTaskField2305(t, h, id, true)
	return id
}

// S-20: cold-open the same durable state and drive real restart recovery.
// The two operating-system stop modes are separate whole-program tries.
func TestHelperKeepsAskMeOverRestart(t *testing.T) {
	for _, rootKind := range []string{"chat", "task"} {
		t.Run(rootKind, func(t *testing.T) {
			oldGate := newL11263Latch()
			root := l11263Script(l11263Delegate(l11263Middle), l11263Claim())
			mid := l11263Script(l11263Delegate(l11263Leaf), taskMailCall2305("2305-old-mid", "Not before restart"))
			leaf := l11263Script(taskMailCall2305("2305-old-leaf", "Not before restart"))
			root.steps[1].wait, mid.steps[1].wait, leaf.steps[0].wait = oldGate.ch, oldGate.ch, oldGate.ch
			h, oldMail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: root, l11263Middle: mid, l11263Leaf: leaf})
			t.Cleanup(oldGate.release)
			old := h.api.agentLoop
			var taskID, rootID string
			if rootKind == "chat" {
				rootID = startChatModel2305(t, h, root, true)
			} else {
				taskID = checkedRecoveryTask2305(t, h)
				w := patchTask(t, h.api, taskID, `{"status":"in_progress"}`)
				require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
				rootID = h.awaitTaskRunSession(t, taskID)
			}
			requireToolReceipt2305(t, root, "delegate-"+l11263Middle)
			midID := l11263DelegateSession(t, root, l11263Middle)
			requireToolReceipt2305(t, mid, "delegate-"+l11263Leaf)
			leafID := l11263DelegateSession(t, mid, l11263Leaf)
			h.requireParent(t, midID, rootID)
			h.requireParent(t, leafID, midID)
			if taskID != "" {
				w := patchTask(t, h.api, taskID, `{"ask_before_approval_steps":false}`)
				require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
				readTaskField2305(t, h, taskID, false)
			}
			ls := old.GetSessionLifecycleStore()
			// Preserve the real in-flight cut, without appending Running after
			// a terminal event or manufacturing an Auto-approve setting.
			cut := session.NewLifecycleStore(t.TempDir())
			for _, sid := range []string{rootID, midID, leafID} {
				rec, err := ls.Load(sid)
				require.NoError(t, err)
				require.Equal(t, session.LifecycleRunning, rec.State, "the cut captures in-flight work")
				require.NoError(t, cut.Persist(rec))
			}
			var taskPath string
			var taskAtCut []byte
			if taskID != "" {
				item, err := h.api.taskStore.Get(taskID)
				require.NoError(t, err)
				require.Equal(t, task.StatusInProgress, item.Status)
				taskPath = filepath.Join(h.api.taskStore.Dir(), taskID+".json")
				taskAtCut, err = os.ReadFile(taskPath)
				require.NoError(t, err)
			}
			cfg, err := old.GetConfig().Clone()
			require.NoError(t, err)
			for _, sid := range []string{leafID, midID, rootID} {
				_, err := old.InterruptSessionHard(sid, agent.ScopeSelfOnly, "end the old fixture loop")
				require.NoError(t, err)
			}
			old.Close()
			require.Empty(t, oldMail.snapshot(), "nothing sent before restart")
			if taskPath != "" {
				require.NoError(t, os.WriteFile(taskPath, taskAtCut, 0o600), "reopen the exact task bytes from before teardown")
			}
			reopenTaskField2305(t, h, cfg, cut.Dir(), taskID, midID, leafID)
		})
	}
}

func reopenTaskField2305(t *testing.T, h *l11263Harness, cfg *config.Config, lifecycleDir, taskID, midID, leafID string) {
	t.Helper()
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al, err := agent.NewAgentLoop(cfg, msgBus, l11263Script())
	require.NoError(t, err, "cold startup restores persisted chat modes from the same home")
	t.Cleanup(func() { al.Close(); gatewaySteerCancellers.Delete(al) })
	ls := session.NewLifecycleStore(lifecycleDir)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(h.api.homePath, "session_messages")), ls)
	stg := &setupAndStartServicesState{ctx: t.Context(), cfg: cfg, homePath: h.api.homePath, agentLoop: al, lifecycleStore: ls, runningServices: &services{}}
	require.NoError(t, stg.mintBootEpoch())
	stg.wireSteerDeps()
	wire := &taskMailWire2305{}
	al.RegisterTool(tools.NewSendEmailTool(tools.EmailTransports{testHarnessWorkspaceMembershipID: wire}))
	reg := newApprovalRegistryV2(64, 10*time.Minute)
	ws := newWSHandler(msgBus, al, "http://localhost:3000")
	ws.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, ws))
	t.Cleanup(func() {
		for _, e := range reg.pendingApprovals() {
			reg.resolve(e.ApprovalID, ApprovalActionCancel, false)
		}
	})
	probes := map[string]*l11263Provider{}
	calls := map[string]string{midID: "2305-resume-mid", leafID: "2305-resume-leaf"}
	for sid, aid := range map[string]string{midID: l11263Middle, leafID: l11263Leaf} {
		inst, ok := al.GetRegistry().GetAgent(aid)
		require.True(t, ok)
		probes[sid] = l11263Script(taskMailCall2305(calls[sid], "Resumed helper"))
		inst.Provider = probes[sid]
	}
	for _, sid := range []string{midID, leafID} {
		actual, set := al.SessionModes().Get(sid)
		require.True(t, set, "cold startup must find the helper's durable Off choice for %s", sid)
		require.False(t, actual)
	}
	if taskID != "" {
		store := agent.GetTaskStore(al)
		agent.ReconcileInterruptedTasks(store)
		item, err := store.Get(taskID)
		require.NoError(t, err)
		require.Equal(t, task.StatusFailed, item.Status, "the original task itself did not resume")
	}
	require.NoError(t, stg.runningServices.SteerDeps.BootHook(t.Context()))
	for sid, call := range calls {
		var card *approvalEntry
		var result string
		require.Eventually(t, func() bool {
			if len(wire.snapshot()) != 0 {
				return true
			}
			for _, e := range reg.pendingApprovals() {
				if e.ToolCallID == call {
					card = e
					return true
				}
			}
			var settled bool
			result, settled = probes[sid].result(call)
			return settled
		}, 15*time.Second, 25*time.Millisecond, "resumed helper %s never reached its email decision", sid)
		require.Empty(t, wire.snapshot(), "neither resumed helper may send without Yes")
		if card != nil {
			require.Equal(t, sid, card.SessionID)
			require.Equal(t, "send_email", card.ToolName)
			continue
		}
		require.NotEmpty(t, taskID, "chat helpers must ask, not return a result: %s", result)
		var refusal map[string]any
		require.NoError(t, json.Unmarshal([]byte(result), &refusal))
		require.Equal(t, "permission_denied", refusal["error"], "a finished task's helper may be refused, never allowed")
		require.Equal(t, "send_email", refusal["tool"])
	}
}
