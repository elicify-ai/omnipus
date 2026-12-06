// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// A Stop ends a task run for good: the task ends Failed, no try is used, no
// restart (task_run_loop.go::TaskExecutor.finishRunTurn). A redirect of a task
// chat (/stop-redirect in a task or scheduled run chat) also stops the run's
// turn, but only to continue the same task with the person's instruction
// (steer_redirect.go::RedirectSteeredSession). Read as a final Stop, it ended
// the task Failed and its goal ("Goal not met ... 0 of 20 tries"), and the
// revived run then worked on a failed task (#2043 HO-3, scheduled half).
//
// The redirect therefore marks its session before its own Stop. The run's
// stopped-turn decision takes the mark: it leaves the task, its goal and its
// open run record as they are and ends only this run goroutine, so the revive
// can dispatch the continuation (which reuses the open run record,
// task_executor_run.go::runForSession). A Stop without the mark stays final.
// If the redirect then cannot revive the session, the held task is ended as
// that Stop would have ended it, with the same reason, so it is never left in
// progress with nothing running it. The marks are in memory only: after a
// restart a stopped task run is handled as today.

type redirectStopKey struct {
	te        *TaskExecutor
	sessionID string
}

type redirectStopMark struct {
	held   bool   // the run's stopped turn was handed to this redirect
	taskID string // the held task
	reason string // the reason the Stop would have written
}

var (
	redirectStopsMu sync.Mutex
	redirectStops   = map[redirectStopKey]*redirectStopMark{}
)

