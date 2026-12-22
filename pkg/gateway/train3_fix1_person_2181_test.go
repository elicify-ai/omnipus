package gateway

// PERSON-STARTED ASK-THEN-APPROVE FORMS (real integration of the test
// branch's bebead94e5 person forms per CA #cross-team 1583486117594931333 /
// 1583485515565633729, 14:16Z/14:13Z). The landing head's five
// TestTrain3Fix1_* scheduled-refusal tests are kept byte-for-byte in their
// own files; these are the person-started twins as NEW tests with NEW names
// (lead brief ta3-integrate-real.txt step 3), so the refusal oracle and the
// ask oracle coexist exactly as the founder's B4 decision splits them.
//
// WRITTEN RULE each test pins (founder B4 answer A, 10 Dec 2026 17:59:58Z):
//   - Spec: docs/internal/specs/delegation-control-2181-spec.md:199 —
//     "#1263 R5 … is superseded for person-started runs by the founder's B4
//     answer A (10 Dec 2026)"; L197 changes #1263 R1 to "who started the
//     root decides"; L201 is the independent test (Run now asks in the run
//     chat, the schedule refuses).
//   - CA ruling of 16 Dec 2026 (the ca-rulings record), entry 239
//     ("Founder B4 A … supersedes #1263 R5 for person-started runs (spec
//     line 199). Person-started form: one approval for the Ask call in the
//     run's own chat, no refusal."), and :897 (14:16Z conflict proof: add
//     the test-branch person-started forms as new named tests, each citing
//     its rule).
//   - Founder decision record:
//     decision record of 10 Dec 2026 ("ca-2181 brief and #1979 combine"), line 60
//     (Founder Q1 A on B4, 17:59:58Z, + his note; CA answer 18:01Z: an
//     agent-started run from a person's chat asks in that chat; a run with
//     no person to reach — scheduled/heartbeat/verifier — refuses at once).

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// pinNoKernelSandboxFor2181 pins "no enforcing kernel sandbox" for the
// person-started shell-ask rows. Their asks must be decided by the row's own
// escalation class (the no-sandbox gate, D8's network pre-flight, the D3
// operator rule) — never by which host the binary runs on. Without the pin,
// an enforcing boot anywhere earlier in this test binary registers the boot
// turn-policy base (pkg/gateway/sandbox_apply.go::publishTurnPolicyBase calls
// sandbox.RegisterTurnPolicyBase after a successful enforcing Apply), the
// no-sandbox gate goes quiet (it is gated on !sandbox.TurnPolicyBaseInstalled(),
// pkg/tools/shell_no_sandbox_gate.go), and the gate-sourced row silently ran
// its bash with no ask on the GitHub runner — CI run 50953559775 job
// 157300217351, "Condition never satisfied" at :109, green 3/3 on runner-d.
// The pin uses the product's own existing seam (sandbox.RegisterTurnPolicyBase /
// sandbox.RegisteredTurnPolicyBase, pkg/sandbox/turn_policy.go) — the same
// hook pkg/agent/tool_search_levels_without_sandbox_test.go already uses —
// and restores whatever was registered when the row ends. Test code only.
func pinNoKernelSandboxFor2181(t *testing.T) {
	t.Helper()
	if prev, ok := sandbox.RegisteredTurnPolicyBase(); ok {
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(&prev) })
	} else {
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	}
	sandbox.RegisterTurnPolicyBase(nil) // no enforcing kernel sandbox
}

// awaitPersonApprovalFor2181 is the test branch's awaitPersonApprovalFor
// (bebead94e5, harness +12) under a name that cannot clash with the
// landing's helpers: awaitPersonApproval for a non-write_file probe tool —
// the ONE approval is for the NAMED tool and its acting session is the run
// session (the run's own chat — the H-3a model).
func (h *l11263Harness) awaitPersonApprovalFor2181(t *testing.T, runSession, tool string) *approvalEntry {
	t.Helper()
	entry := h.awaitOneAskApprovalFor(t, tool)
	require.Equal(t, runSession, entry.SessionID,
		"B4: the ONE approval is raised in the run's OWN chat (the acting session is the run session); got %q",
		entry.SessionID)
	return entry
}

// B4 (a) + U1 (CA 13:58Z sort: board + Auto ON/ask-list -> the approval is
// raised in the run chat, pending the person; HC6: Auto is never a refusal
// reason; rule citations at this file's header): a person's Board run whose
// bash call needs an Auto-mode escalation (network / filesystem pre-flight,
// or the no-kernel-sandbox gate) raises exactly ONE approval in the run's
// OWN chat and WAITS for the person — never a refusal. The person's approve
// lets the bash call return its result to the model and the run settles.
// The probe curls a CLOSED LOCAL port (127.0.0.1:9) so the approved command
// exercises no external egress and stays deterministic; the escalation
// class (a curl command) is unchanged from the refusal-era twin, which the
// landing head keeps byte-for-byte for scheduled roots.
func TestTrain3Fix1Person_AutoShellEscalationInATaskAsksInRunChat(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	call := l11263Call("approval-shell", "bash", map[string]any{"command": "curl -s --max-time 3 http://127.0.0.1:9/train3-fix1"})
	worker := l11263Script(call, l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApprovalFor2181(t, runSession, "bash")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a)+U1: the shell escalation asks in the person-started run's own chat")
	_, resolvedBeforeAnswer := worker.result("approval-shell")
	require.False(t, resolvedBeforeAnswer,
		"the escalation must stay pending the person, not resolve itself before the answer")
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	_, ok := worker.result("approval-shell")
	require.True(t, ok, "the person's approve lets the bash call return its result to the model")
	h.requireOneApprovalEntryTotal(t)
}

