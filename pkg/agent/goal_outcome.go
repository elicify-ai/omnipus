// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// goal_outcome.go writes the goal outcome entry — the one lasting line a
// goal's ending leaves in the chat thread (founder decision 2026-09-14;
// contracts/components/schemas/GoalOutcome.yaml).
//
// Every ending of a session-bound goal that has an outcome line goes through
// clearGoalWithOutcome, the sibling of clearGoalStatus that knows HOW the goal
// ended. clearGoal's signature is deliberately frozen and clearGoalStatus only
// knows a free-text note, so the call site that knows the ending — met, round
// bound, bare-claim round bound, user clear, idle expiry, agent deleted —
// passes the ending kind, the tries used and the deciding verdict explicitly.
// Only once the terminal transition has been saved (a goal was actually
// ended, ok == true) does it append ONE `type: system, system_subtype:
// goal_outcome` transcript entry and, right after that entry is saved, send
// the live goal_outcome frame. The entry id is minted once from the goal id
// and the terminal transition's own timestamp, and the live frame, the
// replayed frame (pkg/gateway/replay.go) and a cold REST load all carry it,
// so the thread shows exactly one line for the ending.
//
// The entry's Content is the plain handover text those call sites used to
// write as a separate free-text system entry. That separate write is gone:
// the ending is recorded once, not twice.
//
// A task-owned goal that ends because its TASK reached a terminal status never
// passes through clearGoalStatus — its single terminal writer is
// tools.TerminateTaskGoalRecord, in a package that cannot reach this one.
// recordTaskGoalOutcome is installed as that writer's after-transition hook
// (InstallTaskGoalOutcomeRecorder, wired at gateway boot), so the task's run
// session — which the task panel opens as a chat thread ("Open in Chat") —
// gets the same line.
package agent

