package agent

import (
	"context"
	"errors"
	"sync"
	"time"
)

const startedToolCutLimit = 3 * time.Second

// errToolCutTimeLimit is the cut's own time limit. It is not a
// context.DeadlineExceeded, which the chat explains as a model provider that
// did not answer.
var errToolCutTimeLimit = errors.New("the tool call's end was not saved before the stop gave up")

type cutToolSlot struct {
	outcome *startedToolOutcome
	owned   bool
}

// A hard cut owns all unclaimed ends at once, but writes them in reply order.
// A single deadline covers the entire cut, including any earlier claimed write.
type startedToolCut struct {
	al      *AgentLoop
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
	err     error // published by done
	unsaved bool  // published by done: an end's save had not returned at the deadline

	slots        []cutToolSlot
	ordinaryStop bool
	pictures     []func()
}

// toolCheckpointFailure is independent of whether the terminal receipt was saved.
// The turn owns the cause; the hard cut can use it even after the receipt closes.
type toolCheckpointFailure struct {
	al              *AgentLoop
	cause           error
	noCutOwnsNotice bool
}

func (ts *turnState) rememberToolCheckpointFailure(al *AgentLoop, cause error) {
	if cause == nil {
		return
	}
	switch TranslateTurnError(cause).Code {
	case CodeTurnCanceled, CodeTurnTimedOut, CodeJudgeTimeLimit, CodeContextTooLong:
		return // Keep existing typed turn exits separate from save failures.
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.toolCheckpointFailure == nil && (ts.toolCut == nil || ts.toolCut.ctx.Err() == nil) {
		ts.toolCheckpointFailure = &toolCheckpointFailure{al: al, cause: cause}
	}
}

// claimToolCheckpointNotice keeps the ordinary exit's notice when it wins
// before a cut. A cut that already owns it publishes the existing save notice.
func (ts *turnState) claimToolCheckpointNotice() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if primary := ts.toolCheckpointFailure; primary != nil {
		if ts.hardAbort {
			return false
		}
		primary.noCutOwnsNotice = true
	}
	return true
}

// claimToolCutLocked runs at the same decision as the hard abort. Reserved
// bodies can no longer enter, even if their start I/O returns during the cut.
func (ts *turnState) claimToolCutLocked(ordinaryStop bool) *startedToolCut {
	ts.pruneSavedToolEndsLocked()
	var al *AgentLoop
	if len(ts.startedTools) != 0 {
		al = ts.startedTools[0].al
	} else if primary := ts.toolCheckpointFailure; primary != nil {
		al = primary.al
	} else {
		return nil
	}
	ctx, cancel := context.WithTimeoutCause(context.Background(), startedToolCutLimit, errToolCutTimeLimit)
	cut := &startedToolCut{al: al, ctx: ctx, cancel: cancel, done: make(chan struct{}), ordinaryStop: ordinaryStop}
	ts.toolCut = cut
	cut.slots = make([]cutToolSlot, 0, len(ts.startedTools))
	for _, o := range ts.startedTools {
		owned := o.state == toolReserved || o.state == toolEntered
		if owned {
			o.state, o.cutOwned = toolEndByCut, true
		}
		if o.picture != nil {
			if finish := o.picture.TakePictureCleanup(); finish != nil {
				cut.pictures = append(cut.pictures, finish)
			}
		}
		cut.slots = append(cut.slots, cutToolSlot{outcome: o, owned: owned})
	}
	return cut
}

func (c *startedToolCut) writeEnds(ts *turnState) {
	var firstErr error
	for _, slot := range c.slots {
		o := slot.outcome
		var err error
		if slot.owned {
			err = o.writeCutEnd(c.ctx)
		} else {
			// No body wait: this is the signal from the sole end writer.
			select {
			case <-c.ctx.Done():
				err = context.Cause(c.ctx)
			case <-o.endDone:
				err = o.endErr
			}
		}
		if firstErr == nil {
			firstErr = err
		}
		if c.timeIsUp() {
			if firstErr == nil {
				firstErr = context.Cause(c.ctx)
			}
			break
		}
	}
	if !c.timeIsUp() && c.hasPendingEndConfirmation() && ts.transcriptStore != nil {
		// The worker timestamps each exact end, even if this prefix wait
		// wakes after the deadline. The finalizer separately saves the answer
		// and Stop note; neither is part of the tool cut.
		if err := ts.transcriptStore.WaitSaved(c.ctx, ts.transcriptSessionID); firstErr == nil {
			firstErr = err
		}
	}
	c.finish(ts, firstErr)
}

