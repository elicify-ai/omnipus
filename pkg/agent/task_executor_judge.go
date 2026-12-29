// task_executor_judge.go: Claim, verdict and completion contract for a finished attempt

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// supersedeTaskSession closes out a retry-attempt's own session when the
// goal loop moves on to a fresh attempt (M6, UAT 2026-07-31):
// consumeTaskAttempt's restart mints a BRAND NEW session for the
// next attempt (createTaskSessionSync's sessStore.NewSession, reached again
// when the caller's deferred closure re-enters ExecuteTask) but never closed
// out the PREVIOUS attempt's session — only the FINAL attempt's session was
// ever touched, by completeTaskWithResult's direct SetMeta(StatusArchived) +
// finalizeTaskLifecycle. Every intermediate, superseded attempt kept
// session.StatusActive permanently, misleading anything that counts or
// reconciles active work (the sessions list, usage accounting, orphan
// sweeps).
//
// This is a DIRECT SetMeta call — the same shape completeTaskWithResult uses
// for its own terminal write — rather than relying solely on
// transitionTaskLifecycle's mediator (session.TransitionSession):
// transitionTaskLifecycle no-ops ENTIRELY (including its UnifiedMeta mirror)
// when te.getLifecycleStore() returns nil, which a TaskExecutor can validly
// run without (test harnesses, and any caller that has not wired the S2
// durable lifecycle store) — a fix that only worked when that store happens
// to be configured would silently fail to close out the session in exactly
// the configurations most likely to go unnoticed. The direct SetMeta below
// is called unconditionally (whenever sessStore is available at all); the
// transitionTaskLifecycle call alongside it is best-effort, mirroring the
// durable S2 record too when that store IS wired, exactly like
// completeTaskWithResult's own belt-and-suspenders dual write.
//
// session.StatusActive (via LifecycleStopped — sub-agent control plane ADR
// D4/MAJ-009: stopped stays coarse-active, no mirror write for this state
// via lifecycle_bridge.go's canonical mapping) rather than StatusArchived or
// StatusFailed: this attempt didn't error out and the TASK itself has not
// been judged failed (nextStatus is `next`, not `failed`) — the session's
// own life simply ended in favor of a new attempt, the same "stopped, not
// cleanly completed" shape a genuine execution error or a user Stop already
// use (but a stopped session is resumable and stays active, never the
// retired StatusInterrupted), rather than the "intentionally closed" shape
// StatusArchived captures for a task that actually reached a terminal
// outcome. This is an explicit write (not a no-op) so a session whose
// status had drifted away from active for any other reason still converges.
func (te *TaskExecutor) supersedeTaskSession(agentID, taskSessionID string) {
	if taskSessionID == "" {
		return
	}
	if sessStore := te.agentLoop.GetSessionStore(); sessStore != nil {
		statusActive := session.StatusActive
		if setErr := sessStore.SetMeta(taskSessionID, session.MetaPatch{Status: &statusActive}); setErr != nil {
			logger.WarnCF("task_executor",
				"goal-loop: could not mark superseded attempt's session active",
				map[string]any{"session_id": taskSessionID, "error": setErr.Error()})
		}
	}
	// cause=restart: no cascade/stamp precedes this write — the goal loop
	// is retiring THIS attempt's session in favor of a freshly-minted one
	// for the next attempt (consumeTaskAttempt), the same "superseded by a
	// fresh start" shape D2/D6's restart cause names for boot recovery; no
	// session.Principal performed this, the goal loop itself did.
	note := &session.StopNote{At: time.Now().UTC(), By: session.StopActorSystem, Cause: session.StopCauseRestart}
	te.transitionTaskLifecycle(taskSessionID, session.LifecycleStopped, "", note)
}

// buildSteeringText renders the feedback fed forward into the next attempt.
func buildSteeringText(claimSummary string, verdict *task.JudgeVerdict) string {
	if verdict == nil {
		// No-signal case: the composed "no completion signal" reason IS the
		// steering — there is no per-criterion breakdown to report.
		return claimSummary
	}
	var sb strings.Builder
	sb.WriteString("The judge reviewed your last attempt and found it UNMET:\n")
	for _, c := range verdict.PerCriterion {
		if !c.Met {
			fmt.Fprintf(&sb, "- criterion %s: %s\n", c.CriterionID, c.Reason)
		}
	}
	return sb.String()
}

