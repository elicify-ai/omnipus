package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// RE-AIMED to B4 (a) + U1 (CA 13:58Z sort: board + Auto ON/ask-list -> the
// approval is raised in the run chat, pending the person; HC6: Auto is never
// a refusal reason; founder B4 answer A 10 Dec 17:59:58Z): the two remaining
// ADR-092 Auto escalation call sites a person's task run can reach — the
// no-kernel-sandbox gate (founder decision A, 2026-09-24) and an operator
// D3 {action: ask} command rule (ADR-092 D3) — now raise the SAME one
// approval in the run's OWN chat as the network pre-flight does
// (TestTrain3Fix1_AutoShellEscalationInATaskIsTheTaskPlanRefusal), pending
// the person; the person's approve lets the bash call return its result to
// the model and the run settles. The refusal-era canonical trio oracle
// (fixed permanent model message, settled denied transcript row,
// tool.policy.ask.denied audit row) belonged to the #1263 R5 refusal world
// the founder's B4 A superseded for person-started runs; its surviving
// refusal-world home is the scheduled/no-origin forms (CA 09:55Z).
//
// The no-sandbox probe keeps "touch notes/x": a relative-path write outside
// the read-only allowlist, with no absolute path for D7 and no network need
// for D8. The RULE probe keeps "echo rule-ask-control": read-only and safe
// to execute without the operator rule, so deleting the rule branch cannot
// pass by falling through to an indistinguishable no-sandbox ask
// (round-3 CHECK F4). Auto's loop-level rule pin never pre-settles the ask;
// the shell tool's own rule branch must surface it to the person. The
// l11263 harness never runs a real sandbox apply, so the no-sandbox gate
// remains active; the rule probe deliberately clears it.

func TestTrain3Fix1_AutoShellNoSandboxEscalationInATaskIsTheTaskPlanRefusal(t *testing.T) {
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
	entry := h.awaitPersonApprovalFor(t, runSession, "bash")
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

func TestTrain3Fix1_AutoShellRuleAskEscalationInATaskIsTheTaskPlanRefusal(t *testing.T) {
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
	entry := h.awaitPersonApprovalFor(t, runSession, "bash")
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
