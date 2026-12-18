package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// RE-AIMED to B4 (a) + U1 (CA 13:58Z sort: board + Auto ON/ask-list -> the
// approval is raised in the run chat, pending the person; HC6: Auto is never
// a refusal reason; founder B4 answer A 10 Dec 17:59:58Z; spec L453): a
// person's Board run whose bash call needs an Auto-mode escalation (network
// / filesystem pre-flight, or the no-kernel-sandbox gate) raises exactly ONE
// approval in the run's OWN chat and WAITS for the person — never a
// refusal. The person's approve lets the bash call return its result to the
// model and the run settles. (Name kept from the refusal era for
// traceability with the CA re-aim pack; the re-aimed expectation is this
// comment and the body.) The probe curls a CLOSED LOCAL port (127.0.0.1:9)
// so the approved command exercises no external egress and stays
// deterministic; the escalation class (a curl command) is unchanged.
func TestTrain3Fix1_AutoShellEscalationInATaskIsTheTaskPlanRefusal(t *testing.T) {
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
	entry := h.awaitPersonApprovalFor(t, runSession, "bash")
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
