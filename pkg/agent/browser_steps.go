// browser_steps.go: the engine's half of browser_steps, and the answer to a
// browser tool that wants to use another tool inside its own call.

package agent

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// stepCall marks a call that is a step of browser_steps. It goes through the same
// stages as a call of its own: hooks, permission, Auto-approve, rate limit,
// dispatch, audit. Left out is only what the whole call has once: the card and
// its transcript record, the result in the conversation, and the question to a
// person.
type stepCall struct {
	// ctx is the turn's context with the time limit of the whole run.
	ctx context.Context
	// refusal is set when a stage refused the step.
	refusal *tools.ToolResult
}

func (s *stepCall) refuse(text string, isError bool) {
	s.refusal = &tools.ToolResult{ForLLM: text, IsError: isError}
}

// withOtherTools lets a browser tool ask for the permission of another tool and
// whether a person pressed Stop, and browser_steps run its steps.
func (ex *agentLoopRunTurnToolsExecute) withOtherTools(ctx context.Context, tc providers.ToolCall) context.Context {
	tool, ok := ex.rx.rr.rq.ri.rf.rt.ts.agent.Tools.Get(ex.toolName)
	if !ok || tool.Category() != tools.CategoryBrowser {
		return ctx
	}
	ctx = browser.WithToolPermission(ctx, ex.permissionInside)
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	ctx = browser.WithStopRequested(ctx, func() bool {
		ending, _ := ts.gracefulInterruptRequested()
		return ending || ts.cancelFired.Load()
	})
	if ex.toolName == browser.StepsToolName {
		r := &stepRunner{whole: ex, tc: tc}
		ctx = browser.WithStepRunner(ctx, stepFuncs{check: r.CheckStep, run: r.RunStep, personWrote: r.PersonWrote})
	}
	return ctx
}

// permissionInside answers for a tool that would work inside this call. Nobody is
// asked: what a single call would ask a person about needs approval.
func (ex *agentLoopRunTurnToolsExecute) permissionInside(tool string, args map[string]any) browser.ToolPermission {
	rq := ex.rx.rr.rq
	rt := rq.ri.rf.rt
	switch rt.al.resolveToolPolicyAtExec(rt.ts, tool, rq.filterTimePolicyMap) {
	case "allow":
		return browser.ToolPermitted
	case "ask":
		call := ex.callInside(tool, args)
		if call.autoApproveFor().Run ||
			rt.al.checkStandingGrant(rt.ts.transcriptSessionID, rt.ts.agentID, tool, call.recordArgs) {
			return browser.ToolPermitted
		}
		return browser.ToolNeedsApproval
	}
	return browser.ToolForbidden
}

func (ex *agentLoopRunTurnToolsExecute) callInside(tool string, args map[string]any) *agentLoopRunTurnToolsExecute {
	call := &agentLoopRunTurnToolsExecute{rx: ex.rx, toolName: tool, toolArgs: cloneStringAnyMap(args)}
	call.recordArgs = call.toolArgs
	return call
}

// stepFuncs exists so that the context carries only what a step needs, not the
// whole turn.
type stepFuncs struct {
	check       func(tool string, args map[string]any) (browser.ToolPermission, string)
	run         func(limit context.Context, tool string, args map[string]any) browser.StepResult
	personWrote func() bool
}

func (f stepFuncs) CheckStep(tool string, args map[string]any) (browser.ToolPermission, string) {
	return f.check(tool, args)
}

func (f stepFuncs) RunStep(limit context.Context, tool string, args map[string]any) browser.StepResult {
	return f.run(limit, tool, args)
}

func (f stepFuncs) PersonWrote() bool { return f.personWrote() }

// stepRunner runs the steps of one browser_steps call.
type stepRunner struct {
	whole *agentLoopRunTurnToolsExecute
	tc    providers.ToolCall
}

func (r *stepRunner) CheckStep(tool string, args map[string]any) (browser.ToolPermission, string) {
	rq := r.whole.rx.rr.rq
	rt := rq.ri.rf.rt
	if refusal, notOffered := rt.al.toolNotOfferedRefusal(
		rt.ts, rq.offeredTools, tool, tool, rq.filterTimePolicyMap, rq.goalForce, rt.ts.manifestCompressed(rq.ri.cfg),
	); notOffered {
		return browser.ToolForbidden, refusal
	}
	permission := r.whole.permissionInside(tool, args)
	if permission == browser.ToolPermitted {
		if refusal := rt.ts.agent.Tools.CheckArguments(tool, args); refusal != nil {
			return permission, refusal.ContentForLLM()
		}
	}
	return permission, ""
}

