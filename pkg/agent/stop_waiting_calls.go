package agent

import (
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// stopSkipMessage is the result of a call that had not started when Stop was
// accepted.
const stopSkipMessage = "Skipped: the turn was stopped before this tool call could start."

// stopSkipReason and stopSkipRecordText are the reason and the text a person
// reads in the chat record of such a call.
const (
	stopSkipReason     = "stop accepted"
	stopSkipRecordText = "Not run: the turn was stopped before this tool call could start."
)

// refuseAfterStop settles a call that has not started when Stop was accepted
// (#2310 FR-36: waiting calls of the turn do not start). The call gets a
// skipped result, like the calls the loop skips after an interrupt, so every
// call of the assistant message keeps its paired result. It holds for every
// tool. A step of browser_steps is not a waiting call: its call has started.
func (ex *agentLoopRunTurnToolsExecute) refuseAfterStop(tc providers.ToolCall) (agentLoopRunTurnToolsExecuteFlow, bool) {
	if ex.step != nil || !ex.rx.rr.rq.ri.rf.rt.ts.cancelFired.Load() {
		return agentLoopRunTurnToolsExecuteNext, false
	}
	return ex.skipAfterStop(tc), true
}

// skipAfterStop gives a call that does not start because Stop was accepted
// its skipped result. It is the one settlement for the check before dispatch
// (refuseAfterStop) and for a start that found Stop accepted (startCall).
func (ex *agentLoopRunTurnToolsExecute) skipAfterStop(tc providers.ToolCall) agentLoopRunTurnToolsExecuteFlow {
	if flow := ex.waitForEarlierCalls(); flow != agentLoopRunTurnToolsExecuteNext {
		return flow
	}
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	logger.InfoCF("agent", "Tool call not started: Stop was accepted",
		map[string]any{"agent_id": ts.agent.ID, "tool": ex.toolName, "tool_call_id": tc.ID})
	return ex.skipUnstartedCall(tc, stopSkipMessage, stopSkipRecordText, stopSkipReason)
}

// A skipped position is a protocol result, not a second started-call end.
// A pending approval, if any, is updated at its existing address.
func (ex *agentLoopRunTurnToolsExecute) skipUnstartedCall(tc providers.ToolCall, message, recordText, reason string) agentLoopRunTurnToolsExecuteFlow {
	rt := ex.rx.rr.rq.ri.rf.rt
	if rt.ts.hardAbortRequested() {
		return ex.abortToolDispatch("tool_loop")
	}
	var deniedAsk *DeniedAskResult
	if reason == stopSkipReason {
		deniedAsk = ex.settleApprovedCall(tc)
	} else {
		deniedAsk = ex.settleWaitingRecord(tc, recordText, reason, false)
	}
	if err := ex.admitAndCheckpoint(toolResultAdmission{
		Tool: tc.Name, ToolCallID: tc.ID, Content: message, IsError: true, ParallelN: len(ex.rx.rr.normalizedToolCalls),
	}); err != nil {
		return ex.contextWindowExit(err)
	}
	rt.al.emitEvent(EventKindToolExecSkipped, rt.ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{Tool: ex.toolName, Reason: reason, DeniedAsk: deniedAsk})
	return agentLoopRunTurnToolsExecuteContinue
}

// settleApprovedCall closes the waiting record of a call that Stop prevented
// from starting, without adding a separate started-call receipt.
func (ex *agentLoopRunTurnToolsExecute) settleApprovedCall(tc providers.ToolCall) *DeniedAskResult {
	return ex.settleWaitingRecord(tc, stopSkipRecordText, stopSkipReason, true)
}

// settleWaitingRecord writes a refusal into the record a call left while it
// waited for approval, with the same fields as a call that was not approved
// (settleAskToolCallTranscript). A save that fails is shown to the person and
// leaves that one record as it was: a second record with the same id is never
// added.
func (ex *agentLoopRunTurnToolsExecute) settleWaitingRecord(tc providers.ToolCall, text, reason string, permanent bool) *DeniedAskResult {
	rt := ex.rx.rr.rq.ri.rf.rt
	callID := session.ToolCallID(tc.ID)
	if _, waited := rt.ts.askPendingToolCalls.Load(callID); !waited {
		return nil
	}
	if err := rt.ts.appendToolCallTranscript(session.ToolCall{
		ID: callID, Tool: ex.toolName, Status: toolCallStatusDenied,
		Parameters: cloneEventArguments(ex.recordArgs),
		Result: map[string]any{
			"error": true, "text": text, "reason": reason, "permanent": permanent,
		},
	}); err != nil {
		rt.al.reportSessionSaveFailure(rt.ts, &messageNotSavedError{role: "tool", cause: err})
	}
	return ex.deniedAskResult(tc, text)
}
