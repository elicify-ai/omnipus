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
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	logger.InfoCF("agent", "Tool call not started: Stop was accepted",
		map[string]any{"agent_id": ts.agent.ID, "tool": ex.toolName, "tool_call_id": tc.ID})
	ex.settleApprovedCall(tc)
	if err := ex.admitAndCheckpoint(toolResultAdmission{
		Tool: tc.Name, ToolCallID: tc.ID, Content: stopSkipMessage, IsError: true, ParallelN: len(ex.rx.rr.normalizedToolCalls),
	}); err != nil {
		return ex.contextWindowExit(err)
	}
	ex.rx.rr.rq.ri.rf.rt.al.emitEvent(
		EventKindToolExecSkipped,
		ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{Tool: ex.toolName, Reason: stopSkipReason},
	)
	return agentLoopRunTurnToolsExecuteContinue
}

// settleApprovedCall settles the record a call left while it waited for
// approval. The approval came, but Stop was accepted before the call started,
// so nothing else settles that record and a reload would show the call as
// running. The record says that the call did not run. A call that never waited
// has no record and gets none.
func (ex *agentLoopRunTurnToolsExecute) settleApprovedCall(tc providers.ToolCall) {
	rt := ex.rx.rr.rq.ri.rf.rt
	callID := session.ToolCallID(tc.ID)
	if _, waited := rt.ts.askPendingToolCalls.Load(callID); !waited {
		return
	}
	if err := rt.ts.appendToolCallTranscript(session.ToolCall{
		ID: callID, Tool: ex.toolName, Status: toolCallStatusDenied,
		Parameters: cloneEventArguments(ex.recordArgs),
		// The same fields as a call that was not approved
		// (settleAskToolCallTranscript).
		Result: map[string]any{
			"error": true, "text": stopSkipRecordText, "reason": stopSkipReason, "permanent": true,
		},
	}); err != nil {
		rt.al.reportSessionSaveFailure(rt.ts, &messageNotSavedError{role: "tool", cause: err})
	}
}
