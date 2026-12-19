package agent

// M2 gap test (checker report /workspace/logs/2181/e2e4-check/FINAL-REPLY-check-e2e4.md,
// section 7 M2, SURVIVED): the vetoed-secret helper
// secret_request_steering.go::noteVetoedSecretIntoFinishedRun may show the
// finished-task line only when the run's task or plan root has FINISHED. The
// frozen Control (Test2181Frozen_Control_StoppedRunLiveTask_KeepsRefusal_NoNotice)
// reaches the stopped-run-of-open-task state through a lifecycle-only stop, so
// the request is never vetoed, the helper is never reached, and removing the
// finished-root guard killed nothing (mutant M2 survived, OPEN).
//
// This test drives the VETOED form of that same state: the request is
// submitted; a REAL person Stop of the run goes through the real route
// (AgentLoop.StopSession), whose cascade runs the secret-stop-intent observer
// BEFORE stampStop — "a fresh explicit Stop still vetoes a pending secret
// continuation when the lifecycle stop is already landed"
// (steer_cancel.go::SteerCanceller.cascade.process) — so Registry.Stop sets
// ResumeStopped on the submitted request; an already-landed stop is
// skipped-terminal, the parked turn is not cancelled, and the TASK IS STILL
// OPEN. Then the secret wake is delivered.
//
// Oracle (CA rulings 2026-12-18 06:02Z and 2026-12-19 13:56Z; docs row "A
// stopped run whose task is still open does not show this line"): the
// continuation keeps the retryable refusal (an error is returned), the
// finished-task line "Your secret is saved. This task has finished, so I
// can't ask you to approve steps in it. To use the secret, start a new task."
// appears in NO chat (the run's chat keeps the bare line, the root/save chat
// the Task-prefixed form — neither may exist here), the run makes zero model
// calls after the Stop, and the secret value appears nowhere. Under mutant M2
// (the finished-root guard removed) the vetoed continuation is mis-served the
// finished-task line, so this test fails at the no-line assert.

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func Test2181Frozen_VetoedStopOpenTask_KeepsRefusal_NoLine_NoCalls(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	wake := r.submit(t)
	// Land the lifecycle stop the session-level way (the Control's helper):
	// the run record is Stopped, the parked turn stays parked, the task is
	// untouched and still open.
	r.stopRunLandsStopped(t)
	require.False(t, r.f.al.classifySessionChain(r.sid, "").RootFinished,
		"instrument: the task is still open before the person's Stop")
	// The person's REAL Stop of the run goes through the real route. Its
	// traversal visits the already-landed run and vetoes the submitted
	// continuation (Registry.Stop -> ResumeStopped); the already-landed stop
	// is skipped-terminal, so the parked turn is not cancelled and the task
	// stays open.
	res, stopErr := r.f.al.StopSession(context.Background(), StopRequest{
		SessionID: r.sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "frozen2181-person"},
		Channel:   "web",
		Cause:     session.StopCauseStop,
	})
	require.NoError(t, stopErr, "the person's real Stop of the run must be accepted")
	require.True(t, res.rootStopAccepted(r.sid), "instrument: the Stop reached the run itself")
	vetoRec, err := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, err)
	require.True(t, vetoRec.ResumeStopped,
		"the real Stop must have vetoed the submitted request (ResumeStopped) — without the veto this test proves nothing")
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped(), "the run stays stopped after the real Stop")
	got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, err)
	require.False(t, task.IsTerminal(got.Status),
		"the run's task is STILL OPEN (not finished, not cancelled)")
	require.False(t, r.f.al.classifySessionChain(r.sid, "").RootFinished,
		"instrument: the root is unfinished — the finished-root guard must refuse the line here")

	// Deliver the secret wake into the vetoed, stopped, open-task run.
	_, _, runErr := r.f.al.processSecretResume(context.Background(), wake)

	// ORDER IS DELIBERATE (M2 sensitivity): the no-line asserts fire FIRST —
	// under mutant M2 the vetoed continuation is mis-served the finished-task
	// line instead of the refusal, so this is the assert that kills it.
	exact, prefixed, raw := r.noticeLines(t)
	require.Zero(t, exact,
		"CA 06:02Z/13:56Z (docs row): a stopped run whose task is still open does not show the finished-task line")
	require.Zero(t, prefixed, "no finished-task notice entry may exist in the run chat")
	require.NotContains(t, raw, frozen2181SecretNotice)
	rootExact, rootPrefixed, rootRaw := r.noticeLinesIn(t, r.f.root)
	require.Zero(t, rootExact, "the finished-task line appears in NO chat — not in the root (save) chat either")
	require.Zero(t, rootPrefixed, "no finished-task notice entry may exist in the root chat")
	require.NotContains(t, rootRaw, frozen2181SecretNotice,
		"no form of the finished-task line may appear in the root chat")
	require.Error(t, runErr, "the vetoed continuation keeps the retryable refusal, never a served wake")
	require.Len(t, r.f.provider.calls(r.sid), 1,
		"the run makes zero model calls after the Stop: the parked pre-Stop call is the only one")
	r.requireNoSecretValue(t, "", "", runErr, nil, slogs, zlogs)
}
