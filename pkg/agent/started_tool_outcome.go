package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

type startedToolState uint8

const (
	toolReserved startedToolState = iota
	toolEntered
	toolEndByTurn
	toolEndByCut
	toolEndFinished
)

// toolEndSave is the one attempt to save a call's end: when it returned, and
// with which error.
type toolEndSave struct {
	at  time.Time
	err error
}

// A receipt is reserved once, in reply order. State and the terminal write's
// result are owned under ts.mu. Neither that lock nor the Stop admission lock
// covers a transcript write, tool body or publication.
type startedToolOutcome struct {
	ts        *turnState
	al        *AgentLoop
	call      session.ToolCall
	startedAt time.Time
	startDone chan struct{}
	endDone   chan struct{}
	state     startedToolState
	endErr    error
	cutOwned  bool
	endSave   atomic.Pointer[toolEndSave]
	picture   *tools.PreparedToolExecution

	// showMu orders the live start and the live end of a cancelled call. It
	// guards memory only.
	showMu     sync.Mutex
	startShown bool
	showEnd    func() // the end that was ready before the start was out

	firstReplyCall bool
}

func (ex *agentLoopRunTurnToolsExecute) beginStartedTool(tc providers.ToolCall, at time.Time) bool {
	o := ex.reserveStartedTool(tc, at, false)
	if o == nil {
		return false
	}
	o.writeStartedReceipt()
	return true
}

func (ex *agentLoopRunTurnToolsExecute) reserveStartedTool(tc providers.ToolCall, at time.Time, firstReplyCall bool) *startedToolOutcome {
	rt := ex.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	o := &startedToolOutcome{
		ts: ts, al: rt.al, startedAt: at, firstReplyCall: firstReplyCall,
		call: session.ToolCall{
			ID: session.ToolCallID(tc.ID), Tool: ex.toolName,
			Parameters:       cloneEventArguments(ex.recordArgs),
			ParentToolCallID: session.ToolCallID(ts.parentSpawnCallID),
		},
		startDone: make(chan struct{}), endDone: make(chan struct{}), picture: ex.pictureBody,
	}
	// A tool hook may redirect the call to a different tool.
	if ex.toolName == ex.ledgerToolName {
		o.call.ActivityDescription = ex.activityDescription
	}
	if !at.IsZero() {
		startedAt := at.UTC()
		o.call.StartedAt = &startedAt
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort || ts.abandoned.Load() {
		return nil
	}
	ts.startedTools = append(ts.startedTools, o)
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

// writeStartedReceipt attempts the running write after the live start and
// before body entry. A failed start is reported, but does not stop the body.
// A hard cut must join this attempt before updating the record in place.
func (o *startedToolOutcome) writeStartedReceipt() {
	running := o.call
	running.Status = toolCallStatusRunning
	err := o.ts.appendToolCallTranscript(running)
	close(o.startDone)
	if err != nil {
		o.al.reportSessionSaveFailure(o.ts, &messageNotSavedError{role: "tool", cause: err})
	}
}

// enter records the irrevocable body-entry decision using only memory. The
// tool is invoked by the caller after the admission locks are released.
func (o *startedToolOutcome) enter(ctx context.Context) bool {
	entered := false
	o.al.admitBeforeToolSteering(o.ts.sessionKey, o.firstReplyCall, func() {
		o.ts.admitUnlessStopped(func() {
			o.ts.mu.Lock()
			defer o.ts.mu.Unlock()
			if ctx.Err() == nil && !o.ts.hardAbort && !o.ts.abandoned.Load() && o.state == toolReserved {
				o.state = toolEntered
				entered = true
			}
		})
	})
	return entered
}

// claimEnd makes the terminal decision before any result checkpoint. A cut
// that comes second joins endDone; a late body never takes over that write.
func (o *startedToolOutcome) claimEnd() (bool, error) {
	return o.claimEndWithResultAppend(nil)
}

func (o *startedToolOutcome) claimEndWithResultAppend(cancel context.CancelCauseFunc) (bool, error) {
	o.ts.mu.Lock()
	defer o.ts.mu.Unlock()
	if o.ts.hardAbort || o.ts.abandoned.Load() || o.cutOwned {
		return false, context.Canceled
	}
	if o.state == toolEndFinished {
		return false, o.endErr
	}
	if o.state == toolEndByTurn {
		return false, context.Canceled
	}
	o.state = toolEndByTurn
	if cancel != nil {
		o.ts.toolResultAppendCancel = cancel
	}
	return true, nil
}

// endSaved notes the return of the end's save, at once and before anything is
// published, so that a cut can tell a save in time from one noticed in time.
func (o *startedToolOutcome) endSaved(err error) error {
	o.endSave.Store(&toolEndSave{at: time.Now(), err: err})
	return err
}

// finishEnd publishes the outcome to any joined cut. A failed end stays
// closed in the live set so a racing cut cannot overlook it or retry it.
func (o *startedToolOutcome) finishEnd(err error) {
	ts := o.ts
	ts.mu.Lock()
	defer ts.mu.Unlock()
	o.state, o.endErr = toolEndFinished, err
	if err == nil {
		for i, call := range ts.startedTools {
			if call == o {
				copy(ts.startedTools[i:], ts.startedTools[i+1:])
				ts.startedTools[len(ts.startedTools)-1] = nil
				ts.startedTools = ts.startedTools[:len(ts.startedTools)-1]
				break
			}
		}
	}
	close(o.endDone)
}

func (o *startedToolOutcome) complete(write func() error) error {
	claimed, err := o.claimEnd()
	if !claimed {
		return err
	}
	err = write()
	o.finishEnd(err)
	return err
}

// allowEndPublication is checked immediately before emitting a saved result.
// A timed-out hard cut cannot be followed by a late success card.
func (o *startedToolOutcome) allowEndPublication() bool {
	o.ts.mu.RLock()
	defer o.ts.mu.RUnlock()
	cut := o.ts.toolCut
	return !o.ts.abandoned.Load() && (cut == nil || !cut.timeIsUp())
}

func (o *startedToolOutcome) terminalRecord(status, message string) session.ToolCall {
	call := o.call
	call.Status = status
	call.Error = message
	call.DurationMS = time.Since(o.startedAt).Milliseconds()
	return call
}

func (o *startedToolOutcome) emitTerminal(call session.ToolCall, result string) {
	o.al.emitEvent(EventKindToolExecEnd, o.ts.eventMeta("runTurn", "turn.tool.end"), ToolExecEndPayload{
		ToolCallID: call.ID, Tool: call.Tool, ChatID: o.ts.chatID,
		SessionID: u9ToolExecSessionIDs(o.ts), Duration: time.Duration(call.DurationMS) * time.Millisecond,
		DurationMeasured: false, // cancellation default, never the tool's own return
		IsError: true, Cancelled: call.Status == "cancelled", ParentSpawnCallID: call.ParentToolCallID,
		AgentID: o.ts.resolveActiveAgentID(), Result: result,
		StartedAt:           call.StartedAt,
		ActivityDescription: call.ActivityDescription,
	})
}