func (c *startedToolCut) hasPendingEndConfirmation() bool {
	for _, slot := range c.slots {
		if slot.outcome.savedEnd().at.IsZero() {
			return true
		}
	}
	return false
}

// cancel starts the shared cut when a running call requests a hard abort.
// A call cannot cancel its own receipt ahead of earlier slots.
func (o *startedToolOutcome) cancel() {
	o.ts.requestHardAbort()
}

// writeCutEnd is used only by the cut that already owns this receipt.
func (o *startedToolOutcome) writeCutEnd(ctx context.Context) (err error) {
	defer func() { o.finishEnd(err) }()
	select {
	case <-o.startShown:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	call := o.terminalRecord("cancelled", "")
	var startInFlight bool
	select {
	case <-o.startDone:
	default:
		startInFlight = true
	}
	// A live cancellation is not a storage acknowledgement. If dispatch is
	// still admitting the start, the matching live end need not wait for it.
	// With an established start, preserve receipt order: admit the end before
	// showing it. For native chats that admission still does not wait for sync.
	shown := false
	if startInFlight && o.allowEndPublication() {
		o.emitTerminal(call, "")
		shown = true
	}
	select {
	case <-o.startDone:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if o.ts.transcriptStore != nil {
		if rec, ok := o.ts.callRecordFor(call.ID); !ok || rec.tc.Status != toolCallStatusRunning {
			return o.endSaved(nil) // no start to settle, and no new end record
		}
	}
	err = o.writeEndTranscript(ctx, call)
	if err == nil {
		err = context.Cause(ctx)
	}
	if err == nil && !shown && o.allowEndPublication() {
		o.emitTerminal(call, "")
	}
	return err
}

// timeIsUp stops an ordinary Stop at the deadline itself. The context's timer
// can wake a little later.
func (c *startedToolCut) timeIsUp() bool {
	if c.ctx.Err() != nil {
		return true
	}
	deadline, _ := c.ctx.Deadline()
	return c.ordinaryStop && !time.Now().Before(deadline)
}

// savesAtDeadline reports whether any end had no returned save at the
// deadline, begun or not, and the first error a save returned.
func (c *startedToolCut) savesAtDeadline() (unsaved bool, firstErr error) {
	deadline, _ := c.ctx.Deadline()
	for _, slot := range c.slots {
		save := slot.outcome.savedEnd()
		if save.at.IsZero() || save.at.After(deadline) {
			unsaved = true
			continue
		}
		if firstErr == nil {
			firstErr = save.err
		}
	}
	return unsaved, firstErr
}

// finish decides once, for every caller, how the cut ended. For an ordinary
// Stop only the saves count, so a deadline noticed late is no failure of its own.
func (c *startedToolCut) finish(ts *turnState, err error) {
	c.once.Do(func() {
		unsaved, saveErr := c.savesAtDeadline()
		c.unsaved = unsaved
		if c.ordinaryStop {
			err = saveErr
			if unsaved && err == nil {
				err = errToolCutTimeLimit
			}
		}
		showNotice := true
		ts.mu.RLock()
		primary := ts.toolCheckpointFailure
		if primary != nil {
			err = primary.cause
			showNotice = !primary.noCutOwnsNotice
		}
		ts.mu.RUnlock()
		expired := unsaved && c.ordinaryStop && ts.toolSaveTerminal.publish.Load() != nil
		if err != nil {
			c.err = &messageNotSavedError{role: "tool", cause: err}
			if showNotice && (primary != nil || !expired) {
				// The disk may be the reason we timed out. Do not queue
				// another write to the same disk to make the failure visible.
				c.al.showToolEndSaveFailure(ts, c.err, false)
			}
			if expired {
				// Seal exact live ownership before opening the join. A later
				// ordinary reply reads this decision without taking a claim.
				// An earlier failure has its own notice, so only done follows it.
				ts.publishToolSaveDeadline(primary == nil && ts.claimToolEndFailureNotice())
			}
		}
		close(c.done)
		c.cancel()
		finishPicturesPrivately(c.pictures)
	})
}

// settleCancelledTool is the common join for the controller and the exiting
// turn. It never waits beyond the cut's original deadline for a store write.
func (ts *turnState) settleCancelledTool() error {
	ts.mu.RLock()
	cut := ts.toolCut
	ts.mu.RUnlock()
	if cut == nil {
		return nil
	}
	select {
	case <-cut.done:
	case <-cut.ctx.Done():
		cut.finish(ts, context.Cause(cut.ctx))
	}
	return cut.err
}

func (ts *turnState) cancelStartedTool() {
	_ = ts.settleCancelledTool()
}
