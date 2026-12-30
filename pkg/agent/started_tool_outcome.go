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
	// mu orders the writes of the call's record. It can be held for as long as
	// the disk takes, so nothing is published while it is held, and a hard cut
	// ends the contexts of the turn before it takes it.
	mu        sync.Mutex
	ts        *turnState
	al        *AgentLoop
	call      session.ToolCall
	startedAt time.Time
	settled   bool
	cancelled bool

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
		cancelDone: make(chan struct{}),
	}
	// A tool hook may redirect the call to a different tool.
	if ex.toolName == ex.ledgerToolName {
		o.call.ActivityDescription = ex.activityDescription
	}
	if !at.IsZero() {
		startedAt := at.UTC()
		o.call.StartedAt = &startedAt
	}
	ts.startedTool = o
	ex.started = o
	return o
}

// startedToolDisplayMetadata reads the immutable receipt; a pre-start refusal
// may emit an event for display but has no admitted execution metadata.
func (ex *agentLoopRunTurnToolsExecute) startedToolDisplayMetadata() (*time.Time, string) {
	if ex.started == nil {
		return nil, ""
	}
	return ex.started.call.StartedAt, ex.started.call.ActivityDescription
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
	ts := o.ts
	o.mu.Lock()
	if o.settled {
		o.mu.Unlock()
		return
	}
	// 6c UAT U-D1-6 / AC-D1-6: the call's transcript record is written now, at
	// dispatch, so its saved position is the live order (A, tool, a steer
	// accepted while it runs, B). Its outcome settles this record in place.
	// Holding mu across the write makes a racing cancel() settle that record
	// instead of adding a second one.
	running := o.call
	running.Status = toolCallStatusRunning
	err := ts.appendToolCallTranscript(running)
	o.mu.Unlock()
	if err != nil {
		// 6c CHECK F1: a refused dispatch receipt is reported through the same
		// visible session-save channel as cancel(), outside o.mu like there.
		// The tool still runs: its execution is unaffected, and its outcome is
		// then appended as a fresh record, so the call is never lost.
		o.al.reportSessionSaveFailure(ts, &messageNotSavedError{role: "tool", cause: err})
	}
}

// cancelStartedTool settles the turn's started call as cancelled. It waits for
// a write of the call's record that is under way, so a hard cut ends the
// contexts of the turn first.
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
	call := o.call
	call.Status = "cancelled"
	duration := time.Since(o.startedAt)
	call.DurationMS = duration.Milliseconds()
	// No archive line/model admission is invented. This reuses the addressed
	// append/guarded pending settlement used by ordinary display receipts.
	err := o.ts.appendToolCallTranscript(call)
	o.mu.Unlock()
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
			AgentID:   o.ts.resolveActiveAgentID(),
			StartedAt: call.StartedAt, ActivityDescription: call.ActivityDescription,
		})
	})
}

func (o *startedToolOutcome) complete(write func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cancelled || o.ts.hardAbortRequested() || o.ts.abandoned.Load() {
		return context.Canceled
	}
	if o.settled {
		return nil
	}
	if err := write(); err != nil {
		return err
	}
	o.settled = true
	return nil
}
