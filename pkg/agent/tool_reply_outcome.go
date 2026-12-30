package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	toolSteerSkipReason = "queued user steering message"
	toolSteerSkipText   = "Skipped due to queued user message."
)

// A resume marker or an approval wake is not new steering. The actual dequeue
// stays on the turn after settlement, and parked turns retain their input.
func (al *AgentLoop) toolSteeringWaiting(scope string) bool {
	sq := al.steering
	if sq == nil {
		return false
	}
	sq.mu.Lock()
	defer sq.mu.Unlock()
	return sq.toolInputWaitingLocked(scope)
}

func (sq *steeringQueue) toolInputWaitingLocked(scope string) bool {
	return slices.ContainsFunc(sq.queues[normalizeSteeringScope(scope)], func(item steeringQueueItem) bool {
		return !item.resumeOnly && item.secretRequestID == ""
	})
}

func (ex *agentLoopRunTurnToolsExecute) cancelReplyBodies() {
	if ex.cancelUnsettledBodies != nil {
		ex.cancelUnsettledBodies()
	}
}

func (ex *agentLoopRunTurnToolsExecute) abortToolDispatch(stage string) agentLoopRunTurnToolsExecuteFlow {
	rt := ex.rx.rr.rq.ri.rf.rt
	if err := rt.ts.settleCancelledTool(); err != nil {
		// The cut already emitted the save error. A rollback or notice
		// write here could wait on the same store past the cut deadline.
		ex.rx.rr.rq.ri.turnStatus = TurnEndStatusError
		ex.rx.ret0, ex.rx.ret1 = turnResult{status: TurnEndStatusError, turnFailed: true}, err
	} else {
		ex.rx.rr.rq.ri.turnStatus = TurnEndStatusAborted
		ex.rx.ret0, ex.rx.ret1 = rt.al.abortTurn(rt.ts, stage, hardInterruptAbortReason)
	}
	return agentLoopRunTurnToolsExecuteReturn
}

// toolEndWriteError distinguishes a refused end write from an earlier
// checkpoint failure for which the trigger still needs a terminal receipt.
type toolEndWriteError struct{ error }

func (ex *agentLoopRunTurnToolsExecute) exitToolCheckpoint(cause error) agentLoopRunTurnToolsExecuteFlow {
	ex.cancelReplyBodies()
	ex.releaseAsyncCallback()
	var writeErr *toolEndWriteError
	if errors.As(cause, &writeErr) {
		if ex.started != nil {
			ex.started.finishEnd(writeErr.error)
		}
		return ex.startedWriteFailure(writeErr.error)
	}
	if ex.started != nil {
		if err := ex.failStartedReceipt(TranslateTurnError(cause).Message); err != nil {
			return ex.startedWriteFailure(err)
		}
	}
	return ex.contextWindowExit(cause)
}

func (ex *agentLoopRunTurnToolsExecute) failStartedReceipt(text string) error {
	o := ex.started
	if !ex.endClaimed {
		owned, err := o.claimEnd()
		if !owned {
			return err
		}
	}
	call := o.terminalRecord("error", text)
	err := o.ts.appendToolCallTranscript(call)
	if err == nil && o.allowEndPublication() {
		o.emitTerminal(call, text)
	}
	o.finishEnd(err)
	return err
}

// startedWriteFailure is for a failed end write. Do not retry the end, and do
// not reward the body with a live result when the transcript refused it.
func (ex *agentLoopRunTurnToolsExecute) startedWriteFailure(err error) agentLoopRunTurnToolsExecuteFlow {
	ex.cancelReplyBodies()
	rt := ex.rx.rr.rq.ri.rf.rt
	if rt.ts.hardAbortRequested() {
		return ex.abortToolDispatch("tool_result")
	}
	wrapped := &messageNotSavedError{role: "tool", cause: err}
	rt.al.showToolEndSaveFailure(rt.ts, wrapped, true)
	ex.rx.rr.rq.ri.turnStatus = TurnEndStatusError
	ex.rx.ret0, ex.rx.ret1 = turnResult{status: TurnEndStatusError, turnFailed: true}, wrapped
	return agentLoopRunTurnToolsExecuteReturn
}

// A failed end can be observed by both the turn and the hard cut. Only one
// reports it, and the cut never waits on the durable error notice.
func (al *AgentLoop) showToolEndSaveFailure(ts *turnState, err error, persist bool) {
	ts.mu.Lock()
	alreadyShown := ts.toolEndFailureShown
	ts.toolEndFailureShown = true
	ts.mu.Unlock()
	if alreadyShown {
		return
	}
	if persist {
		al.reportSessionSaveFailure(ts, err)
	} else {
		al.emitSessionSaveFailure(ts, err)
	}
}