// wakeOwnerAttemptsExhausted wakes the task's owning agent via the
// async-notifier (FR-044/async_notifier.go) once the goal loop's attempts
// are exhausted. Falls back to a "system"/"task:<id>" destination when the
// task has no SourceChannel/SourceChatID (e.g. a board/REST-created task) —
// AsyncNotifier.Notify rejects an empty destination outright (FR-N7).
func (te *TaskExecutor) wakeOwnerAttemptsExhausted(t *task.Task, taskSessionID, handover string) {
	channel, chatID := t.SourceChannel, t.SourceChatID
	if channel == "" || chatID == "" {
		channel, chatID = "system", "task:"+t.ID
	}
	notifyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	content := fmt.Sprintf(
		"Task %q (%s) exhausted its goal-loop attempts and needs your attention.\n\n%s",
		t.Title, t.ID, handover,
	)
	if notifyErr := te.agentLoop.asyncNotifier.Notify(notifyCtx, AsyncNotifyEvent{
		Channel:             channel,
		ChatID:              chatID,
		AgentID:             t.AgentID,
		TranscriptSessionID: taskSessionID,
		SourceKind:          "task_goal_loop",
		Content:             content,
		// The task record stores no provenance yet: unresolved (I-2).
		Provenance: bus.UnresolvedProvenance(),
	}); notifyErr != nil {
		logger.WarnCF("task_executor", "goal-loop: could not wake owner on attempts-exhausted",
			map[string]any{"task_id": t.ID, "error": notifyErr.Error()})
	}
}

// writeJudgeVerdictTranscript writes verdict as a dedicated judge_verdict
// transcript entry (FR-056, EntryTypeJudgeVerdict) alongside the worker's own
// ADR-043 completion marker so the two can never silently disagree (ADR §6).
func (te *TaskExecutor) writeJudgeVerdictTranscript(t *task.Task, taskSessionID string, verdict *task.JudgeVerdict) {
	if taskSessionID == "" || verdict == nil {
		return
	}
	// Resolved by SESSION, not by agent: an ADR-091 launcher-minted task
	// session lives in the shared store, and writing it through the agent's
	// own legacy store drops the verdict (AppendTranscriptStrict refuses a
	// session it does not hold) — after which GET /tasks/{id}/verdicts has
	// nothing to read back. See AgentLoop.taskSessionStore.
	sessStore := te.agentLoop.GetSessionStore()
	if sessStore == nil {
		return
	}
	payload, merr := json.Marshal(verdict)
	if merr != nil {
		logger.WarnCF("task_executor", "goal-loop: could not marshal judge verdict for transcript",
			map[string]any{"task_id": t.ID, "error": merr.Error()})
		return
	}
	if appendErr := sessStore.AppendTranscriptStrict(taskSessionID, session.TranscriptEntry{
		ID:        fmt.Sprintf("%s-judge-%d", t.ID, verdict.Round),
		Type:      session.EntryTypeJudgeVerdict,
		Role:      "system",
		Content:   string(payload),
		AgentID:   verdict.JudgeAgentID,
		Timestamp: time.Now().UTC(),
	}); appendErr != nil {
		taskGoalTranscriptWriteFailures.Add(1)
		logger.WarnCF("task_executor", "goal-loop: judge verdict transcript write failed",
			map[string]any{"task_id": t.ID, "session_id": taskSessionID, "error": appendErr.Error()})
		return
	}
	// Live push, ONLY once the entry above is durably saved (mirrors
	// recordGoalOutcome's ordering, goal_outcome.go): the WS forwarder
	// (websocket.go's EventKindJudgeVerdict case) turns this into a live
	// generated.JudgeVerdictFrame carrying taskSessionID as session_id, so
	// the SPA can anchor the card in this task's run session thread — not
	// just the GLOBAL ActivityPanel.
	te.agentLoop.emitEvent(EventKindJudgeVerdict, EventMeta{Source: "task_executor", AgentID: t.AgentID},
		JudgeVerdictPayload{SessionID: taskSessionID, Verdict: *verdict})

	// ADR-091 FR-B-017/I-5 (AS-12): a not-met verdict is ALSO delivered
	// upward as a goal_status SessionMessage — steer_frames.go's shared body,
	// a no-op for a MET verdict or an unsteered session.
	te.agentLoop.deliverGoalVerdictUpward(context.Background(), taskSessionID, verdict)
}

// runEndReason says why a run ended besides its result, for the two endings that
// need it.
type runEndReason struct {
	cancel task.CancelReason // a person stopped the run
	agent  string            // the agent itself reported that it cannot go on: its reason
}

