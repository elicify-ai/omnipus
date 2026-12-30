package agent

import (
	"context"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// startedToolOutcome serializes the display receipt with confirmed cancellation.
// It owns only a dispatched call, never the remaining advertised/queued calls.
// Normal model admission and its generation/abandonment fences remain separate.
type startedToolOutcome struct {
	// mu only orders ownership of the start write and the single terminal
	// write. A terminal writer follows an in-flight start outside the lock.
	mu           sync.Mutex
	ts           *turnState
	al           *AgentLoop
	call         session.ToolCall
	startedAt    time.Time
	startWritten chan struct{}
	writeDone    chan struct{}
	settled      bool
	cancelled    bool

	// showMu orders the live start and the live end of a cancelled call. It
	// guards memory only.
	showMu     sync.Mutex
	startShown bool
	showEnd    func() // the end that was ready before the start was out
	// cancelDone is closed when the cancelled end is out, or its save failure
	// is reported.
	cancelDone chan struct{}
}

func (ex *agentLoopRunTurnToolsExecute) beginStartedTool(tc providers.ToolCall, at time.Time) bool {
	o := ex.reserveStartedTool(tc, at)
	if o == nil {
		return false
	}
	o.markStartShown()
	o.writeStartedReceipt()
	return true
}

// reserveStartedTool makes the call the turn's started call, in memory only.
// It returns nil after a hard abort or abandonment. The caller then shows the
// start (markStartShown) and writes the running record (writeStartedReceipt).
func (ex *agentLoopRunTurnToolsExecute) reserveStartedTool(tc providers.ToolCall, at time.Time) *startedToolOutcome {
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort || ts.abandoned.Load() {
		return nil
	}
	o := &startedToolOutcome{
		ts: ts, al: ex.rx.rr.rq.ri.rf.rt.al, startedAt: at,
		call: session.ToolCall{
			ID: session.ToolCallID(tc.ID), Tool: ex.toolName,
			Parameters:       cloneEventArguments(ex.recordArgs),
			ParentToolCallID: session.ToolCallID(ts.parentSpawnCallID),
		},
		writeDone:  make(chan struct{}),
		cancelDone: make(chan struct{}),
	}
	ts.startedTool = o
	ex.started = o
	return o
}

// markStartShown says that the live start of the call is out. A cancel that
// was ready before left its end here, and it follows now.
func (o *startedToolOutcome) markStartShown() {
	o.showMu.Lock()
	o.startShown = true
	showEnd := o.showEnd
	o.showEnd = nil
	o.showMu.Unlock()
	if showEnd != nil {
		showEnd()
	}
}

// showAfterStart runs showEnd once the live start is out: now, or later in
// markStartShown. It never waits for the start.
func (o *startedToolOutcome) showAfterStart(showEnd func()) {
	o.showMu.Lock()
	if !o.startShown {
		o.showEnd = showEnd
		o.showMu.Unlock()
		return
	}
	o.showMu.Unlock()
	showEnd()
}

// writeStartedReceipt writes the running record of a reserved call, unless a
// cancel has already written the record of the call.
func (o *startedToolOutcome) writeStartedReceipt() {
	o.mu.Lock()
	if o.settled || o.startWritten != nil {
		o.mu.Unlock()
		return
	}
	startWritten := make(chan struct{})
	o.startWritten = startWritten
	o.mu.Unlock()

	running := o.call
	running.Status = toolCallStatusRunning
	err := o.ts.appendToolCallTranscript(running)
	close(startWritten)
	if err != nil {
		o.al.reportSessionSaveFailure(o.ts, &messageNotSavedError{role: "tool", cause: err})
	}
}

// cancelStartedTool selects the cancelled outcome without joining the drive
// or the tool. The writer owns the selected outcome from then on.
func (ts *turnState) cancelStartedTool() {
	if o := ts.currentStartedTool(); o != nil {
		o.cancel()
	}
}

func (ts *turnState) currentStartedTool() *startedToolOutcome {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.startedTool
}

// settleCancelledTool runs on the turn's own goroutine when the turn is done
// with its calls. After a hard cut it returns once the cancelled call is saved
// and its end is out, so both come before the end of the turn. The hard cut
// itself waits for neither.
func (ts *turnState) settleCancelledTool() {
	o := ts.currentStartedTool()
	if o == nil || !ts.hardAbortRequested() {
		return
	}
	o.markStartShown() // also after a panic, or an end left here would never go out
	o.cancel()
	o.mu.Lock()
	cancelled := o.cancelled
	o.mu.Unlock()
	if cancelled {
		<-o.cancelDone
	}
}

func (o *startedToolOutcome) cancel() {
	o.mu.Lock()
	if o.settled {
		o.mu.Unlock()
		return
	}
	o.settled, o.cancelled = true, true
	startWritten := o.startWritten
	o.mu.Unlock()
	go o.saveCancelled(startWritten, time.Since(o.startedAt))
}

func (o *startedToolOutcome) saveCancelled(startWritten <-chan struct{}, duration time.Duration) {
	if startWritten != nil {
		<-startWritten
	}
	call := o.call
	call.Status = "cancelled"
	call.DurationMS = duration.Milliseconds()
	// The cancellation controller owns this dispatched call even if the
	// old turn was detached while the start write was in flight.
	err := o.ts.writeToolCallTranscript(call)
	close(o.writeDone)
	if err != nil {
		defer close(o.cancelDone)
		// Surface failure through the existing failed-turn/save-error channel,
		// not only a log, and never publish a successful durability claim.
		o.al.reportSessionSaveFailure(o.ts, &messageNotSavedError{role: "tool", cause: err})
		return
	}
	o.showAfterStart(func() {
		defer close(o.cancelDone)
		o.al.emitEvent(EventKindToolExecEnd, o.ts.eventMeta("runTurn", "turn.tool.cancelled"), ToolExecEndPayload{
			ToolCallID: call.ID, Tool: call.Tool, ChatID: o.ts.chatID,
			SessionID: u9ToolExecSessionIDs(o.ts), Duration: duration,
			IsError: true, Cancelled: true, ParentSpawnCallID: call.ParentToolCallID,
			AgentID: o.ts.resolveActiveAgentID(),
		})
	})
}

func (o *startedToolOutcome) complete(write func() error) error {
	o.mu.Lock()
	if o.cancelled || o.ts.hardAbortRequested() || o.ts.abandoned.Load() {
		o.mu.Unlock()
		return context.Canceled
	}
	if o.settled {
		o.mu.Unlock()
		return nil
	}
	// Claim before writing: a failure can happen after part of the terminal
	// record was admitted, so it must not let another writer try a second end.
	o.settled = true
	startWritten := o.startWritten
	o.mu.Unlock()
	defer close(o.writeDone)
	if startWritten != nil {
		<-startWritten
	}
	return write()
}
