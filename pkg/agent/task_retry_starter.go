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

import (
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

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
