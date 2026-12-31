package agent

import (
	"context"
	"slices"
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

// toolEndSave records a terminal write attempt's failure or confirmation.
type toolEndSave struct {
	at  time.Time
	err error
}

// A receipt is reserved once, in reply order. State and the terminal write's
// result are owned under ts.mu. Neither that lock nor the Stop admission lock
// covers a transcript write, tool body or publication.
type startedToolOutcome struct {
	ts           *turnState
	al           *AgentLoop
	call         session.ToolCall
	startedAt    time.Time
	startDone    chan struct{}
	endDone      chan struct{}
	startShown   chan struct{}
	state        startedToolState
	endErr       error
	cutOwned     bool
	endSave      atomic.Pointer[toolEndSave]
	confirmation session.ChatWriteConfirmation
	picture      *tools.PreparedToolExecution

	firstReplyCall bool
}

func (ex *agentLoopRunTurnToolsExecute) beginStartedTool(tc providers.ToolCall, at time.Time) bool {
	o := ex.reserveStartedTool(tc, at, false)
	if o == nil {
		return false
	}
	close(o.startShown)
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
		startDone: make(chan struct{}), endDone: make(chan struct{}),
		startShown: make(chan struct{}), picture: ex.pictureBody,
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort || ts.abandoned.Load() {
		return nil
	}
	ts.pruneSavedToolEndsLocked()
	ts.startedTools = append(ts.startedTools, o)
	ex.started = o
	return o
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

// writeEndTranscript observes this exact addressed write, not a later chat
// prefix. Normal turns can use its readable result while confirmation runs.
func (o *startedToolOutcome) writeEndTranscript(ctx context.Context, call session.ToolCall, archiveLine ...int) error {
	ctx = session.WithChatWriteConfirmation(ctx, &o.confirmation)
	var err error
	if o.cutOwned {
		// The cut owns a previously reserved call, not a late body result.
		err = o.ts.writeToolCallTranscript(ctx, call, archiveLine...)
	} else {
		err = o.ts.appendToolCallTranscriptContext(ctx, call, archiveLine...)
	}
	return o.endSaved(err)
}

func (o *startedToolOutcome) endSaved(err error) error {
	if err != nil || !o.confirmation.Admitted() {
		o.endSave.Store(&toolEndSave{at: time.Now(), err: err})
	}
	return err
}

func (o *startedToolOutcome) savedEnd() toolEndSave {
	if saved := o.endSave.Load(); saved != nil {
		return *saved
	}
	at, err := o.confirmation.Result()
	return toolEndSave{at: at, err: err}
}

// Keep accepted but unconfirmed ends visible to a cut. Confirmed successes
// can be forgotten; an error must stay closed and must not be retried.
func (ts *turnState) pruneSavedToolEndsLocked() {
	ts.startedTools = slices.DeleteFunc(ts.startedTools, func(o *startedToolOutcome) bool {
		if o.state != toolEndFinished || o.endErr != nil {
			return false
		}
		saved := o.savedEnd()
		return !saved.at.IsZero() && saved.err == nil
	})
}

// finishEnd publishes the outcome to any joined cut.
func (o *startedToolOutcome) finishEnd(err error) {
	ts := o.ts
	ts.mu.Lock()
	defer ts.mu.Unlock()
	o.state, o.endErr = toolEndFinished, err
	ts.pruneSavedToolEndsLocked()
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
		IsError: true, Cancelled: call.Status == "cancelled", ParentSpawnCallID: call.ParentToolCallID,
		AgentID: o.ts.resolveActiveAgentID(), Result: result,
	})
}