import (
	"errors"
	"fmt"
	"strings"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// goalNoReasonRecorded is goalVerdictReasonText's internal "no reason" sentinel.
// It is fine as steering text but must never reach the outcome line as a judge
// reason (GoalOutcome.judge_reason: "MUST omit the field rather than send a
// placeholder").
const goalNoReasonRecorded = "(no reason recorded)"

// goalOutcomeInput is what a call site knows about HOW its goal ended.
type goalOutcomeInput struct {
	// ending is the outcome kind (GoalOutcome.ending).
	ending generated.GoalOutcomeEnding
	// roundsUsed is the tries count shown to the user. Always a real,
	// persisted count — never defaulted to the round limit.
	roundsUsed int
	// maxRounds is the round limit to report; <= 0 takes the ended record's.
	maxRounds int
	// verdict is the deciding Judge verdict, when one exists. Its
	// per-criterion count becomes criteria_total; nil omits that field.
	verdict *task.JudgeVerdict
	// judgeReason is the Judge's most recent reason. Empty, or the internal
	// goalNoReasonRecorded sentinel, omits the field — the contract forbids
	// sending a placeholder.
	judgeReason string
	// agentID attributes the transcript entry ("" for an engine-side ending).
	agentID string
	// content is the plain handover text stored as the entry's Content.
	content string
}

// clearGoalWithOutcome ends sessionID's active goal exactly as clearGoalStatus
// does — same terminal transition, same deferral on a refused store write,
// same terminal pill — and, only when a goal was actually ended and that end
// was saved, records its outcome line (recordGoalOutcome). The reply and ok
// are clearGoalStatus's own.
func (al *AgentLoop) clearGoalWithOutcome(
	sessionID string, store *session.UnifiedStore, note string, in goalOutcomeInput,
) (string, bool) {
	reply, ended, ok := al.endActiveGoal(sessionID, store, note)
	if ok && ended != nil {
		if err := al.recordGoalOutcome(store, sessionID, ended.rec, ended.endedAt, in); err != nil {
			al.reportGoalOutcomePending(sessionID, ended.rec, ended.endedAt, err)
		}
	}
	return reply, ok
}

// clearGoalByUser is `/goal clear` and its aliases: the user deliberately
// stopped the goal. The outcome line reads "stopped by you" with the rounds
// the goal had actually completed.
func (al *AgentLoop) clearGoalByUser(sessionID string, store *session.UnifiedStore, agentID string) string {
	in := goalOutcomeInput{ending: generated.GoalOutcomeEndingStoppedByUser, agentID: agentID}
	rec, err := activeGoalForSession(sessionID)
	if err != nil {
		return al.reportGoalReadError(sessionID, "goal clear", err)
	}
	if rec != nil {
		in.roundsUsed = rec.Round
		in.maxRounds = rec.MaxRounds
		in.content = fmt.Sprintf("Goal %q was stopped by the user after %d of %d round(s).",
			rec.Prompt, rec.Round, rec.MaxRounds)
	}
	reply, ok := al.clearGoalWithOutcome(sessionID, store, goalClearNoteUser, in)
	if ok {
		// F4 (#984 follow-up): /goal clear on a goal bound to a non-terminal
		// steered session deferred at the (a) gate — the gate only re-runs on
		// a turn exit or cancel, so route the child through the completion
		// tail now, or it stays `running` until the next boot sweep repairs
		// it. Never for ordinary roots (completeSteeredTurn refuses without a
		// steered edge) — the founder rule holds.
		al.completeSteeredTurnIfDeferredAtGate(sessionID)
	}
	return reply
}

// recordGoalOutcome appends the goal outcome entry for rec's ending into
// sessionID's transcript and, only once that entry is saved, sends the live
// goal_outcome frame carrying the same id. A failed save is logged and counted
// and NO frame is sent: a line the thread would lose on the next reload is
// worse than the terminal pill alone, which the ending already emitted.
func (al *AgentLoop) recordGoalOutcome(
	store *session.UnifiedStore, sessionID string, rec *goal.Goal, endedAt time.Time, in goalOutcomeInput,
) error {
	if rec == nil || sessionID == "" {
		return nil
	}
	if store == nil {
		taskGoalTranscriptWriteFailures.Add(1)
		return fmt.Errorf("goal outcome: no session store for %q", sessionID)
	}
	endedAt = endedAt.UTC()
	outcome := buildGoalOutcome(rec, endedAt, in)
	outcome.GoalText = al.filterWakeText(outcome.GoalText)
	if outcome.JudgeReason != nil {
		filtered := al.filterWakeText(*outcome.JudgeReason)
		outcome.JudgeReason = &filtered
	}
	content := strings.TrimSpace(in.content)
	if content == "" {
		content = fmt.Sprintf("Goal %q ended.", outcome.GoalText)
	}
	content = al.filterWakeText(content)
	var errs []error
	destinations := []string{sessionID}
	if err := al.appendGoalOutcome(store, sessionID, goalOutcomeMessageID(rec.GoalID, endedAt), outcome, in.agentID, content); err != nil {
		errs = append(errs, err)
	}
	if lifecycle := al.GetSessionLifecycleStore(); lifecycle != nil {
		child, err := lifecycle.Load(sessionID)
		if err != nil && !errors.Is(err, session.ErrLifecycleNotFound) {
			errs = append(errs, err)
		} else if err == nil && child.SteeredBy != nil {
			parentID := child.SteeringSessionID()
			destinations = append(destinations, parentID)
			parentMessageID := fmt.Sprintf("goal-outcome-%s-%s-%d", parentID, rec.GoalID, endedAt.UnixNano())
			if err := al.appendGoalOutcome(store, parentID, parentMessageID, outcome, in.agentID, content); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) != 0 {
		if err := al.retainGoalOutcomeRepair(sessionID, destinations, outcome); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (al *AgentLoop) appendGoalOutcome(store *session.UnifiedStore, sessionID, messageID string, outcome generated.GoalOutcome, agentID, content string) error {
	written, err := store.AppendTranscriptOnce(sessionID, session.TranscriptEntry{
		ID: messageID, Type: session.EntryTypeSystem, Role: "system", Content: content,
		AgentID: agentID, Timestamp: outcome.EndedAt, SystemSubtype: session.SystemSubtypeGoalOutcome, GoalOutcome: &outcome,
	})
	if err != nil {
		taskGoalTranscriptWriteFailures.Add(1)
		return fmt.Errorf("goal outcome row %q: %w", messageID, err)
	}
	if written {
		al.emitEvent(EventKindGoalOutcome, EventMeta{Source: "goal_loop"}, GoalOutcomePayload{
			SessionID: sessionID, MessageID: messageID, Outcome: outcome,
		})
		// The goal's own session row (never the steering parent's copy) is the
		// one ending the notification centre reports, once: AppendTranscriptOnce
		// is the duplicate suppression (notifications spec §8.1).
		if messageID == goalOutcomeMessageID(outcome.GoalId, outcome.EndedAt) {
			al.notifyGoalOutcome(sessionID, agentID, outcome)
		}
	}
	return nil
}

// goalOutcomeMessageID mints the id shared by the persisted entry and every
// frame for this ending. goal_id alone is not unique per ending (a task-owned
// goal can re-run and end again), so it carries the terminal transition's own
// timestamp; it is never a per-process counter, so it survives a restart.
func goalOutcomeMessageID(goalID string, endedAt time.Time) string {
	return fmt.Sprintf("goal-outcome-%s-%d", goalID, endedAt.UnixNano())
}

// buildGoalOutcome assembles the wire outcome for rec's ending, enforcing the
// contract's bounds: goal_text and max_rounds are never empty/zero, rounds_used
// is never negative, and the two optional fields are omitted rather than
// filled with a placeholder.
func buildGoalOutcome(rec *goal.Goal, endedAt time.Time, in goalOutcomeInput) generated.GoalOutcome {
	text := strings.TrimSpace(rec.Prompt)
	if text == "" {
		text = strings.TrimSpace(rec.Definition)
	}
	if text == "" {
		text = rec.GoalID
	}
	maxRounds := in.maxRounds
	if maxRounds < 1 {
		maxRounds = rec.MaxRounds
	}
	if maxRounds < 1 {
		maxRounds = config.DefaultGoalMaxRounds
	}
	rounds := in.roundsUsed
	if rounds < 0 {
		rounds = 0
	}
	out := generated.GoalOutcome{
		GoalId:     rec.GoalID,
		GoalText:   text,
		Ending:     in.ending,
		RoundsUsed: rounds,
		MaxRounds:  maxRounds,
		EndedAt:    endedAt,
	}
	if reason := verdictReasonForOutcome(in); reason != "" {
		out.JudgeReason = &reason
	}
	if in.verdict != nil && len(in.verdict.PerCriterion) > 0 {
		n := len(in.verdict.PerCriterion)
		out.CriteriaTotal = &n
	}
	return out
}

// InstallTaskGoalOutcomeRecorder installs recordTaskGoalOutcome as the
// after-transition hook of tools.TerminateTaskGoalRecord — the one writer
// every task terminal path (task executor, plan engine, REST, system agent)
// shares — so a task-owned goal that ends with its task leaves the same
// outcome line in the task's run session. Called once at gateway boot. The
// hook is process-wide, like the goal trigger singleton: one AgentLoop per
// process.
func (al *AgentLoop) InstallTaskGoalOutcomeRecorder() {
	tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome)
}

// recordTaskGoalOutcome writes the outcome line for a task-owned goal that
// tools.TerminateTaskGoalRecord has just ended. ended is the record as saved;
// its LastActivityAt is the terminal transition's own timestamp.
func (al *AgentLoop) recordTaskGoalOutcome(ended goal.Goal, taskStatus task.Status) {
	sessionID := ended.ActiveSessionID
	if sessionID == "" {
		logger.WarnCF("agent", "goal: task goal ended with no session to show its outcome line in",
			map[string]any{"component": "goal", "goal_id": ended.GoalID, "task_id": ended.OwnerID})
		return
	}
	in := taskGoalOutcomeInput(&ended, taskStatus)
	if line, ok := al.blockedTaskOutcomeLine(&ended, taskStatus); ok {
		in.content = line
	}
	if err := al.recordGoalOutcome(al.goalSessionStoreFor(sessionID), sessionID, &ended, ended.LastActivityAt,
		in); err != nil {
		al.reportGoalOutcomePending(sessionID, &ended, ended.LastActivityAt, err)
	}
}

// blockedTaskOutcomeLine is the #2181 A4 outcome line for a task whose worker
// reported it is blocked: `Routine "<name>" stopped: Blocked: <reason>`. It
// names the task by the title on the task record the run already has (a
// leading "Routine: " is dropped, the routine's plain name stays) and carries
// only the first line of the worker's own reason, never the task's prompt, and
// it does not call the claim an error. A task that has no recurring trigger
// and whose title does not name it a routine is called a "Task", so the line
// never names a one-off task a routine. ok is false (the caller keeps the general line) when
// the goal did not end on a blocked claim or the task record cannot be read;
// the read failure is logged at Warn.
func (al *AgentLoop) blockedTaskOutcomeLine(ended *goal.Goal, taskStatus task.Status) (string, bool) {
	if ended.State == generated.GoalStateMet || ended.State == generated.GoalStateCleared {
		return "", false
	}
	reason := strings.TrimPrefix(ended.TerminalReason, fmt.Sprintf("owning task reached %s: ", taskStatus))
	if !strings.HasPrefix(reason, "Blocked: ") || al.taskStore == nil || ended.OwnerID == "" {
		return "", false
	}
	if i := strings.IndexByte(reason, '\n'); i >= 0 {
		reason = strings.TrimSpace(reason[:i])
	}
	tk, err := al.taskStore.Get(ended.OwnerID)
	if err != nil || tk == nil {
		errText := "no task record"
		if err != nil {
			errText = err.Error()
		}
		logger.WarnCF("agent", "goal: blocked task outcome line could not read the task title; the general line is kept",
			map[string]any{"component": "goal", "goal_id": ended.GoalID, "task_id": ended.OwnerID, "error": errText})
		return "", false
	}
	kind, name := "Task", strings.TrimSpace(tk.Title)
	if trimmed, isRoutine := strings.CutPrefix(name, "Routine: "); isRoutine {
		kind, name = "Routine", strings.TrimSpace(trimmed)
	} else if tk.Trigger != nil && tk.Trigger.Type == task.TriggerRecurring {
		kind = "Routine"
	}
	return fmt.Sprintf("%s %q stopped: %s", kind, name, reason), true
}

// taskGoalOutcomeInput maps a task-owned goal's terminal state onto the
// outcome kinds: met stays met; a user stop (the record's `cleared`) is
// stopped_by_user; a failed task is rounds_exhausted only when the goal really
// used its whole round limit, and `other` otherwise (a task can fail for
// reasons that have nothing to do with rounds).
func taskGoalOutcomeInput(ended *goal.Goal, taskStatus task.Status) goalOutcomeInput {
	in := goalOutcomeInput{
		roundsUsed: ended.Round,
		maxRounds:  ended.MaxRounds,
		content:    fmt.Sprintf("Goal %q ended with its task (%s): %s", ended.Prompt, taskStatus, ended.TerminalReason),
	}
	switch ended.State {
	case generated.GoalStateMet:
		in.ending = generated.GoalOutcomeEndingMet
		in.verdict = ended.LatestVerdict
	case generated.GoalStateCleared:
		in.ending = generated.GoalOutcomeEndingStoppedByUser
	default:
		if ended.MaxRounds > 0 && ended.Round >= ended.MaxRounds {
			in.ending = generated.GoalOutcomeEndingRoundsExhausted
			in.verdict = ended.LatestVerdict
		} else {
			in.ending = generated.GoalOutcomeEndingOther
		}
		in.judgeReason = ended.LatestReason
	}
	return in
}
