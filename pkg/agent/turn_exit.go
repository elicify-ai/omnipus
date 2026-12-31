// turn_exit.go: Typed turn exits — how a turn ends, its end status and result

package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// ClaimCancel performs the atomic first-cancel-wins check under cancelMu.
// Returns true if this call successfully set cancelFired from false→true.
func (ts *turnState) ClaimCancel() bool {
	return ts.claimCancel(false)
}

// MarkAbandoned sets the abandoned flag when a controller stops waiting for a
// turn goroutine that ignored hard abort. Callers include the gateway cancel
// watchdog and the delegated-turn timeout detach path.
func (ts *turnState) MarkAbandoned() {
	// The cut owns every unclaimed end before the turn can be abandoned.
	ts.requestHardAbort()
	if ts.nativeChatWrites.Load() {
		if !ts.abandoned.Swap(true) {
			// An uncooperative execution must not make the controller wait
			// for a separate marker. The marker still follows the tool cut.
			go ts.persistCancelOutcome("hard")
		}
		return
	}
	ts.persistCancelOutcome("hard")
	ts.abandoned.Store(true)
}

// markTurnFailed records that this turn did NOT end in a real, successful model
// response. It is called from four sites in loop.go: (1) empty-response-after-
// retry, (2) tool-iteration limit, (3) generic empty-content exhaustion when the
// caller's DefaultResponse equals the engine's own error sentinel (never when a
// success message is supplied), and (4) runTurn's turn-end defer, whenever
// turnStatus == TurnEndStatusError — the catch-all that covers every error
// return path, including the LLM-error early return that a provider refusal
// takes. See that defer's own comment for why the trigger is exactly
// TurnEndStatusError and not emptiness, and why its LIFO registration position
// relative to `defer ts.finalizeStreamer(ctx)` is load-bearing.
//
// The flag is read by finalizeStreamer and forwarded to the streamer's
// SetTurnFailed before Finalize so it can set DoneStats.TurnFailed on the done
// WS frame. Idempotent: sites (1)-(3) and (4) can both fire for the same turn.
func (ts *turnState) markTurnFailed() {
	ts.mu.Lock()
	ts.turnFailed = true
	ts.mu.Unlock()
}

// reportSessionSaveFailure is the shared body of the #1178 / amendment
// L1-AMENDMENTS-20261013.md §4.2 handling for a failed SessionWriter write on
// an active turn: markTurnFailed, the existing could-not-save notice event
// (messageNotSavedReply — no new copy) and the classified transcript error via
// appendClassifiedError, so the failure survives reload. The caller wraps the
// store error in *messageNotSavedError and ends the turn through its own
// existing exit; nothing here ends the turn.
func (al *AgentLoop) reportSessionSaveFailure(ts *turnState, wrapped error) LLMError {
	llm, shown := al.emitSessionSaveFailure(ts, wrapped)
	// A refused or expired cut must not trigger a write to the same drive.
	if shown && !session.IsChatSaveRefused(wrapped) {
		ts.appendClassifiedError(EventKindError.String(), "runTurn", llm)
	}
	return llm
}

func (al *AgentLoop) emitSessionSaveFailure(ts *turnState, wrapped error) (LLMError, bool) {
	ts.markTurnFailed()
	llm := TranslateTurnError(wrapped)
	if terminal := ts.toolSaveTerminal; terminal != nil && terminal.owner.Load() == toolSaveTerminalExpired {
		logger.WarnCF("agent", "could not confirm chat save after tool cut", map[string]any{
			"session_id": ts.transcriptSessionID, "error": wrapped.Error(),
		})
		return llm, false
	}
	if session.IsChatSaveRefused(wrapped) && !ts.saveRefusalReported.CompareAndSwap(false, true) {
		return llm, false
	}
	al.emitEvent(
		EventKindError,
		ts.eventMeta("runTurn", "turn.error"),
		ErrorPayload{
			Stage: "session_save", ChatID: ts.opts.ChatID,
			Code: string(llm.Code), Message: llm.Message,
			SessionID: string(ts.routingSessionID),
		},
	)
	return llm, true
}

func (ts *turnState) clearProviderCancel(_ context.CancelFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.providerCancel = nil
}