func (ex *agentLoopRunTurnToolsExecute) settleUnentered(tc providers.ToolCall) agentLoopRunTurnToolsExecuteFlow {
	rt := ex.rx.rr.rq.ri.rf.rt
	if rt.ts.hardAbortRequested() {
		return ex.abortToolDispatch("before_tool_exec")
	}
	status, text := "skipped", toolSteerSkipText
	if rt.ts.cancelFired.Load() || rt.turnCtx.Err() != nil {
		status, text = "cancelled", stopSkipMessage
	}
	call := ex.started.terminalRecord(status, text)
	return ex.settleStartedDecision(tc, call, text)
}

// settleStartedDecision pairs a reserved start with one non-successful end.
// A refusal before reservation instead uses the existing non-started path.
func (ex *agentLoopRunTurnToolsExecute) settleStartedDecision(tc providers.ToolCall, call session.ToolCall, text string) agentLoopRunTurnToolsExecuteFlow {
	o := ex.started
	owned, err := o.claimEnd()
	if !owned {
		if err != nil {
			return ex.startedWriteFailure(err)
		}
		return agentLoopRunTurnToolsExecuteContinue
	}
	checkpointErr := ex.admitAndCheckpoint(toolResultAdmission{
		Tool: tc.Name, ToolCallID: tc.ID, Content: text, IsError: true, ParallelN: len(ex.rx.rr.normalizedToolCalls),
	})
	err = o.ts.appendToolCallTranscript(call)
	if err == nil && o.allowEndPublication() {
		o.emitTerminal(call, text)
	}
	o.finishEnd(err)
	if err != nil {
		return ex.startedWriteFailure(err)
	}
	if checkpointErr != nil {
		return ex.contextWindowExit(checkpointErr)
	}
	return agentLoopRunTurnToolsExecuteContinue
}

// A tool that escalated an already-started call still owes one end, not a
// second non-started refusal. Both paths keep the headless denial wording.
func (ex *agentLoopRunTurnToolsExecute) recordHeadlessAskOutcome(tc providers.ToolCall, denialReason, transcriptReason, denyMsg string) agentLoopRunTurnToolsExecuteFlow {
	if ex.started != nil {
		cls, _ := ClassifyDenial(transcriptReason)
		call := ex.started.terminalRecord(toolCallStatusDenied, "")
		call.Result = map[string]any{
			"error": true, "text": askDenialText(transcriptReason),
			"reason": transcriptReason, "permanent": cls.Permanent,
		}
		if flow := ex.settleStartedDecision(tc, call, denyMsg); flow != agentLoopRunTurnToolsExecuteContinue {
			return flow
		}
		return agentLoopRunTurnToolsExecuteNext
	}
	ex.settleRefusedCall(tc, transcriptReason)
	if err := ex.admitAndCheckpoint(toolResultAdmission{
		Tool: tc.Name, ToolCallID: tc.ID, Content: denyMsg, IsError: true, ParallelN: len(ex.rx.rr.normalizedToolCalls),
	}); err != nil {
		return ex.contextWindowExit(err)
	}
	rt := ex.rx.rr.rq.ri.rf.rt
	rt.al.emitEvent(EventKindToolExecSkipped, rt.ts.eventMeta("runTurn", "turn.tool.skipped"), ToolExecSkippedPayload{
		Tool: ex.toolName, Reason: fmt.Sprintf("permission_denied (ask auto-denied: %s)", denialReason),
	})
	return agentLoopRunTurnToolsExecuteNext
}

// closeUnresolvedToolEnds handles a turn that exits without admitting these
// bodies' results. A hard cut owns the same receipts via its separate join.
func (ts *turnState) closeUnresolvedToolEnds() error {
	ts.mu.RLock()
	open := slices.Clone(ts.startedTools)
	ts.mu.RUnlock()
	var firstErr error
	var pictures []func()
	defer func() { finishPicturesPrivately(pictures) }()
	for _, o := range open {
		owned, err := o.claimEnd()
		if !owned {
			if errors.Is(err, context.Canceled) && ts.hardAbortRequested() {
				return ts.settleCancelledTool()
			}
			continue
		}
		if o.picture != nil {
			if finish := o.picture.TakePictureCleanup(); finish != nil {
				pictures = append(pictures, finish)
			}
		}
		call := o.terminalRecord("cancelled", "")
		err = ts.appendToolCallTranscript(call)
		if err == nil && o.allowEndPublication() {
			o.emitTerminal(call, "")
		}
		o.finishEnd(err)
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Paid answers already handed off keep their files and usage. This ordered
// private tail cannot delay Stop or publish a successful tool result.
func finishPicturesPrivately(pictures []func()) {
	if len(pictures) == 0 {
		return
	}
	go func() {
		for _, finish := range pictures {
			finish()
		}
	}()
}