// completeTaskWithResult marks task t terminal — Done when success is true,
// Failed otherwise — with the given result text, archives its session (if
// any), and runs the shared post-completion hooks (status-changed event,
// parent follow-up, and — for a Done status only, per onTaskComplete's own
// gate — blocked-dependent advance) plus source-channel notification. It is
// the one terminal writer for a task run's outcome (task_run_loop.go): an
// upheld claim (done); a blocked or waiting claim, a Judge that cannot run or
// a run that was never dispatched (failed, no attempt used); and the handover
// once the task's attempts are spent (failed).
//
// The success parameter is deliberately a plain bool, not a task.Status
// (review C1): completeTaskWithResult only ever writes one of the two
// terminal statuses, so narrowing the signature to "success or not" makes
// writing a non-terminal status here a compile error instead of a
// reviewable-but-possible mistake.
//
// expected is the on-disk status the caller believes t is CURRENTLY at
// (ADR-052 FR-014/§6.4(b) TOCTOU fix, 7-reviewer + architect gate): every
// call site reached this function after some earlier, possibly-unlocked
// work (a judge/verifier turn, an attempt-increment write) during which a
// concurrent Stop could have moved the task out from under it. The write
// below is a compare-and-swap (UpdateIfStatus) against expected rather than
// a plain Update — on a conflict (the task is no longer at expected, most
// commonly because StopTask/StopPlan already moved it to
// failed+stopped_by_user) the completion is DROPPED: logged, no session
// archive, no onTaskComplete/notifySourceChannel side effects, and — via
// the returned bool — no owner-wake either at call sites that gate one on
// it. This is the same "drop the stale outcome, never resurrect or
// silently overwrite a Stop" contract taskVerdictStillApplicable's
// pre-existing fast-path already documents; the CAS makes it authoritative
// (belt-and-suspenders) rather than relying solely on that earlier,
// separately-timed re-check. Returns whether the write actually landed.
//
// because is optional; any further values are ignored. Its cancel reason, used
// only by a person's Stop of the run (endTaskStoppedTurn), is written
// in the same terminal write. Its agent reason is only passed on to the
// notification (publishTaskOutcome).
func (te *TaskExecutor) completeTaskWithResult(
	t *task.Task, taskSessionID string, expected task.Status, success bool, result string, run *activeRun,
	because ...runEndReason,
) (applied bool) {
	var why runEndReason
	if len(because) > 0 {
		why = because[0]
	}
	status := task.StatusDone
	if !success {
		status = task.StatusFailed
	}
	if success && strings.TrimSpace(result) == "" {
		status = task.StatusFailed
		result = "empty_answer: the task produced no result"
	}
	sessStore := te.agentLoop.GetSessionStore()
	now := time.Now().UTC().Format(time.RFC3339)
	patch := task.Patch{
		Status:      &status,
		Result:      &result,
		CompletedAt: &now,
	}
	if why.cancel != "" {
		patch.CancelReason = &why.cancel
	}
	final, uerr := te.store.UpdateIfStatus(t.ID, expected, patch)
	if uerr != nil {
		if errors.Is(uerr, task.ErrStatusConflict) {
			logger.WarnCF("task_executor",
				"goal-loop: dropping completion outcome — task left its expected status concurrently "+
					"(Stop landed); the task's own outcome is authoritative",
				map[string]any{"task_id": t.ID, "expected_status": string(expected), "target_status": string(status)})
			// M5 + FR-020/BDD-06.3: the Task mirror write was dropped because a
			// concurrent Stop (or another writer) ended the task, and THAT
			// outcome is authoritative. Close the run with it — not with the
			// late outcome this call was asked to write — and send the one
			// terminal notice for that authoritative outcome.
			if cur, getErr := te.store.Get(t.ID); getErr == nil && task.IsTerminal(cur.Status) {
				te.deliverTaskCompletionUpward(context.Background(), cur, run)
				te.closeRun(t.ID, run, cur.Status, cur.Result)
				te.publishOtherWriterOutcome(cur) // T-37, U1L-02
			} else {
				te.closeRun(t.ID, run, status, result)
			}
			return false
		}
		// Known, accepted limitation (ADR-043 §3): the task is left stuck at
		// whatever non-terminal status it had before this call (typically
		// in_progress) — we do not retry and we do not force a second write
		// with a synthesized failure status. A persistent store failure here
		// (disk full, permissions, corrupt file) would very likely fail a
		// retry identically, and forcing a follow-up write risks compounding
		// a partially-written/corrupted task file rather than recovering it.
		// An operator must notice this ERROR log and manually resolve the
		// stuck task (e.g. via a direct store fix or `omnipus` CLI update).
		logger.ErrorCF("task_executor", "Completion update failed",
			map[string]any{"task_id": t.ID, "status": string(status), "error": uerr.Error()})
		// M5: close the run here too — unlike the Task mirror, run-history has
		// nowhere else to record this completion, and there is no reaper
		// backstop to fall back on if we leave it in_progress.
		te.closeRun(t.ID, run, status, result)
		return false
	}
	if taskSessionID != "" && sessStore != nil {
		statusArchived := session.StatusArchived
		if setErr := sessStore.SetMeta(taskSessionID, session.MetaPatch{Status: &statusArchived}); setErr != nil {
			logger.WarnCF("task_executor", "Meta update failed",
				map[string]any{"task_id": t.ID, "error": setErr.Error()})
		}
	}
	// I-5 terminal ordering: append and wake the deterministic upward entry
	// before making the lifecycle record terminal. Boot recovery can repair a
	// crash after this point; the reverse order can strand a terminal child
	// whose result never reached its steering session.
	te.deliverTaskCompletionUpward(context.Background(), final, run)

	// FR-118/G-13: this is completeTaskWithResult's own terminal write —
	// mirror it onto the durable lifecycle record (see finalizeTaskLifecycle's
	// doc comment). Placed AFTER the CAS write above lands (never on the
	// dropped-conflict early returns), exactly like the UnifiedMeta archive
	// this line sits next to.
	te.finalizeTaskLifecycle(taskSessionID, status)
	// GOAL-FR-015/FR-027/FR-028: end the paired goal record with its task.
	// Placed with finalizeTaskLifecycle — AFTER the CAS write above lands and
	// never on the dropped-conflict early returns, because a dropped write
	// means some OTHER writer owns this task's outcome and will end the goal
	// record itself. `final` is read back from the store, so CancelReason is
	// whatever actually persisted rather than whatever this call was handed.
	// A person's Stop in the run's chat (#2181 F1) persists stopped_by_user,
	// so its goal record stays active exactly as after a board Stop (MAJ-003:
	// a stop is not an adjudication) and a restart runs the goal loop (CA
	// ruling 21 Dec 2026 18:04Z).
	terminateTaskGoalRecord(t.ID, final.Status, final.CancelReason, result)
	te.closeRun(t.ID, run, status, result)
	// #2181 2(b): the lifecycle is terminal and the run is closed, so a
	// person's message accepted while the run was ending revives the run
	// now, exactly as a slightly later message does (a failure is surfaced).
	te.settleRunEndInput(taskSessionID)
	te.recordEvidenceBoundary(final)
	te.onTaskCompleteAfterUpwardDelivery(final)
	te.notifySourceChannel(final)
	te.publishTaskOutcomeForRun(final, result, run, why.agent)
	return true
}