func (ts *turnState) requestGracefulInterrupt(hint string) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort {
		return false
	}
	ts.gracefulInterrupt = true
	ts.gracefulInterruptHint = hint
	// Issue #1664 B7: a claimed Stop/cancel wakes a retry backoff at once
	// (cancelFired is set by claimCancel before the graceful cascade runs).
	if ts.cancelFired.Load() {
		ts.closeCancelWakeLocked()
	}
	return true
}

// cancelWake returns a channel that is closed once a claimed Stop/cancel has
// requested this turn's graceful interrupt (issue #1664 B7). A steering-only
// graceful interrupt, with no claimed cancel, never closes it: that keeps its
// one wrap-up call. The channel is created lazily so every way of building a
// turnState gets one.
func (ts *turnState) cancelWake() <-chan struct{} {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.cancelWakeCh == nil {
		ts.cancelWakeCh = make(chan struct{})
		if ts.gracefulInterrupt && ts.cancelFired.Load() {
			close(ts.cancelWakeCh)
			ts.cancelWakeClosed = true
		}
	}
	return ts.cancelWakeCh
}

// closeCancelWakeLocked closes the cancel wake channel exactly once. ts.mu
// must be held.
func (ts *turnState) closeCancelWakeLocked() {
	if ts.cancelWakeClosed {
		return
	}
	if ts.cancelWakeCh == nil {
		ts.cancelWakeCh = make(chan struct{})
	}
	close(ts.cancelWakeCh)
	ts.cancelWakeClosed = true
}

// cancelRequestedBeforeRetry reports whether a claimed Stop/cancel has
// already reached this turn, so an announced retry must not start (issue
// #1664 B7). The claim alone decides: once an administrative cancel's
// wrap-up request is built, gracefulInterruptRequested reports false, yet a
// timed-out wrap-up call must still not be retried (#1664 R3-7). Hard abort
// is checked separately by its callers.
func (ts *turnState) cancelRequestedBeforeRetry() bool {
	return ts.cancelFired.Load()
}

// waitRetryBackoff waits out a provider-retry backoff. It returns ctx's error
// when the turn context ends (hard abort), context.Canceled when a claimed
// Stop/cancel arrives during the wait (issue #1664 B7: no further provider
// call and no further retry frame after Stop), and nil when the backoff
// elapsed.
func (ts *turnState) waitRetryBackoff(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ts.cancelWake():
		return context.Canceled
	case <-timer.C:
		return nil
	}
}

func (ts *turnState) gracefulInterruptRequested() (bool, string) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.gracefulInterrupt && !ts.gracefulTerminalUsed, ts.gracefulInterruptHint
}

func (ts *turnState) markGracefulTerminalUsed() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.gracefulTerminalUsed = true
}

func (ts *turnState) requestHardAbort() bool {
	return ts.requestHardAbortWithStop(false)
}

// Only the matching accepted Stop escalation supplies selectedStop. A generic
// hard abort or detach must not acquire the ordinary save-expiry publish right.
func (ts *turnState) requestHardAbortWithStop(selectedStop bool) bool {
	ts.mu.Lock()
	if ts.hardAbort {
		ts.mu.Unlock()
		return false
	}
	ts.hardAbort = true
	stopAccepted := ts.cancelFired.Load() && ts.stopRequested.Load()
	cut := ts.claimToolCutLocked(selectedStop && stopAccepted && ts.toolSaveTerminal != nil)
	turnCancel := ts.turnCancel
	providerCancel := ts.providerCancel
	appendCancel := ts.toolResultAppendCancel
	ts.mu.Unlock()

	// End compute before any receipt write. The cut already owns the
	// unclaimed ends and cannot wait for an uncooperative body.
	if providerCancel != nil {
		providerCancel()
	}
	if appendCancel != nil {
		if stopAccepted {
			appendCancel(errToolResultAppendStopped)
		} else {
			appendCancel(context.Canceled)
		}
	}
	if turnCancel != nil {
		turnCancel()
	}
	if cut != nil {
		go cut.writeEnds(ts)
	}
	return true
}

