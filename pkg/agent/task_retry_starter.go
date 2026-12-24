package agent

// task_retry_starter.go — the starter kind a retry keeps (#1261; spec FR-022,
// FR-034, dataset D7). The rule: a retry keeps the starter kind of the run it
// retries, and a person's retry is a person start.
//
//   - planMemberInitiator: a plan member's own Direct authority (a retry carry
//     or a reassignment) wins over the plan's, so a member retry keeps the
//     failed run's tighter allowance (gap 1) and a reassigned step is checked
//     against its reassigner, not the plan's approval (gap 2).
//   - retryCarryKeepsSelfExemption: a self-created task's retry keeps the
//     stored self exemption its failed run started under (gap 3).
//   - continuesPersonStartedRun: an automatic start that continues a run a
//     person started is a person start (gap 4).
//   - continueRetriedRun: the automatic retry continues the failed attempt's
//     open run in the retry's own session (gap 4, CA ruling Q1 A).

import (
	"errors"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// continueRetriedRun moves the failed attempt's open run onto the retry's
// session, so the run is found by the session that is running now (the
// attendance router, the redirect stop and the screens all look a run up by
// its session). It applies only to the automatic retry of the same run: the
// task has consumed an attempt and its open run is still bound to the failed
// attempt's session, failedSession. Only the run's session changes.
//
// No open run bound to failedSession (none was opened, or it was closed) is
// not a retry of an open run: the start opens its own run as before. A run
// store failure is logged as an error and the start goes on, as openRun
// treats run history (task_executor_run.go::openRun); the run then stays on
// the failed session, so the retry's attendance falls back to unattended
// (approval-needing commands refused), never to a wrong chat.
func (te *TaskExecutor) continueRetriedRun(t *task.Task, failedSession, retrySession string) {
	if te == nil || te.store == nil || t == nil || t.AttemptCount == 0 ||
		failedSession == "" || retrySession == "" || failedSession == retrySession {
		return
	}
	run, err := te.store.RebindOpenRun(t.ID, failedSession, retrySession)
	switch {
	case err == nil:
		logger.InfoCF("task_executor", "retry continues the failed attempt's run in its own session",
			map[string]any{"task_id": t.ID, "run_id": run.RunID, "from_session": failedSession, "to_session": retrySession})
	case errors.Is(err, task.ErrRunNotFound), errors.Is(err, task.ErrRunAlreadyClosed):
		logger.InfoCF("task_executor", "retry has no open run of the failed attempt to continue; it opens its own",
			map[string]any{"task_id": t.ID, "from_session": failedSession, "reason": err.Error()})
	default:
		logger.ErrorCF("task_executor", "could not move the failed attempt's run to the retry's session; the retry runs unattended",
			map[string]any{"task_id": t.ID, "from_session": failedSession, "to_session": retrySession, "error": err.Error()})
	}
}

// planMemberInitiator is the authority a plan member's start runs under: the
// member's own Direct initiator when it carries one, otherwise the plan's
// initiating agent (nil when a person approved or played the plan). A Direct
// initiator on a member is authority that a later step put there — the failed
// run's carried authority (consumeTaskAttempt) or the agent that reassigned the
// step (pkg/tools/task.go::applyReassignment) — and the plan's approval does not
// stand in for it.
func planMemberInitiator(t *task.Task, planInitiator *task.Initiator) *task.Initiator {
	if t != nil && t.Initiator != nil && t.Initiator.Direct {
		return t.Initiator
	}
	return planInitiator
}

// retryCarryKeepsSelfExemption reports whether a retry's carried authority
// keeps the founder-allowed self exemption (ruling F13): the task was created
// by its own assignee (a stored, non-Direct self initiator, the exemption the
// automatic start used) and the failed run was started by that same agent. The
// carried budget still applies; only the self-edge requirement stays waived, as
// it would for any automatic start of this task.
func retryCarryKeepsSelfExemption(t *task.Task, carried *task.Initiator) bool {
	if t == nil || carried == nil || t.Initiator == nil {
		return false
	}
	stored := t.Initiator
	return !stored.Direct && stored.AgentID == t.AgentID && carried.AgentID == t.AgentID
}

// continuesPersonStartedRun reports whether an automatic start of t continues
// a run a person started: t's open, non-occurrence run is a manual run whose
// session's lifecycle record names no initiating agent. Any read failure, a
// missing record or an agent-started run answers false, so the start falls
// back to the task's stored authority — the stricter check.
func (te *TaskExecutor) continuesPersonStartedRun(t *task.Task) bool {
	if t == nil || t.PlanID != "" {
		return false
	}
	ls := te.getLifecycleStore()
	if ls == nil {
		return false
	}
	runs, err := te.store.ListRuns(t.ID)
	if err != nil {
		logger.WarnCF("task_executor", "could not read the task's runs to tell who started the open run; using the stored authority",
			map[string]any{"task_id": t.ID, "error": err.Error()})
		return false
	}
	for i := range runs {
		r := &runs[i]
		if !r.IsOpen() || r.OccurrenceMs != nil || r.Kind != task.RunKindManual || r.SessionID == "" {
			continue
		}
		rec, lerr := ls.Load(r.SessionID)
		if lerr != nil {
			logger.WarnCF("task_executor", "could not read the open run's record to tell who started it; using the stored authority",
				map[string]any{"task_id": t.ID, "session_id": r.SessionID, "error": lerr.Error()})
			return false
		}
		return rec.InitiatedBy == nil
	}
	return false
}