// recordEvidenceBoundary takes the write-set-scoped boundary commit for a task
// that has just reached a terminal state (D13/G-12, E.4). This is the PRODUCER
// half of Play-from-commit: without it LastMemberCommit resolves "" forever and
// Play silently degrades to a fresh attempt.
//
// Deliberately best-effort and non-fatal — the task has ALREADY been written
// terminal by the caller, so a broken evidence repo must not retroactively fail
// it. Every outcome is logged so an operator can tell "no evidence recorded"
// from "evidence recorded", which is exactly the signal whose absence made the
// unwired state invisible.
func (te *TaskExecutor) recordEvidenceBoundary(t *task.Task) {
	evidence := te.getEvidenceCommitter()
	if evidence == nil || t == nil {
		return
	}
	res, recorded, err := evidence.CommitTaskBoundary(t)
	switch {
	case err != nil:
		logger.WarnCF("task_executor", "evidence boundary commit failed — Play will fall back to a fresh attempt",
			map[string]any{"task_id": t.ID, "workspace_id": t.WorkspaceID, "error": err.Error()})
	case !recorded:
		// Nothing to record (no workspace, no write set, unmaterialized work
		// dir). Normal for every non-plan-member task — stay quiet at debug.
		logger.DebugCF("task_executor", "evidence boundary: nothing to record",
			map[string]any{"task_id": t.ID})
	case res.Skipped:
		logger.InfoCF("task_executor", "evidence boundary skipped",
			map[string]any{"task_id": t.ID, "reason": res.SkipReason})
	default:
		logger.InfoCF("task_executor", "evidence boundary commit recorded",
			map[string]any{
				"task_id": t.ID, "commit": res.Hash, "files": len(res.Committed),
				"contention": len(res.Contention), "excluded_for_secret": len(res.ExcludedForSecret),
			})
	}
}