// markRedirectStop records that a redirect is about to stop sessionID's turn
// to continue it. Called before the redirect's own Stop.
func (te *TaskExecutor) markRedirectStop(sessionID string) {
	if te == nil || sessionID == "" {
		return
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	redirectStops[redirectStopKey{te: te, sessionID: sessionID}] = &redirectStopMark{}
}

// holdForRedirect is the stopped-turn decision's question: does a redirect
// own this Stop? When it does, the task is held for the redirect (taskID and
// the reason the Stop would have written are kept) and true is returned; the
// caller then ends only the run goroutine. One mark holds one stopped turn.
func (te *TaskExecutor) holdForRedirect(sessionID, taskID, reason string) bool {
	if te == nil || sessionID == "" {
		return false
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	mark, ok := redirectStops[redirectStopKey{te: te, sessionID: sessionID}]
	if !ok || mark.held {
		return false
	}
	mark.held, mark.taskID, mark.reason = true, taskID, reason
	return true
}

// redirectRevived drops sessionID's mark once the redirect dispatched the
// continuation: the held task now runs again.
func (te *TaskExecutor) redirectRevived(sessionID string) {
	if te == nil {
		return
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	delete(redirectStops, redirectStopKey{te: te, sessionID: sessionID})
}

// endRedirectStop ends the redirect's mark when the redirect is over. A task
// still held (the redirect could not revive the session) is ended now as the
// Stop would have ended it. No-op when the continuation was dispatched.
func (te *TaskExecutor) endRedirectStop(sessionID string) {
	if te == nil {
		return
	}
	key := redirectStopKey{te: te, sessionID: sessionID}
	redirectStopsMu.Lock()
	mark, ok := redirectStops[key]
	delete(redirectStops, key)
	redirectStopsMu.Unlock()
	if !ok || !mark.held {
		return
	}
	t, err := te.store.Get(mark.taskID)
	if err != nil || t == nil {
		logger.ErrorCF("task_executor", "redirect: the held task could not be read to end it after the redirect failed",
			map[string]any{"task_id": mark.taskID, "session_id": sessionID, "error": errString(err), "found": t != nil})
		return
	}
	logger.WarnCF("task_executor", "redirect: the task held for a redirect is ended as stopped (the redirect did not continue it)",
		map[string]any{"task_id": t.ID, "session_id": sessionID})
	te.endTaskWithoutAttempt(t, sessionID, mark.reason, te.openRunFor(t.ID, sessionID))
}

// openRunFor is the task's open run record for sessionID, or nil.
func (te *TaskExecutor) openRunFor(taskID, sessionID string) *activeRun {
	existing, err := te.store.OpenRunForSession(taskID, sessionID)
	if err != nil || existing == nil {
		return nil
	}
	return &activeRun{runID: existing.RunID, occurrenceMs: existing.OccurrenceMs, recipients: existing.RecipientSessionIDs}
}

// A redirect of a task chat gets exactly ONE answering turn, and then the task
// ends exactly as the redirect's Stop would have ended it: same status, same
// reason, no try used, no Judge round, no restart (CA ruling Q1 A, decisions/
// 2026-12-06-ca-l4-redirect-ends-task-goal.md; #1931 US-1 scenario 2). Without
// this the continuation was an ordinary goal loop and the Judge made the agent
// finish the OLD goal (#2043 item 1).
//
// The revive hands the redirect's mark to the dispatch of the generation it
// revives, keyed like the revived instruction (task_revived_instruction.go), so
// a dispatch that waits in the admission queue still gets it. The run then
// takes the mark into its context and ends after its first turn
// (task_run_loop.go::executeTaskRun).

type redirectAnswerKey struct {
	te         *TaskExecutor
	sessionID  string
	generation int
}

var redirectAnswers sync.Map // redirectAnswerKey -> *redirectStopMark

// holdRedirectAnswer marks the dispatch of sessionID at generation as a
// redirect's one answering turn when a redirect owns sessionID's Stop. Called
// by the revive before it dispatches.
func (te *TaskExecutor) holdRedirectAnswer(sessionID string, generation int) {
	if te == nil || sessionID == "" {
		return
	}
	redirectStopsMu.Lock()
	mark, ok := redirectStops[redirectStopKey{te: te, sessionID: sessionID}]
	redirectStopsMu.Unlock()
	if !ok {
		return
	}
	redirectAnswers.Store(redirectAnswerKey{te: te, sessionID: sessionID, generation: generation}, mark)
}

// dropRedirectAnswer forgets a hold whose dispatch did not happen.
func (te *TaskExecutor) dropRedirectAnswer(sessionID string, generation int) {
	if te == nil {
		return
	}
	redirectAnswers.Delete(redirectAnswerKey{te: te, sessionID: sessionID, generation: generation})
}

// takeRedirectAnswer returns and forgets the redirect mark held for the
// dispatch of sessionID at generation; nil for an ordinary dispatch.
func (te *TaskExecutor) takeRedirectAnswer(sessionID string, generation int) *redirectStopMark {
	if te == nil {
		return nil
	}
	v, ok := redirectAnswers.LoadAndDelete(redirectAnswerKey{te: te, sessionID: sessionID, generation: generation})
	if !ok {
		return nil
	}
	mark, _ := v.(*redirectStopMark)
	return mark
}

// stopReason is the reason the redirect's Stop would have written on the held
// task; "" when the stopped turn has not been held (yet).
func (m *redirectStopMark) stopReason() string {
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	return m.reason
}

type redirectAnswerContextKey struct{}

// withRedirectAnswer carries the redirect's mark into the answering run's
// context; a nil mark leaves ctx unchanged.
func withRedirectAnswer(ctx context.Context, mark *redirectStopMark) context.Context {
	if mark == nil {
		return ctx
	}
	return context.WithValue(ctx, redirectAnswerContextKey{}, mark)
}

// redirectAnswerFrom is the redirect mark of a run that is a redirect's one
// answering turn; nil for an ordinary run.
func redirectAnswerFrom(ctx context.Context) *redirectStopMark {
	if ctx == nil {
		return nil
	}
	mark, _ := ctx.Value(redirectAnswerContextKey{}).(*redirectStopMark)
	return mark
}