func (ts *turnState) hardAbortRequested() bool {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.hardAbort
}

// revertEmptiedTranscript retracts every projection effect the D5 pass appended
// during this turn (ADR-066 FR-020/FR-022): the window's projection set has just
// been rolled back to turn start, so the transcript must stop claiming those
// results are projected. A retract restores the exact pre-effect value, whatever
// the number of repeated projections. A failed retract keeps the effects for a
// later attempt.
func (ts *turnState) revertEmptiedTranscript() error {
	// Serialize with the effect-list updates so concurrent restores cannot
	// retract the same prefix twice.
	ts.mu.Lock()
	defer ts.mu.Unlock()
	effects := append([]session.ArchiveAddress(nil), ts.projectionEffects...)
	if len(effects) == 0 || ts.transcriptStore == nil || ts.transcriptSessionID == "" {
		return nil
	}
	if _, err := ts.transcriptStore.RetractToolCallEffects(ts.transcriptSessionID, effects); err != nil {
		return fmt.Errorf("context rollback: transcript projection restore: %w", err)
	}
	ts.projectionEffects = ts.projectionEffects[len(effects):]
	return nil
}

func (ts *turnState) restoreSession(agent *AgentInstance) error {
	if ts.opts.NoHistory {
		return nil
	}
	ts.mu.RLock()
	start, captureErr := ts.initialWindow, ts.windowError
	ts.mu.RUnlock()
	if start == nil {
		if captureErr != nil {
			return captureErr
		}
		return fmt.Errorf("context rollback: starting window snapshot is missing")
	}
	store, ok := agent.Sessions.(session.ContextWindowStore)
	if !ok {
		return fmt.Errorf("context rollback: session store does not support atomic context checkpoints")
	}
	// session-core FR-006 / DEL-12: a rollback MUST move view/window metadata
	// and NEVER rewrite retained bytes. RollbackWindow restores the exact
	// turn-start cursor, anchor and projection AND records the aborted appended
	// span as a retained-but-excluded effect — the aborted bytes stay on disk
	// for recall, while every provider request built from the window omits them
	// (pkg/memory/window.go::RollbackWindow).
	if err := store.RollbackWindow(context.Background(), ts.sessionKey, start.Clone()); err != nil {
		return err
	}
	// Re-read so a failed rollback surfaces as a real error instead of
	// proceeding as if the turn-start window were restored. The archive KEEPS
	// the aborted bytes (FR-006), so the invariant to verify is the MODEL VIEW:
	// the window a provider request is built from must hold exactly the
	// messages visible at turn start, with the aborted span excluded.
	snap, err := store.WindowView(context.Background(), ts.sessionKey)
	if err != nil {
		return fmt.Errorf("context rollback: verify window after rollback: %w", err)
	}
	window, _ := snap.History()
	if len(window) != ts.initialHistoryLength {
		return fmt.Errorf("context rollback: window holds %d messages after rollback, expected %d", len(window), ts.initialHistoryLength)
	}
	if err := ts.revertEmptiedTranscript(); err != nil {
		return err
	}
	return agent.Sessions.Save(ts.sessionKey)
}

func (ts *turnState) interruptHintMessage() providers.Message {
	_, hint := ts.gracefulInterruptRequested()
	content := "Interrupt requested. Stop scheduling tools and provide a short final summary."
	if hint != "" {
		content += "\n\nInterrupt hint: " + hint
	}
	return providers.Message{
		Role:    "user",
		Content: content,
	}
}

// SubTurn-related methods