func (r *stepRunner) RunStep(limit context.Context, tool string, args map[string]any) browser.StepResult {
	// The context of a step lives as long as the turn, like that of a single call:
	// it ends early only when the time of the run is up.
	rt := r.whole.rx.rr.rq.ri.rf.rt
	ctx, cancel := context.WithCancelCause(browser.StepContext(rt.turnCtx, limit))
	stop := context.AfterFunc(limit, func() { cancel(context.Cause(limit)) })
	defer stop()

	ex := r.whole.callInside(tool, args)
	ex.step = &stepCall{ctx: ctx}
	if refusal := ex.recordArgsAfterHook(); refusal != nil {
		return refusedStep(refusal)
	}
	tc := r.tc
	tc.Name = tool
	for _, stage := range []func(providers.ToolCall) agentLoopRunTurnToolsExecuteFlow{
		ex.refusePlaintextToolCall,
		ex.applyQuarantineAndHooks,
		ex.refuseChangedStep,
		ex.applyApprovalHook,
		ex.enforceExecutionPolicy,
		ex.resolveAskPolicy,
		ex.prepareDispatch,
		ex.guardAndDispatch,
	} {
		// The hard cut comes seconds after a Stop. Until then the turn runs on.
		if rt.ts.cancelFired.Load() {
			// Only mark a Stop when it prevented the next stage, not when
			// the run's context was already done.
			byStop := rt.ts.stopRequested.Load() && limit.Err() == nil
			ex.releaseAsyncCallback()
			return browser.StepResult{Stopped: true, StoppedByTurn: byStop}
		}
		switch stage(tc) {
		case agentLoopRunTurnToolsExecuteReturn:
			ex.releaseAsyncCallback()
			r.whole.turnEndedInStep = true
			return browser.StepResult{TurnOver: true}
		case agentLoopRunTurnToolsExecuteContinue:
			ex.releaseAsyncCallback()
			return refusedStep(ex.step.refusal)
		}
	}
	ex.releaseAsyncCallback()
	ex.noteCallLoop()
	return browser.StepResult{
		Result: ex.toolResult,
		Text:   ex.stepText,
		Held:   ex.toolResult.Deferred != nil && !ex.toolResult.IsError,
	}
}

// PersonWrote looks into the queue that the engine empties after every call of its
// own, and leaves it as it is: the message gets in when the run has ended.
func (r *stepRunner) PersonWrote() bool {
	rt := r.whole.rx.rr.rq.ri.rf.rt
	return rt.al.steering != nil && rt.al.steering.personWaiting(rt.ts.sessionKey)
}

// personWaiting reports whether scope holds a message that a person wrote. It
// tells people apart as takeHumanItemsScope does; an agent in a shared chat, a
// filled-in secret card and an input that was read before are not one.
func (sq *steeringQueue) personWaiting(scope string) bool {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	return slices.ContainsFunc(sq.queues[normalizeSteeringScope(scope)], func(item steeringQueueItem) bool {
		return item.steerControlID == "" && item.wake == nil && !item.resumeOnly &&
			item.secretRequestID == "" && item.origin.peerAgentID == ""
	})
}

// refusedStep is a step that a stage before the tool refused. The one refusal
// that is no error is the one for a person who drives.
func refusedStep(refusal *tools.ToolResult) browser.StepResult {
	return browser.StepResult{
		Result: refusal,
		Text:   func(limit int) string { return cutStepText(refusal.ContentForLLM(), limit) },
		Held:   !refusal.IsError,
	}
}

// refuseChangedStep stops a step that a hook turned into a tool that can't be one.
func (ex *agentLoopRunTurnToolsExecute) refuseChangedStep(providers.ToolCall) agentLoopRunTurnToolsExecuteFlow {
	if tool, ok := ex.rx.rr.rq.ri.rf.rt.ts.agent.Tools.Get(ex.toolName); ok &&
		tool.Category() == tools.CategoryBrowser && !browser.CanBeStep(ex.toolName) {
		ex.step.refuse(ex.toolName+" can't be a step. Call it on its own.", true)
		return agentLoopRunTurnToolsExecuteContinue
	}
	return agentLoopRunTurnToolsExecuteNext
}

