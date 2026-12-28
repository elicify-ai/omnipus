package agent

import (
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// stopSkipMessage is the result of a call that had not started when Stop was
// accepted.
const stopSkipMessage = "Skipped: the turn was stopped before this tool call could start."

// refuseAfterStop settles a call that has not started when Stop was accepted
// (#2310 FR-36: waiting calls of the turn do not start). The call gets a
// skipped result, like the calls the loop skips after an interrupt, so every
// call of the assistant message keeps its paired result. It holds for every
// tool. A step of browser_steps is not a waiting call: its call has started.
func (ex *agentLoopRunTurnToolsExecute) refuseAfterStop(tc providers.ToolCall) (agentLoopRunTurnToolsExecuteFlow, bool) {
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	if ex.step != nil || !ts.cancelFired.Load() {
		return agentLoopRunTurnToolsExecuteNext, false
	}
	logger.InfoCF("agent", "Tool call not started: Stop was accepted",
		map[string]any{"agent_id": ts.agent.ID, "tool": ex.toolName, "tool_call_id": tc.ID})
	if err := ex.admitAndCheckpoint(toolResultAdmission{
		Tool: tc.Name, ToolCallID: tc.ID, Content: stopSkipMessage, IsError: true, ParallelN: len(ex.rx.rr.normalizedToolCalls),
	}); err != nil {
		return ex.contextWindowExit(err), true
	}
	ex.rx.rr.rq.ri.rf.rt.al.emitEvent(
		EventKindToolExecSkipped,
		ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{Tool: ex.toolName, Reason: "stop accepted"},
	)
	return agentLoopRunTurnToolsExecuteContinue, true
}