// Finish marks the turn as finished and closes the pendingResults channel.
//
// When cancelFired is true (i.e. handleCancel claimed this turn), Finish
// invokes the onCancelFinish callback exactly once with the cancel method
// ("hard" when isHardAbort, "graceful" otherwise). The callback is called
// from within the goroutine that finishes the turn, so it must not block or
// call back into the agent loop with any locks held.
func (ts *turnState) Finish(isHardAbort bool) {
	if isHardAbort {
		ts.finishedByHardAbort.Store(true)
	}
	ts.isFinished.Store(true)
	if ts.transcriptStore != nil && ts.transcriptSessionID != "" {
		ts.transcriptStore.DropKeptWindow(ts.transcriptSessionID)
	}

	// Ensure finishedChan exists before entering closeOnce.Do.
	// Finished() is the single point of lazy creation; calling it here
	// guarantees that Finish() and all Finished() callers share the
	// exact same channel instance, eliminating the race where closeOnce.Do
	// used to create a second channel that Finished() would never return.
	ch := ts.Finished()

	// Signal completion exactly once.
	//
	// pendingResults is intentionally NOT closed here. Closing it while
	// deliverSubTurnResult may hold a local copy of the channel reference and be
	// mid-select-send creates an unavoidable runtime-level race between
	// closechan() and chansend() that the race detector flags even when the
	// channel field itself is zeroed under a mutex. Instead we rely on the
	// finishedChan close as the sole stop signal; all consumers of pendingResults
	// use non-blocking select+default (loop.go) or select+Finished() (subturn.go)
	// so they never block waiting for a close. The channel is garbage-collected
	// once all references drop after the turn is finished.
	//
	// The steered-turn admission slot is NOT released here. Every holder of
	// one releases it explicitly, at the site that claimed it — the delegate
	// front in steer_launcher.go::dispatchSteeredSessionWithReservation's
	// dispatch goroutine, the task front through the callback handed to
	// task_executor.go::dispatchLaunchedTask. The loop back-reference is not
	// an admission reservation: release stays with the site that claimed it.
	ts.closeOnce.Do(func() {
		if ch != nil {
			close(ch)
		}
	})

	// Cancel the turn context
	if ts.cancelFunc != nil {
		ts.cancelFunc()
	}

	// Hard abort cascades to all child turns
	if isHardAbort && ts.al != nil {
		ts.mu.RLock()
		children := append([]string(nil), ts.childTurnIDs...)
		ts.mu.RUnlock()
		for _, childID := range children {
			if val, ok := ts.al.activeTurnStates.Load(childID); ok {
				childTS, ok := val.(*turnState)
				if !ok {
					logger.ErrorCF("agent", "activeTurnStates: invariant violated — unexpected value type, skipping child hard-abort cascade",
						map[string]any{"child_turn_id": childID, "got_type": fmt.Sprintf("%T", val)})
					continue
				}
				childTS.Finish(true)
			}
		}
	}

	// If handleCancel claimed this turn, fire the post-cancel callback exactly
	// once. Swap the callback to nil under the write-lock so that concurrent or
	// repeated Finish calls (e.g. runTurn's own deferred Finish call running
	// after an explicit Finish(true) from a hard abort) cannot invoke it a
	// second time (FR-15).
	if ts.cancelFired.Load() {
		ts.mu.Lock()
		cb := ts.onCancelFinish
		ts.onCancelFinish = nil
		ts.mu.Unlock()
		if cb != nil {
			method := "graceful"
			if isHardAbort {
				method = "hard"
			}
			cb(method)
		}
	}
}

// Finished returns a channel that is closed when the turn finishes.
// finishedChan is always initialized by newTurnState for production turns.
// For ad-hoc test struct literals that skip newTurnState, we lazily create
// the channel here under mu.Lock so that Finish() and all Finished() callers
// always share the same channel instance. The lazy-creation path is the
// single authoritative creator; Finish() calls Finished() before closing,
// ensuring no second channel can be created after the close.
func (ts *turnState) Finished() chan struct{} {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.finishedChan == nil {
		ts.finishedChan = make(chan struct{})
	}
	return ts.finishedChan
}

// IsAlive returns true when the turn has not yet finished. This is the
// complement of isFinished and is used by the cancel watchdog timers in
// handleCancel to decide whether to escalate to the next stage.
func (ts *turnState) IsAlive() bool {
	return !ts.isFinished.Load()
}

// SetOnCancelFinish registers a callback that Finish() will invoke exactly
// once when cancelFired==true and the turn exits. The callback receives the
// cancel method ("graceful" or "hard"). Calling this more than once replaces
// the previous callback; it must be called before handleCancel calls Finish
// (i.e. before the timers fire).
func (ts *turnState) SetOnCancelFinish(fn func(cancelMethod string)) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.onCancelFinish = fn
}
