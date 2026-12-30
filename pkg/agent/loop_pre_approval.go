// loop_pre_approval.go: checks and card facts before an ask-policy approval card

package agent

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// prepareApprovalRequest runs the tool's own pre-card step for one ask-policy
// call and returns the arguments the approval request shows.
//
// A tool implementing tools.ApprovalPreparer (Channels Q2-B:
// set_channel_outbound) runs every validity check, reads the card facts and
// returns its pin in one call; the facts are added to the request arguments
// only and the pin is kept for guardAndDispatch (tools.WithApprovalPin). Any
// other tool keeps the two older hooks: tools.PreApprovalChecker
// (channels-spec-r8 FD-11) and tools.ApprovalContextProvider (e.g.
// remove_secret's consumers, FR-077).
//
// refused reports a refusal before any card; it is then the call's final
// result (ex.preApprovalRefusal), recorded by guardAndDispatch, and the tool
// is not executed. ex.toolArgs is never changed.
func (ex *agentLoopRunTurnToolsExecute) prepareApprovalRequest(tc providers.ToolCall, requestArgs map[string]any) (map[string]any, bool) {
	if ex.preparedArgs != nil {
		return ex.preparedArgs, false // staged before its trust card (C-12 row 8)
	}
	rt := ex.rx.rr.rq.ri.rf.rt
	if rt.ts.agent == nil || rt.ts.agent.Tools == nil {
		return requestArgs, false
	}
	tool, ok := rt.ts.agent.Tools.Get(ex.toolName)
	if !ok {
		return requestArgs, false
	}
	if preparer, ok := tool.(tools.ApprovalPreparer); ok {
		// The preparer audits its own refusals; give it the call's
		// correlation (tool call and turn) the execution context carries.
		prepCtx := tools.WithToolCallID(rt.turnCtx, tc.ID)
		prepCtx = tools.WithTurnID(prepCtx, rt.ts.turnID)
		facts, pin, refusal := preparer.PrepareForApproval(prepCtx, ex.toolArgs)
		if refusal != nil {
			ex.preApprovalRefusal = refusal
			return requestArgs, true
		}
		ex.approvalPin = pin
		if ex.toolName == "install_skill" {
			// C-9/C-12: the install card names the staged skill.
			card, err := ex.installSkillCard(facts, ex.toctouPolicy == string(config.ToolPolicyAsk))
			if err != nil {
				logger.ErrorCF("agent", "install_skill: the staged skill could not be checked; the install is refused",
					map[string]any{"agent_id": rt.ts.agentID, "error": err.Error()})
				ex.discardApprovalPin()
				ex.preApprovalRefusal = tools.ErrorResult("The skill could not be checked, so it was not installed.")
				return requestArgs, true
			}
			ex.skillCard = card
		}
		return tools.WithApprovalFacts(requestArgs, facts), false
	}
	if refusal := tools.RefuseBeforeApproval(rt.turnCtx, tool, ex.toolArgs); refusal != nil {
		ex.preApprovalRefusal = refusal
		return requestArgs, true
	}
	return tools.WithApprovalContext(rt.turnCtx, tool, requestArgs), false
}

// executeOrPreRefused executes the call, or returns the tool's pre-approval
// refusal without executing it.
func (ex *agentLoopRunTurnToolsExecute) executeOrPreRefused(execCtx context.Context) *tools.ToolResult {
	if ex.preApprovalRefusal != nil {
		return ex.preApprovalRefusal
	}
	rt := ex.rx.rr.rq.ri.rf.rt
	if ex.toolName == "set_todos" {
		execCtx = tools.WithScratchpadTurnCanceled(execCtx, rt.ts.cancelFired.Load)
	}
	return rt.ts.agent.Tools.ExecuteWithContext(execCtx, ex.toolName, ex.toolArgs, rt.ts.channel, rt.ts.chatID, ex.asyncCallback)
}

// measuredToolReturn reports whether the original dispatch result provides a
// terminal execution endpoint for the admitted start. Check it before hooks
// can replace the result or change its meaning.
func (ex *agentLoopRunTurnToolsExecute) measuredToolReturn(execCtx context.Context) bool {
	result := ex.toolResult
	if ex.started == nil || ex.preApprovalRefusal != nil || !result.WasInvoked() {
		return false
	}
	if result.Async || result.AcknowledgementOnly || result.Deferred != nil || result.ParksTurn ||
		result.Interrupted || result.DisplayCancelled || ex.started.ts.cancelFired.Load() || execCtx.Err() != nil ||
		errors.Is(result.Err, context.Canceled) || errors.Is(result.Err, tools.ErrUnattendedAskRefused) {
		return false
	}
	var stopped *tools.DelegateAdmissionStoppedError
	return !errors.As(result.Err, &stopped)
}