// SetEvidenceCommitter installs the boundary-commit producer (D13/G-12). Wired
// at the gateway boot seam next to PlanEngine.SetCommitResolver; leaving it
// unset disables evidence recording without affecting task execution.
//
// Guarded by mu (fix-wave finding #3): the gateway starts dispatch (via
// newTaskExecutor) before this late-binding boot-seam call lands, so a
// concurrent recordEvidenceBoundary read on another goroutine must never race
// this write — see the evidence field's own doc comment.
func (te *TaskExecutor) SetEvidenceCommitter(c evidenceCommitter) {
	te.mu.Lock()
	te.evidence = c
	te.mu.Unlock()
}

// getEvidenceCommitter returns the installed evidence committer (nil if
// unset), guarded by mu so a concurrent SetEvidenceCommitter never races a
// goroutine reading it mid-dispatch. Mirrors getLifecycleStore exactly.
func (te *TaskExecutor) getEvidenceCommitter() evidenceCommitter {
	te.mu.Lock()
	defer te.mu.Unlock()
	return te.evidence
}

// notifySourceChannel sends a compact task result back to the originating
// channel. Only sends for terminal statuses.
//
// ADR-091 boundary 9 (FR-B-001): a steered task session's
// audience is never the user — its steering session hears about completion
// through deliverTaskCompletionUpward (onTaskComplete), not this channel
// notification. audienceFor also calls steer.BoundaryObserver.Observe
// before this decision is acted on (FR-B-014).
func (te *TaskExecutor) notifySourceChannel(t *task.Task) {
	if t.SourceChannel == "" || t.SourceChatID == "" {
		return
	}
	if te.agentLoop.bus == nil {
		logger.WarnCF("task_executor", "Cannot notify source channel — message bus is nil",
			map[string]any{"task_id": t.ID, "channel": t.SourceChannel})
		return
	}
	if !task.IsTerminal(t.Status) {
		return
	}
	if te.agentLoop.audienceFor(context.Background(), steer.BoundaryTaskResultNotification, t.SessionID) != steer.AudienceUser {
		return
	}

	msg := fmt.Sprintf("**%s** — %s", t.Title, t.Status)
	if t.Result != "" {
		result := t.Result
		if len(result) > 500 {
			result = result[:497] + "..."
		}
		msg += "\n\n" + result
	}

	notifyCtx, notifyCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer notifyCancel()
	if err := te.agentLoop.bus.PublishOutbound(notifyCtx, bus.OutboundMessage{
		Channel: t.SourceChannel,
		ChatID:  t.SourceChatID,
		Content: msg,
	}); err != nil {
		logger.WarnCF("task_executor", "Could not notify source channel",
			map[string]any{"task_id": t.ID, "channel": t.SourceChannel, "error": err.Error()})
	}
}

// onTaskComplete handles post-completion logic: the upward wake to a
// steered task's OWN steering session (per child, as it finishes — never
// batched behind siblings) + the blocked_by auto-advance (dispatch tasks
// whose deps are now all done).
func (te *TaskExecutor) onTaskComplete(t *task.Task) {
	// A status change made outside a run (update_task) has no run and so no
	// recipients: nothing is delivered (U6 FR-020).
	te.deliverTaskCompletionUpward(context.Background(), t, nil)
	te.onTaskCompleteAfterUpwardDelivery(t)
}

func (te *TaskExecutor) onTaskCompleteAfterUpwardDelivery(t *task.Task) {
	te.emitStatusChanged(t, t.Status)

	// Only a `done` task unblocks downstream tasks (a `failed` dep does not).
	if t.Status != task.StatusDone {
		return
	}
	// Move dependents blocked→next, then attempt to dispatch the ready ones.
	if _, err := te.store.AdvanceBlockedDependents(t.ID); err != nil {
		logger.WarnCF("task_executor", "Could not advance blocked dependents",
			map[string]any{"completed_task_id": t.ID, "error": err.Error()})
	}
	// D-08/FR-057: stamped at advanceBlockedTasks itself (see its own doc
	// comment) — a plain context.Background() here carries nothing to stamp.
	te.advanceBlockedTasks(context.Background(), t.ID)
}

