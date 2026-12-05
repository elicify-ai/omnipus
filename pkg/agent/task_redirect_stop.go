// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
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
