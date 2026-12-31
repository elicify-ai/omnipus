package agent

import (
	"context"
	"sync/atomic"
)

type cancelDisplayOutcome struct {
	claimed atomic.Bool
	done    chan struct{}
	write   func(context.Context, string)
}

// setOnCancelPersist separates durable display metadata from the exit audit.
// A detached execution cannot be joined, but its confirmed cancellation facts
// must already exist when the controller publishes the detached boundary.
func (ts *turnState) setOnCancelPersist(fn func(context.Context, string)) {
	ts.mu.Lock()
	ts.onCancelPersist = &cancelDisplayOutcome{done: make(chan struct{}), write: fn}
	ts.mu.Unlock()
}

func (ts *turnState) persistCancelOutcome(method string) {
	ts.persistCancelOutcomeWith(context.Background(), method)
}

func (ts *turnState) persistCancelOutcomeWith(ctx context.Context, method string) {
	if method == "hard" && ts.settleCancelledTool() != nil {
		return // the cut already reported the save failure; do not wait on disk again
	}
	ts.mu.RLock()
	persist := ts.onCancelPersist
	ts.mu.RUnlock()
	if persist == nil {
		return
	}
	if !persist.claimed.CompareAndSwap(false, true) {
		<-persist.done
		return
	}
	defer close(persist.done)
	persist.write(ctx, method)
}

// persistCancelBeforeDone writes a claimed cancel's turn_canceled record now,
// with the method Finish would report, so it is readable before the turn's
// done frame is published (#1524). The write is once-only: Finish's own
// callback later joins it instead of appending a second record. A turn no
// cancel claimed writes nothing.
func (ts *turnState) persistCancelBeforeDone() {
	if !ts.cancelFired.Load() {
		return
	}
	method := "graceful"
	if ts.hardAbortRequested() {
		method = "hard"
	}
	ts.persistCancelOutcomeWith(ts.chatWriteContext(context.Background(), ts.transcriptSessionID), method)
}
