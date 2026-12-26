package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// #2181 B4 case (a) for each Auto shell escalation kind (CA 06:55Z): a task a
// person started from the Board asks in that run's own chat when its bash
// call needs approval — the network pre-flight escalation, the no-kernel-
// sandbox gate and an operator {action: ask} command rule. The same three
// probes as the Train3Fix1 refusal tests (which start as scheduled runs, case
// (c)); only who started the run differs. Expected values come from the spec
// (US-4 row T2: the approval goes to that run's own chat) and the H-3a card
// rule (frame root_session_id ?? session_id).
//
// Helpers here use only harness parts that exist on the release base, so the
// file compiles there and its red is the product's, not a missing helper.

func TestShellPersonRun2181_NetworkEscalation_AsksInRunChat(t *testing.T) {
	shellPersonRun2181(t, "approval-shell", "curl -s https://example.com/train3-fix1")
}

func TestShellPersonRun2181_NoSandboxEscalation_AsksInRunChat(t *testing.T) {
	shellPersonRun2181(t, "nosandbox-shell", "touch notes/x")
}

func TestShellPersonRun2181_RuleAskEscalation_AsksInRunChat(t *testing.T) {
	shellPersonRun2181(t, "ruleask-shell", "echo rule-ask-control", func(cfg *config.Config) {
		cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
	})
}

func shellPersonRun2181(t *testing.T, callID, command string, configure ...func(*config.Config)) {
	t.Helper()
	call := l11263Call(callID, "bash", map[string]any{"command": command})
	worker := l11263Script(call, l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, configure...)
	// The gateway's real main resolver, so the card target is checked with the
	// live parent chain present (as in TestL11263B_TaskStart_PersonRun_*).
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)

	var runSession string
	require.Eventually(t, func() bool {
		current, err := h.api.taskStore.Get(created.Id)
		if err != nil {
			return false
		}
		runSession = current.SessionID
		return runSession != ""
	}, 10*time.Second, 10*time.Millisecond, "the person's run opens its own chat")

	var entry *approvalEntry
	require.Eventually(t, func() bool {
		if pending := h.reg.pendingApprovals(); len(pending) >= 1 {
			entry = pending[0]
			return true
		}
		_, refused := worker.result(callID)
		return refused // fail fast below if the call was answered without a card
	}, 20*time.Second, 20*time.Millisecond, "B4 (a): the bash call must raise an approval")
	if res, answered := worker.result(callID); answered && entry == nil {
		t.Fatalf("B4 (a): a person-started run must ask, not refuse; the call got: %s", res)
	}
	require.NotNil(t, entry, "B4 (a): one approval for the bash call")
	require.Len(t, h.reg.pendingApprovals(), 1, "B4 (a): exactly one approval")
	require.Equal(t, "bash", entry.ToolName)
	require.Equal(t, runSession, entry.SessionID, "B4 (a): the approval is raised in the run's own chat")
	require.Equal(t, runSession, shellPersonRun2181CardTarget(t, h, entry.ApprovalID),
		"B4 (a): the card is shown in the run's own chat")
	_, answered := worker.result(callID)
	require.False(t, answered, "the call waits for the person; it is not refused")

	ok, _ := h.reg.resolveAnswer(entry.ApprovalID, ApprovalActionDeny, false, "mia", nil, 0)
	require.True(t, ok, "the production resolution entry settles the approval")
	deadline := time.Now().Add(20 * time.Second)
	for {
		current, err := h.api.taskStore.Get(created.Id)
		require.NoError(t, err)
		if task.IsTerminal(current.Status) {
			break
		}
		require.True(t, time.Now().Before(deadline), "the run must settle after the person answers; status=%s", current.Status)
		time.Sleep(10 * time.Millisecond)
	}
	h.api.taskExecutor.Drain(10 * time.Second)
	res, got := worker.result(callID)
	require.True(t, got, "the worker gets the person's answer")
	require.False(t, strings.Contains(res, "nobody can be asked"), "a person's Deny, never the case (c) refusal: %s", res)
}

// shellPersonRun2181CardTarget waits for exactly one tool_approval_required
// frame for approvalID and returns its target chat (root_session_id ??
// session_id, the H-3a rule).
func shellPersonRun2181CardTarget(t *testing.T, h *l11263Harness, approvalID string) string {
	t.Helper()
	var found map[string]any
	count := 0
	deadline := time.After(5 * time.Second)
	var settle <-chan time.Time
drain:
	for {
		select {
		case raw := <-h.tab.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame["type"] == "tool_approval_required" {
				count++
				found = frame
			}
			settle = time.After(250 * time.Millisecond)
		case <-settle:
			break drain
		case <-deadline:
			break drain
		}
	}
	require.Equal(t, 1, count, "exactly one tool_approval_required frame")
	require.Equal(t, approvalID, found["approval_id"], "the frame is the bash call's approval")
	target := found["root_session_id"]
	if target == nil {
		target = found["session_id"]
	}
	s, _ := target.(string)
	return s
}
