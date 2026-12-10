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
//
// Each redirect's mark carries its own id, and a redirect drops or ends only
// the mark with its own id (CA addendum 7 Dec 12:42Z, Q-A, decisions/
// 2026-12-06-ca-l4-redirect-ends-task-goal.md). A second redirect can mark the
// session while the first one's waiter is still finishing; with one mark per
// session the first waiter's end deleted the second redirect's mark, so the
// second redirect's Stop ended the task as a plain Stop and its answer was
// lost, or, when that Stop was already held, the first waiter ended the task
// while the second redirect revived it. Setting a mark and the end decision
// both run under redirectStopsMu, the lock that already guards this held-task
// state (no new lock). The end decision does not end a held task while
// another redirect's mark on the session is still pending: that redirect then
// owns the held task (it continues it, or ends it when it cannot).

type redirectStopKey struct {
	te        *TaskExecutor
	sessionID string
}

type redirectStopMark struct {
	id     uint64 // this redirect's own mark id; never 0
	held   bool   // the run's stopped turn was handed to this redirect
	taskID string // the held task; "" while this redirect owns none
	reason string // the reason the Stop would have written
}

var (
	redirectStopsMu  sync.Mutex
	redirectStopsSeq uint64 // the last mark id handed out; guarded by redirectStopsMu
	// redirectStops holds each session's pending redirect marks, oldest first;
	// a session with no mark has no entry (never an empty slice).
	redirectStops = map[redirectStopKey][]*redirectStopMark{}
)

// redirectStopEndTestHook is a test-only seam, nil by default (CA test seams
// ruling, decisions/2026-12-04-ca-l4-test-seams.md). It fires at the start of
// endRedirectStop, before the end decision, with no lock held, and may block:
// a test can hold a first redirect's end until a second redirect has marked
// the session, or until the second redirect is inside its revive. Ids only.
var redirectStopEndTestHook func(sessionID string)