// B4 (a) + U1, no-kernel-sandbox gate (founder decision A, 2026-09-24): the
// same one approval in the run's OWN chat, pending the person (rule
// citations at this file's header). The probe keeps "touch notes/x": a
// relative-path write outside the read-only allowlist, with no absolute
// path for D7 and no network need for D8. The l11263 harness never runs a
// real sandbox apply, so the no-sandbox gate remains active. The refusal-era
// twin is the landing head's
// TestTrain3Fix1_AutoShellNoSandboxEscalationInATaskIsTheTaskPlanRefusal,
// kept byte-for-byte for scheduled roots.
func TestTrain3Fix1Person_AutoShellNoSandboxEscalationInATaskAsksInRunChat(t *testing.T) {
	// This row's ask comes from the no-kernel-sandbox gate alone (a
	// relative-path write: no absolute path for D7, no network need for D8),
	// so the pin is decisive here — the gate must actually be active.
	pinNoKernelSandboxFor2181(t)
	call := l11263Call("nosandbox-shell", "bash", map[string]any{"command": "touch notes/x"})
	worker := l11263Script(call, l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApprovalFor2181(t, runSession, "bash")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a)+U1: the no-sandbox gate's ask is answerable in the person-started run's own chat")
	_, resolvedBeforeAnswer := worker.result("nosandbox-shell")
	require.False(t, resolvedBeforeAnswer,
		"the escalation must stay pending the person, not resolve itself before the answer")
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	_, ok := worker.result("nosandbox-shell")
	require.True(t, ok, "the person's approve lets the bash call return its result to the model")
	h.requireOneApprovalEntryTotal(t)
}

// B4 (a) + U1, operator D3 {action: ask} command rule (ADR-092 D3): the
// same one approval in the run's OWN chat, pending the person (rule
// citations at this file's header). The probe keeps "echo rule-ask-control":
// read-only and safe to execute without the operator rule, so deleting the
// rule branch cannot pass by falling through to an indistinguishable
// no-sandbox ask (round-3 CHECK F4). Auto's loop-level rule pin never
// pre-settles the ask; the shell tool's own rule branch must surface it to
// the person. The refusal-era twin is the landing head's
// TestTrain3Fix1_AutoShellRuleAskEscalationInATaskIsTheTaskPlanRefusal,
// kept byte-for-byte for scheduled roots.
func TestTrain3Fix1Person_AutoShellRuleAskEscalationInATaskAsksInRunChat(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	call := l11263Call("ruleask-shell", "bash", map[string]any{"command": "echo rule-ask-control"})
	worker := l11263Script(call, l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker},
		func(cfg *config.Config) {
			cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
		})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApprovalFor2181(t, runSession, "bash")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a)+U1: the D3 ask-rule escalation is answerable in the person-started run's own chat")
	_, resolvedBeforeAnswer := worker.result("ruleask-shell")
	require.False(t, resolvedBeforeAnswer,
		"the escalation must stay pending the person, not resolve itself before the answer")
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	_, ok := worker.result("ruleask-shell")
	require.True(t, ok, "the person's approve lets the bash call return its result to the model")
	h.requireOneApprovalEntryTotal(t)
}

// B4 (a) audit twin (rule citations at this file's header): a person's
// Board run raises exactly ONE approval for the probe's write_file call in
// the run's OWN chat, the person's approve lets the real write execute, and
// the run settles — and because the call was ASKED, the task-run auto-deny
// audit row must NOT exist for any session (the old S1 row would mean the
// product auto-denied a person's run behind their back). The refusal-era
// twin (the landing head's
// TestTrain3Fix1_TaskRefusalAuditNamesTheActingSession, byte-for-byte)
// pins the scheduled refusal's row instead.
func TestTrain3Fix1Person_TaskRunAuditHasNoAutoDenyRowForThePersonRun(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApproval(t, runSession)
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a): the probe's ask is answerable in the person-started run's own chat")
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the probe must not execute before the person answers")
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data))
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "write_file"),
		"a person-started run is ASKED, never auto-denied: no tool.policy.ask.denied audit row may exist for write_file")
	h.requireOneApprovalEntryTotal(t)
}

// B4 (a) audit twin for a delegated helper (rule citations at this file's
// header): a person's Board run delegates to a helper whose ask-policy
// write_file lands the ask in the RUN's OWN chat (the H-3a rule); the
// person's approve lets the real write execute and the chain settles — and
// no task-run auto-deny audit row may name the helper's session: the helper
// was ASKED and answered by a person, never auto-denied. The refusal-era
// twin (the landing head's
// TestTrain3Fix1_TaskHelperRefusalAuditNamesTheHelperSession, byte-for-byte)
// pins the scheduled refusal's row for the helper instead.
func TestTrain3Fix1Person_HelperAuditHasNoAutoDenyRowForThePersonRun(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	t.Cleanup(gate.release)
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApproval(t)
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the delegated probe must not execute before the person answers")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a): the leaf's ask is answerable in the person-started run's own chat (the H-3a rule)")
	h.answerApproval(t, entry, ApprovalActionApprove)
	h.awaitObservedWithoutPrompt(t, leaf)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the helper's real write_file execute")
	require.Equal(t, l11263Content, string(data))
	leafID := l11263DelegateSession(t, root, l11263Leaf)
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "write_file"),
		"the helper was ASKED in the run chat and answered by the person — no tool.policy.ask.denied audit row may name the helper's session")
	h.awaitHelperTerminal(t, leafID)
	gate.release()
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireOneApprovalEntryTotal(t)
}