// taskRunNoticeStatus is the status word of a run's terminal notice: done,
// failed, or stopped (a failed run a person stopped, CancelReason ==
// stopped_by_user).
func taskRunNoticeStatus(t *task.Task) string {
	switch t.Status {
	case task.StatusDone:
		return "done"
	case task.StatusFailed:
		if t.CancelReason == task.CancelReasonStoppedByUser {
			return "stopped"
		}
		return "failed"
	}
	return string(t.Status)
}

// deliverTaskCompletionUpward sends a run's terminal notice to each of its
// CAPTURED recipients (session-core U6, FR-020): the authoritative status word
// and the full stored result under a short engine header
// `Task run <status>: "<title>" (run <run_id>)`. It reuses the single I-5
// upward delivery (inbox append, dedupe, wake, stopped-parent retention) with
// one explicit recipient per call.
//
// Each recipient's visibility is checked again at send time (BDD-01.3/06.4): a
// hidden or removed main is skipped with a log — no wake, no substitute — and
// the result stays in the task/run view. A nil run (a status change made by
// update_task, with no run) delivers nothing. Never notified: skipped fires and
// goal-loop retries, which never reach this function.
func (te *TaskExecutor) deliverTaskCompletionUpward(ctx context.Context, t *task.Task, run *activeRun) {
	if t == nil || t.SessionID == "" || run == nil || len(run.recipients) == 0 {
		return
	}
	deliverer := te.agentLoop.getUpwardDeliverer()
	if deliverer == nil {
		for _, recipient := range run.recipients {
			te.recordNoticeLoss(t, recipient, "no upward deliverer is wired")
		}
		return
	}

	header := fmt.Sprintf("Task run %s: %q (run %s)", taskRunNoticeStatus(t), t.Title, run.runID)
	var outcome steer.Outcome
	var sm generated.SessionMessage
	now := time.Now().UTC()
	switch t.Status {
	case task.StatusDone:
		if strings.TrimSpace(t.Result) == "" {
			outcome = steer.OutcomeEmptyAnswer
			if err := sm.FromSessionMessageError(generated.SessionMessageError{
				MessageId: t.ID, SessionId: t.SessionID, CreatedAt: now, Depth: 1,
				SenderIdentity: t.AgentID, Fatal: true,
				Text: header + "\n\nempty_answer: the task produced no result",
			}); err != nil {
				te.recordNoticeLossAll(t, run, "the notice could not be encoded: "+err.Error())
				return
			}
		} else {
			outcome = steer.OutcomeFinalAnswer
			if err := sm.FromSessionMessageHandback(generated.SessionMessageHandback{
				MessageId: t.ID, SessionId: t.SessionID, CreatedAt: now, Depth: 1,
				SenderIdentity: t.AgentID, Mode: generated.SessionMessageHandbackModeFinal,
				ResultSoFar: header + "\n\n" + t.Result, Artifacts: []string{}, OpenQuestions: []string{},
			}); err != nil {
				te.recordNoticeLossAll(t, run, "the notice could not be encoded: "+err.Error())
				return
			}
		}
	case task.StatusFailed:
		outcome = steer.OutcomeFailed
		if strings.HasPrefix(t.Result, "empty_answer:") {
			outcome = steer.OutcomeEmptyAnswer
		}
		if t.CancelReason == task.CancelReasonStoppedByUser {
			// #2181 F2 (CA ruling 21 Dec 2026 16:51Z): a person's Stop is not
			// an error. The recipient gets the existing final handback with
			// the "Task run stopped: …" header and the task's Result text;
			// outcome stays as above.
			if err := sm.FromSessionMessageHandback(generated.SessionMessageHandback{
				MessageId: t.ID, SessionId: t.SessionID, CreatedAt: now, Depth: 1,
				SenderIdentity: t.AgentID, Mode: generated.SessionMessageHandbackModeFinal,
				ResultSoFar: header + "\n\n" + t.Result, Artifacts: []string{}, OpenQuestions: []string{},
			}); err != nil {
				te.recordNoticeLossAll(t, run, "the notice could not be encoded: "+err.Error())
				return
			}
			break
		}
		text := header + "\n\n" + t.Result
		if outcome == steer.OutcomeFailed && te.isCalendarRun(t, run) {
			text = scheduledFailureNotice(t.Title, t.Result)
		}
		if err := sm.FromSessionMessageError(generated.SessionMessageError{
			MessageId: t.ID, SessionId: t.SessionID, CreatedAt: now, Depth: 1,
			SenderIdentity: t.AgentID, Fatal: true, Text: text,
		}); err != nil {
			te.recordNoticeLossAll(t, run, "the notice could not be encoded: "+err.Error())
			return
		}
	default:
		// Not a terminal outcome this operation covers.
		return
	}

	for _, recipient := range run.recipients {
		visible, lost := te.recipientStillVisible(t, recipient)
		if lost != nil {
			te.recordNoticeLoss(t, recipient, lost.Error())
		}
		if !visible {
			continue
		}
		event := steer.UpwardEvent{ChildSessionID: t.SessionID, Outcome: outcome, Message: sm, RecipientSessionID: recipient}
		delivery, err := deliverer.Deliver(ctx, event)
		if err != nil {
			te.recordNoticeLoss(t, recipient, "delivery failed: "+err.Error())
			continue
		}
		generation := 0
		if rec, lerr := te.agentLoop.GetSessionLifecycleStore().Load(t.SessionID); lerr == nil && rec != nil {
			generation = rec.Generation
		}
		reportUndeliveredWake("steer: task completion", event, recipient, generation, delivery)
	}
}

