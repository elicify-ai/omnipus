package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// Amendment R4's ordering: a refusal is only the final fallback, not a ban
// on work which an operator rule or existing exact standing grant settles.
func TestL11263B_RuleAndGrantSettledRuns(t *testing.T) {
	for _, route := range []string{"board", "plan"} {
		t.Run(route+"/operator_rule", func(t *testing.T) {
			// A literal, fully classifiable command is required by ADR-092 D3.
			// Shell expansion is deliberately absent: a blind spot still asks.
			call := l11263Call("approval-shell", "bash", map[string]any{"command": "echo 1263-rule"})
			worker := l11263Script(call, l11263Claim())
			h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				cfg.Sandbox.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "echo"}}
			})
			id := h.startRoute(t, route)
			h.awaitTask(t, id)
			result, ok := worker.result("approval-shell")
			require.True(t, ok, "worker must receive the real shell result")
			require.Equal(t, "1263-rule", strings.TrimSpace(result), "operator-settled command must actually execute, not return a refusal quoting its command")
			require.NotContains(t, result, "permission_denied")
		})
		t.Run(route+"/standing_grant", func(t *testing.T) {
			gate := newL11263Latch()
			worker := l11263Script(l11263Write(), l11263Claim())
			worker.steps[0].wait = gate.ch
			h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
			t.Cleanup(gate.release)
			id := h.startCheckedRoute2305(t, route)
			current, err := h.api.taskStore.Get(id)
			require.NoError(t, err)
			require.NotEmpty(t, current.SessionID)
			// Seed the real exact-grant store in the task's own session. The
			// barrier models an existing authorization before its first call;
			// neither the policy resolver nor grant lookup is replaced.
			require.True(t, h.api.agentLoop.ApprovalGrants().Record(current.SessionID, l11263Agent, "write_file", l11263Write().Arguments))
			gate.release()
			h.awaitTask(t, id)
			data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
			require.NoError(t, err)
			require.Equal(t, l11263Content, string(data), "standing grant must be consulted before unattended refusal")
		})
	}
}

// RE-AIMED to B4 (a) + U1 (CA 13:58Z; founder B4 answer A 10 Dec 2026; spec
// L189/L453; R3/R4 invariant kept): a person's Board Run now with Auto ON
// and delete_task ask-listed raises exactly ONE approval — for THAT call on
// THAT victim, in the run's own chat — and it WAITS: Auto never settles an
// ask-list tool. The person's deny answer preserves the victim task, and the
// run still settles.
func TestL11263B_AutoDoesNotApproveAskList_PersonRun_AsksOnce_InRunChat(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
	})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	t.Cleanup(gate.release)
	victim := h.createTask(t, "")
	worker.steps = []l11263ModelStep{
		{call: l11263Call("ask-list", "delete_task", map[string]any{"task_id": victim.Id}), wait: gate.ch},
		{call: l11263Claim()},
	}
	id := h.startRoute(t, "board")
	runSession := h.awaitTaskRunSession(t, id)
	gate.release()
	entry := h.awaitOneAskApprovalFor(t, "delete_task")
	require.Equal(t, victim.Id, entry.Args["task_id"],
		"the ONE approval is for THAT call on THAT victim (Auto never settled it)")
	h.requireApprovalFrameTargets(t, entry, runSession, "the person's Board Run now (ask-list tool)")
	h.awaitApprovalWaits(t, entry)
	h.answerApproval(t, entry, ApprovalActionDeny)
	// The deny's delivery oracle is the model edge receiving the denial for
	// the ask-list call (the person-form equivalent of the old denial-map
	// assert). The provider's observed channel cannot serve here: it closes
	// only for the write_file/shell probe call ids, never for delete_task.
	require.Eventually(t, func() bool {
		_, delivered := worker.result("ask-list")
		return delivered
	}, 15*time.Second, 10*time.Millisecond,
		"the person's deny answer must deliver the denial result to the model edge")
	final := h.awaitTaskAnswered(t, id)
	h.requireTaskOrigin(t, final.SessionID)
	preserved, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "a person's deny answer must preserve the victim task")
	require.Equal(t, victim.Id, preserved.ID)
	h.requireOneApprovalEntryTotal(t)
}

// A live plan member waits before deletion even under Auto; No preserves the victim.
func TestL11263B_AutoDoesNotApproveAskListPlanRunWaits(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
	})
	t.Cleanup(gate.release)
	victim := h.createTask(t, "")
	worker.steps = []l11263ModelStep{
		{call: l11263Call("ask-list", "delete_task", map[string]any{"task_id": victim.Id}), wait: gate.ch},
		{call: l11263Claim()},
	}
	id := h.startRoute(t, "plan")
	gate.release()
	run := h.awaitTaskRunSession(t, id)
	entry := h.awaitOneAskApprovalFor(t, "delete_task")
	require.Equal(t, victim.Id, entry.Args["task_id"])
	h.requireApprovalFrameTargets(t, entry, run, "the live plan member asks before deleting")
	h.requireActiveTaskCard2305(t, id)
	_, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "the task is still present before the answer")
	h.answerApproval(t, entry, ApprovalActionDeny)
	result := awaitL11263Receipt2305(t, worker, "ask-list")
	require.Contains(t, result, "permission_denied", "the person's No reaches the calling model")
	final := h.awaitTaskAnswered(t, id)
	h.requireTaskOrigin(t, final.SessionID)
	require.Equal(t, run, final.SessionID)
	h.requireOneApprovalEntryTotal(t)
	preserved, err := h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "the destructive call must not execute after Deny under Auto")
	require.Equal(t, victim.Id, preserved.ID)
}
