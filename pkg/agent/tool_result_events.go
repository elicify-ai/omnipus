package agent

import (
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// emitAdmittedToolResult runs only after the per-result checkpoint succeeds.
func (ex *agentLoopRunTurnToolsExecute) emitAdmittedToolResult() {
	endSID := u9ToolExecSessionIDs(ex.rx.rr.rq.ri.rf.rt.ts)
	startedAt, description := ex.startedToolDisplayMetadata()
	// chat-links D-seam: the open request rides the payload only on success.
	var openTarget *tools.LibraryOpenTarget
	if !ex.toolResult.IsError {
		openTarget = ex.toolResult.OpenInLibrary
	}
	var displayText string
	if ex.toolName == tools.ToolNameWebServe {
		displayText, _ = ex.tcRecord.Result["display_text"].(string)
	}
	ex.rx.rr.rq.ri.rf.rt.al.emitEvent(
		EventKindToolExecEnd,
		ex.rx.rr.rq.ri.rf.rt.ts.eventMeta("runTurn", "turn.tool.end"),
		ToolExecEndPayload{
			ToolCallID: session.ToolCallID(ex.toolCallID),
			ChatID:     ex.rx.rr.rq.ri.rf.rt.ts.chatID,
			// ADR-057 FR-011/FR-012 (W4/W5d, U9): see the matching
			// ToolExecStartPayload construction above — identical
			// contract on the result frame.
			SessionID:           endSID,
			Tool:                ex.toolName,
			Duration:            ex.toolDuration,
			StartedAt:           startedAt,
			ActivityDescription: description,
			ForLLMLen:           len(ex.contentForLLM),
			ForUserLen:          len(ex.toolResult.ForUser),
			IsError:             ex.toolResult.IsError,
			Cancelled:           ex.tcRecord.Status == "cancelled",
			Async:               ex.toolResult.Async,
			Result:              ex.contentForLLM,
			DisplayText:         displayText,
			ParentSpawnCallID:   session.ToolCallID(ex.rx.rr.rq.ri.rf.rt.ts.parentSpawnCallID),
			AgentID:             ex.rx.rr.rq.ri.rf.rt.ts.resolveActiveAgentID(), // Bug 1: runtime-current agent
			OpenInLibrary:       openTarget,
		},
	)
}

// previewCardText is separate from the model's admitted result. Keep the
// same masked text in the live frame and the saved tool card.
func (ex *agentLoopRunTurnToolsExecute) previewCardText() string {
	if ex.toolName != tools.ToolNameWebServe || !ex.toolResult.IsError || ex.toolResult.ForUser == "" {
		return ""
	}
	display := programs.MaskTokens(ex.toolResult.ForUser)
	if cfg := ex.rx.rr.rq.ri.rf.rt.al.GetConfig(); cfg != nil {
		display = cfg.FilterSensitiveData(display)
	}
	return display
}