// markRedirectStop records that a redirect is about to stop sessionID's turn
// to continue it, and returns the mark's own id (0: nothing was marked).
// Called before the redirect's own Stop.
func (te *TaskExecutor) markRedirectStop(sessionID string) uint64 {
	if te == nil || sessionID == "" {
		return 0
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	redirectStopsSeq++
	key := redirectStopKey{te: te, sessionID: sessionID}
	redirectStops[key] = append(redirectStops[key], &redirectStopMark{id: redirectStopsSeq})
	return redirectStopsSeq
}

// redirectMarkLocked is the session's mark with id, or nil. The caller holds
// redirectStopsMu.
func redirectMarkLocked(key redirectStopKey, id uint64) *redirectStopMark {
	for _, mark := range redirectStops[key] {
		if mark.id == id {
			return mark
		}
	}
	return nil
}

// removeRedirectMarkLocked removes and returns the session's mark with id; nil
// when that mark is already gone. Other redirects' marks stay. The caller
// holds redirectStopsMu.
func removeRedirectMarkLocked(key redirectStopKey, id uint64) *redirectStopMark {
	marks := redirectStops[key]
	for i, mark := range marks {
		if mark.id != id {
			continue
		}
		if len(marks) == 1 {
			delete(redirectStops, key)
		} else {
			rest := make([]*redirectStopMark, 0, len(marks)-1)
			redirectStops[key] = append(append(rest, marks[:i]...), marks[i+1:]...)
		}
		return mark
	}
	return nil
}

// holdForRedirect is the stopped-turn decision's question: does a redirect
// own this Stop? When it does, the task is held for the redirect (taskID and
// the reason the Stop would have written are kept) and true is returned; the
// caller then ends only the run goroutine. One mark holds one stopped turn:
// the oldest mark on the session that has not held one yet takes it.
func (te *TaskExecutor) holdForRedirect(sessionID, taskID, reason string) bool {
	if te == nil || sessionID == "" {
		return false
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	for _, mark := range redirectStops[redirectStopKey{te: te, sessionID: sessionID}] {
		if mark.held {
			continue
		}
		mark.held, mark.taskID, mark.reason = true, taskID, reason
		return true
	}
	return false
}

// oldestRedirectMarkID is the id of the oldest redirect mark on sessionID, or
// 0. A revive that is not a redirect's own (a Resume, a message, a delegate
// steer that revived the session first) takes over that mark exactly as it
// took the session's one mark before marks had ids: its run is the held
// task's continuation, so the redirect whose waiter then finds the session
// live again must not end the task under it.
func (te *TaskExecutor) oldestRedirectMarkID(sessionID string) uint64 {
	if te == nil || sessionID == "" {
		return 0
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	if marks := redirectStops[redirectStopKey{te: te, sessionID: sessionID}]; len(marks) > 0 {
		return marks[0].id
	}
	return 0
}

// redirectRevived drops the redirect's own mark (id) once it dispatched the
// continuation: the held task now runs again. Another redirect's mark on the
// session stays.
func (te *TaskExecutor) redirectRevived(sessionID string, id uint64) {
	if te == nil || id == 0 {
		return
	}
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	removeRedirectMarkLocked(redirectStopKey{te: te, sessionID: sessionID}, id)
}

// endRedirectStop ends the redirect's own mark (id) when the redirect is over.
// A task it still holds (the redirect could not revive the session) is ended
// now as the Stop would have ended it, unless another redirect's mark on the
// session is still pending: the end decision then leaves the task to that
// redirect, so it is never ended while that redirect revives it. No-op when
// this redirect dispatched its continuation (its mark is gone already); never
// touches another redirect's mark.
func (te *TaskExecutor) endRedirectStop(sessionID string, id uint64) {
	if te == nil || id == 0 {
		return
	}
	if redirectStopEndTestHook != nil {
		redirectStopEndTestHook(sessionID)
	}
	key := redirectStopKey{te: te, sessionID: sessionID}
	redirectStopsMu.Lock()
	mark := removeRedirectMarkLocked(key, id)
	if mark == nil || mark.taskID == "" {
		redirectStopsMu.Unlock()
		return
	}
	if pending := redirectStops[key]; len(pending) > 0 {
		// The pending redirect owns the held task from here. When it holds no
		// stopped turn of its own, it takes this one's task and reason, so
		// its end ends the task as this Stop would have if it cannot continue
		// it; its own Stop can still hold a live turn (holdForRedirect reads
		// only held).
		if heir := pending[0]; heir.taskID == "" {
			heir.taskID, heir.reason = mark.taskID, mark.reason
		}
		redirectStopsMu.Unlock()
		logger.InfoCF("task_executor", "redirect: the held task is not ended: another redirect on the session is pending and continues it",
			map[string]any{"task_id": mark.taskID, "session_id": sessionID})
		return
	}
	redirectStopsMu.Unlock()
	// Accepted window (CA ruling 2026-12-06, L4 Q-A window, addendum 7 Dec
	// 13:12Z): the end decision above runs under redirectStopsMu, but the
	// store write below (store.Get, endTaskWithoutAttempt) runs after the lock
	// is released. A mark set between the end decision and that store write is
	// not caught: the task is ended although a new redirect has just marked
	// the session. It can happen only when this redirect's dispatch failed
	// after the revive (the session is live again with no turn running), or
	// the redirect ended without a revive (waiter timeout, revive refused
	// before dispatch, shutdown, or an early-return exit), and a new redirect
	// arrives inside that gap. The lock is not held over the
	// store write because of deadlock risk: the write goes through the task
	// store and the task-ending path, which this global lock must never wrap.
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

// holdRedirectAnswer marks the dispatch of sessionID at generation as the one
// answering turn of the redirect whose mark is id. Called by the revive before
// it dispatches (a redirect's own revive passes its own id); id 0 or a mark
// that is gone marks nothing.
func (te *TaskExecutor) holdRedirectAnswer(sessionID string, generation int, id uint64) {
	if te == nil || sessionID == "" || id == 0 {
		return
	}
	redirectStopsMu.Lock()
	mark := redirectMarkLocked(redirectStopKey{te: te, sessionID: sessionID}, id)
	redirectStopsMu.Unlock()
	if mark == nil {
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

type redirectMarkIDContextKey struct{}

// withRedirectMarkID carries a redirect's own mark id into its waiter's
// revive (steering.go::reviveStoppedSession); id 0 leaves ctx unchanged.
func withRedirectMarkID(ctx context.Context, id uint64) context.Context {
	if id == 0 {
		return ctx
	}
	return context.WithValue(ctx, redirectMarkIDContextKey{}, id)
}

// redirectMarkIDFrom is the own mark id of the redirect whose revive this is;
// 0 for every other revive.
func redirectMarkIDFrom(ctx context.Context) uint64 {
	if ctx == nil {
		return 0
	}
	id, _ := ctx.Value(redirectMarkIDContextKey{}).(uint64)
	return id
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