// refuseStepApproval ends a step that a person would have to approve. The refusal
// is not remembered for the turn: on its own the tool may ask.
func (ex *agentLoopRunTurnToolsExecute) refuseStepApproval() agentLoopRunTurnToolsExecuteFlow {
	rt := ex.rx.rr.rq.ri.rf.rt
	const reason = "step_needs_approval"
	rt.al.emitPolicyDenyAudit(rt.ts, ex.toolName, "ask", reason)
	rt.al.emitEvent(
		EventKindToolExecSkipped,
		rt.ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{Tool: ex.toolName, Reason: fmt.Sprintf("permission_denied (%s)", reason)},
	)
	ex.step.refuse(ex.toolName+" needs a person's approval. Call it on its own.", true)
	return agentLoopRunTurnToolsExecuteContinue
}

// stepText is the step's result as the agent reads it. Secrets are masked before
// the cut, so none is cut in half and missed; the guard for page text comes last,
// so its closing mark stays.
func (ex *agentLoopRunTurnToolsExecute) stepText(limit int) string {
	text := programs.MaskTokens(ex.toolResult.ContentForLLM())
	if cfg := ex.rx.rr.rq.ri.rf.rt.al.GetConfig(); cfg != nil {
		text = cfg.FilterSensitiveData(text)
	}
	ex.contentForLLM = cutStepText(text, limit)
	ex.sanitizeUntrustedToolResult()
	return ex.contentForLLM
}

func cutStepText(text string, limit int) string {
	runes := []rune(text)
	if limit <= 0 || len(runes) <= limit {
		return text
	}
	whole := len(runes)
	if runes = []rune(browser.ShortenNewPage(text)); len(runes) <= limit {
		return string(runes)
	}
	return fmt.Sprintf("%s\n(cut: the first %d of %d characters)", string(runes[:limit]), limit, whole)
}

// callContext is what a call's tool runs under.
func (ex *agentLoopRunTurnToolsExecute) callContext() context.Context {
	if ex.step != nil {
		return ex.step.ctx
	}
	return ex.rx.rr.rq.ri.rf.rt.turnCtx
}

// startCall records that the tool starts, and reports false if the turn was
// stopped before. The record of a step is that of the whole call.
func (ex *agentLoopRunTurnToolsExecute) startCall(tc providers.ToolCall, at time.Time) (started, stopped bool) {
	rt := ex.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	if ex.step != nil {
		return !ts.hardAbortRequested() && !ts.abandoned.Load(), false
	}
	// The first reply call is fenced by Stop, not by new input. A zero
	// index alone is not enough: a standalone frame also defaults to zero.
	calls := ex.rx.rr.normalizedToolCalls
	firstReplyCall := ex.replyIndex == 0 && len(calls) > 0 && calls[0].ID == tc.ID
	testseam.BeforeToolStart(tc.ID)
	var o *startedToolOutcome
	var allowedByStop bool
	if !rt.al.admitBeforeToolSteering(ts.sessionKey, firstReplyCall, func() {
		allowedByStop = ts.admitUnlessStopped(func() { o = ex.reserveStartedTool(tc, at, firstReplyCall) })
	}) {
		ex.startDeferredForSteering = true
		return false, false
	}
	if !allowedByStop {
		return false, true
	}
	if o == nil {
		return false, false
	}
	// Publish the live start outside the admission lock. A cut can show
	// cancellation now, but must join the running write before settling it.
	ex.announceStart(tc)
	close(o.startShown)
	o.writeStartedReceipt()
	testseam.AfterToolStart(tc.ID)
	// A hard cut can win while the start is shown or saved. The call then ends
	// as cancelled, so its tool must not run.
	if ts.hardAbortRequested() || ts.abandoned.Load() {
		return false, false
	}
	ex.sendToolFeedback(tc)
	// Sending the tool line can wait for seconds, so the cut is checked again.
	return !ts.hardAbortRequested() && !ts.abandoned.Load(), false
}

// settleRefusedCall writes a refusal into the call's transcript record. A step has
// none: its refusal stands in the list of the whole call.
func (ex *agentLoopRunTurnToolsExecute) settleRefusedCall(tc providers.ToolCall, reason string) {
	if ex.step != nil {
		return
	}
	settleAskToolCallTranscript(ex.rx.rr.rq.ri.rf.rt.ts, session.ToolCallID(tc.ID), ex.toolName, ex.recordArgs, reason)
}