// isCalendarRun uses the run's captured trigger, not the task's current schedule.
func (te *TaskExecutor) isCalendarRun(t *task.Task, run *activeRun) bool {
	te.origins.mu.Lock()
	origin := te.origins.m[t.ID]
	te.origins.mu.Unlock()
	return origin.calendar() && origin.sessionID == t.SessionID && origin.runID == run.runID
}

const scheduledFailureNoticePrefix = "Notice from Omnipus, not from the person: the scheduled task "

func scheduledFailureNotice(title, reason string) string {
	// Like the title, quote and escape reasons that can break out of the
	// sentence. Keep a plain, single-sentence reason as written.
	plain := strings.TrimSuffix(reason, ".")
	if plain == "" || strings.IndexFunc(plain, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) && !strings.ContainsRune(" ,:'_-", r)
	}) >= 0 {
		plain = strconv.Quote(reason)
	}
	return fmt.Sprintf("%s%q failed: %s. Tell the person what happened. Don't do the task again unless they ask.",
		scheduledFailureNoticePrefix, title, plain)
}

// recipientStillVisible re-checks, at send time, that a captured recipient is
// still an eligible visible main (BDD-01.3/06.4). A recipient that is no longer
// eligible is skipped and logged (by design: no wake, no substitute). A
// recipient whose eligibility cannot be DETERMINED is skipped too, but the
// returned error says the notice was lost, so the caller records it.
func (te *TaskExecutor) recipientStillVisible(t *task.Task, recipient string) (visible bool, lost error) {
	workspaceID, agentID, ok := session.SplitMainSessionID(recipient)
	if !ok || te.mainResolver == nil {
		return false, errors.New("the recipient is not a resolvable main")
	}
	id, eligible, err := te.mainResolver.EligibleMain(workspaceID, agentID)
	if err != nil {
		return false, fmt.Errorf("the recipient's main could not be resolved: %w", err)
	}
	if !eligible || id != recipient {
		logger.InfoCF("task_executor", "run notice skipped: the recipient is hidden or removed",
			map[string]any{"task_id": t.ID, "recipient": recipient})
		return false, nil
	}
	return true, nil
}

// taskNoticeLosses counts completion notices to a task's starter that were owed
// but could not be delivered.
var taskNoticeLosses atomic.Int64

// recordNoticeLossAll records the loss of the notice for every captured
// recipient of run.
func (te *TaskExecutor) recordNoticeLossAll(t *task.Task, run *activeRun, reason string) {
	for _, recipient := range run.recipients {
		te.recordNoticeLoss(t, recipient, reason)
	}
}

// recordNoticeLoss makes a lost completion notice VISIBLE instead of log-only:
// it counts it, logs it at error level and writes a system line into the task's
// own transcript, so the loss is recorded on the task and not only in a log.
func (te *TaskExecutor) recordNoticeLoss(t *task.Task, recipient, reason string) {
	taskNoticeLosses.Add(1)
	logger.ErrorCF("task_executor", "task completion notice could not be delivered",
		map[string]any{"task_id": t.ID, "session_id": t.SessionID, "recipient": recipient, "reason": reason})
	te.appendRunSystemTranscript(t, t.SessionID, te.agentLoop.GetSessionStore(),
		fmt.Sprintf("The completion notice for %s could not be delivered: %s.", recipient, reason))
}

