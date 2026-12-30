package agent

import (
	"context"
	"sync"
	"time"
)

const startedToolCutLimit = 3 * time.Second

type cutToolSlot struct {
	outcome *startedToolOutcome
	owned   bool
}

// A hard cut owns all unclaimed ends at once, but writes them in reply order.
// A single deadline covers the entire cut, including any earlier claimed write.
type startedToolCut struct {
	al     *AgentLoop
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	err    error // published by done

	pictures []func()
}

// claimToolCutLocked runs at the same decision as the hard abort. Reserved
// bodies can no longer enter, even if their start I/O returns during the cut.
func (ts *turnState) claimToolCutLocked() (*startedToolCut, []cutToolSlot) {
	if len(ts.startedTools) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), startedToolCutLimit)
	cut := &startedToolCut{al: ts.startedTools[0].al, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	ts.toolCut = cut
	slots := make([]cutToolSlot, 0, len(ts.startedTools))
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
		slots = append(slots, cutToolSlot{outcome: o, owned: owned})
	}
	return cut, slots
}

func (c *startedToolCut) writeEnds(ts *turnState, slots []cutToolSlot) {
	var firstErr error
	for _, slot := range slots {
		o := slot.outcome
		var err error
		if slot.owned {
			err = o.writeCutEnd(c.ctx)
		} else {
			// No body wait: this is the signal from the sole end writer.
			select {
			case <-c.ctx.Done():
				err = c.ctx.Err()
			case <-o.endDone:
				err = o.endErr
			}
		}
		if firstErr == nil {
			firstErr = err
		}
		if deadlineErr := c.ctx.Err(); deadlineErr != nil {
			if firstErr == nil {
				firstErr = deadlineErr
			}
			break
		}
	}
	c.finish(ts, firstErr)
}

// cancel starts the shared cut when a running call requests a hard abort.
// A call cannot cancel its own receipt ahead of earlier slots.
func (o *startedToolOutcome) cancel() {
	o.ts.requestHardAbort()
}

// writeCutEnd is used only by the cut that already owns this receipt.
func (o *startedToolOutcome) writeCutEnd(ctx context.Context) error {
	select {
	case <-o.startDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	call := o.terminalRecord("cancelled", "")
	err := o.ts.appendToolCallTranscript(call)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && o.allowEndPublication() {
		o.emitTerminal(call, "")
	}
	o.finishEnd(err)
	return err
}

func (c *startedToolCut) finish(ts *turnState, err error) {
	c.once.Do(func() {
		if err != nil {
			c.err = &messageNotSavedError{role: "tool", cause: err}
			// The disk may be the reason we timed out. Make the failure
			// visible without queuing behind another write to that disk.
			c.al.showToolEndSaveFailure(ts, c.err, false)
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
		cut.finish(ts, cut.ctx.Err())
	}
	return cut.err
}

func (ts *turnState) cancelStartedTool() {
	_ = ts.settleCancelledTool()
}