// readyBlockedCandidates returns the IDs of all `next` tasks that list
// completedTaskID as a blocker AND whose ENTIRE blocked_by set is now `done`.
func (te *TaskExecutor) readyBlockedCandidates(completedTaskID string) []string {
	// Scan BOTH `blocked` and `next` — either is a legitimate resting state for
	// a dependent, and this used to scan only `next`.
	//
	//   blocked → a dependency was unmet, so the S2 UAT fix (pkg/task/store.go
	//             derives `blocked` at Create and at the end of every
	//             updateLocked) persisted it as blocked. This is the common
	//             case here and scanning only `next` MISSED IT ENTIRELY,
	//             silently killing this advance path for exactly the tasks it
	//             exists to advance. CI caught it via
	//             TestOrchestratorAdvance_StillBlockedWhenDepNotComplete.
	//   next    → every dependency was already `done` when the task was
	//             created, so the recompute never blocked it. Still a valid
	//             candidate, and dropping it would break
	//             TestOrchestratorAdvance_UnblockedTaskFoundAfterDep.
	//
	// The allSatisfied loop below re-verifies the FULL dependency set either
	// way, so this filter is only a pre-narrowing — it must not be the thing
	// that decides readiness.
	var candidates []task.Task
	for _, st := range []task.Status{task.StatusBlocked, task.StatusNext} {
		batch, listErr := te.store.List(task.Filter{
			Status:      st,
			BlockedByID: completedTaskID,
		})
		if listErr != nil {
			logger.WarnCF("task_executor", "Orchestrator: could not scan blocked tasks",
				map[string]any{"completed_task_id": completedTaskID, "status": string(st), "error": listErr.Error()})
			return nil
		}
		candidates = append(candidates, batch...)
	}
	var ready []string
	for i := range candidates {
		t := &candidates[i]
		allSatisfied := true
		for _, depID := range t.BlockedBy {
			dep, depErr := te.store.Get(depID)
			if depErr != nil || dep.Status != task.StatusDone {
				allSatisfied = false
				break
			}
		}
		if allSatisfied {
			ready = append(ready, t.ID)
		}
	}
	return ready
}

// advanceBlockedTasks dispatches every `next` task whose full dependency set is
// now satisfied by the completion of completedTaskID.
//
// ExecuteTask's own requirePlanExecuting gate (see its doc) is what prevents
// this from re-opening the Stop leak the S1 fix was written to close: an
// in-flight plan member that finishes (landing here via onTaskComplete) after
// its plan was already Stopped/failed(stopped_by_user) must not have this
// function dispatch its now-unblocked dependents just because they satisfy
// their BlockedBy set — ExecuteTask itself now refuses that dispatch.
func (te *TaskExecutor) advanceBlockedTasks(ctx context.Context, completedTaskID string) {
	// D-08/FR-057: an auto-advance dispatch is the orchestrator reacting to a
	// dependency completing — never a person watching this specific new
	// dispatch, regardless of how completedTaskID itself was started. Stamp
	// unconditionally at this one chokepoint (advanceBlockedTasks' sole caller
	// is onTaskComplete).
	ctx = tools.WithAutoDenyAsk(ctx, true)
	for _, taskID := range te.readyBlockedCandidates(completedTaskID) {
		if err := te.ExecuteTask(ctx, taskID, nil); err != nil {
			if !isRoutineAutoDispatchRefusal(err) {
				logger.WarnCF("task_executor", "Orchestrator: advance dispatch failed",
					map[string]any{"task_id": taskID, "error": err.Error()})
			}
		} else {
			logger.InfoCF("task_executor", "Orchestrator: advanced blocked task",
				map[string]any{"task_id": taskID, "unblocked_by": completedTaskID})
		}
	}
}

// buildChildSummary was deleted 2026-09-24 as an unreachable ADR-091
// leftover (golangci unused): grep found no caller anywhere in the repo.

// failTask marks a task as failed with the given reason.
func (te *TaskExecutor) failTask(taskID, reason string) {
	now := time.Now().UTC().Format(time.RFC3339)
	failed := task.StatusFailed
	updated, err := te.store.Update(taskID, task.Patch{
		Status:      &failed,
		Result:      &reason,
		CompletedAt: &now,
	})
	if err != nil {
		logger.ErrorCF("task_executor", "Could not mark task failed",
			map[string]any{"task_id": taskID, "error": err.Error()})
		return
	}
	// GOAL-FR-015: terminal disposition — end the paired goal record too. See
	// terminateTaskGoalRecord's doc comment for why all three terminal writers
	// must call it (this one has no chokepoint in common with the other two).
	terminateTaskGoalRecord(taskID, updated.Status, updated.CancelReason, reason)
	te.emitStatusChanged(updated, task.StatusFailed)
}
