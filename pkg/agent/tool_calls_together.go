package agent

import (
	"context"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// toolReply owns admission and settlement for one model answer. A slot is
// indexed by the answer position, never by arrival time or tool name.
type toolReply struct {
	rx            *agentLoopRunTurnTools
	calls         []providers.ToolCall
	slots         []toolReplySlot
	firstPending  int
	goalSucceeded bool
}

type toolReplySlot struct {
	frame  *agentLoopRunTurnToolsExecute
	body   *tools.PreparedToolExecution
	result <-chan tools.ToolBodyResult
	cancel context.CancelFunc
}

func (rx *agentLoopRunTurnTools) executeToolCalls() agentLoopRunTurnToolsFlow {
	calls := rx.rr.normalizedToolCalls
	batch := toolReply{rx: rx, calls: calls}
	if len(calls) > 1 && validToolReplyIDs(calls) && !rx.rr.rq.ri.rf.rt.al.forceSerialToolCalls() {
		batch.slots = make([]toolReplySlot, len(calls))
		defer batch.cancelPending()
	}
	return batch.execute()
}

func validToolReplyIDs(calls []providers.ToolCall) bool {
	seen := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		if _, repeated := seen[call.ID]; repeated || call.ID == "" {
			return false
		}
		seen[call.ID] = struct{}{}
	}
	return true
}

func (b *toolReply) execute() agentLoopRunTurnToolsFlow {
	for i, call := range b.calls {
		together := b.slots != nil && b.mayOverlap(i, call)
		if !together {
			if flow := b.drain(i); flow != agentLoopRunTurnToolsExecuteNext {
				return flow.toolRoundFlow()
			}
			b.firstPending = i + 1
		}
		frame := &agentLoopRunTurnToolsExecute{rx: b.rx, setGoalSucceededThisRound: b.goalSucceeded}
		if together {
			frame.settleEarlierCalls = func() agentLoopRunTurnToolsExecuteFlow {
				together = false
				return b.drain(i)
			}
		}
		if flow := frame.admitToolCall(i, call); flow != agentLoopRunTurnToolsExecuteNext {
			switch flow {
			case agentLoopRunTurnToolsExecuteContinue:
				continue
			default:
				return flow.toolRoundFlow()
			}
		}
		var flow agentLoopRunTurnToolsExecuteFlow
		if together {
			flow = b.launch(i, call, frame)
		} else {
			b.firstPending = i + 1
			flow = frame.guardAndDispatch(call)
			if flow == agentLoopRunTurnToolsExecuteNext {
				flow = b.settle(i, frame)
				if flow == agentLoopRunTurnToolsExecuteNext {
					flow = frame.finishCall(i)
				}
			}
		}
		if flow == agentLoopRunTurnToolsExecuteReturn || flow == agentLoopRunTurnToolsExecuteBreak {
			return flow.toolRoundFlow()
		}
	}
	return b.drain(len(b.calls)).toolRoundFlow()
}

func (flow agentLoopRunTurnToolsExecuteFlow) toolRoundFlow() agentLoopRunTurnToolsFlow {
	if flow == agentLoopRunTurnToolsExecuteReturn {
		return agentLoopRunTurnToolsReturn
	}
	return agentLoopRunTurnToolsNext
}

func (ex *agentLoopRunTurnToolsExecute) admitToolCall(i int, call providers.ToolCall) agentLoopRunTurnToolsExecuteFlow {
	if flow := ex.validateCall(i, call); flow != agentLoopRunTurnToolsExecuteNext {
		return flow
	}
	for _, stage := range [...]func(providers.ToolCall) agentLoopRunTurnToolsExecuteFlow{
		ex.applyQuarantineAndHooks,
		ex.applyApprovalHook,
		ex.enforceExecutionPolicy,
		ex.resolveAskPolicy,
		ex.prepareDispatch,
	} {
		if flow := stage(call); flow != agentLoopRunTurnToolsExecuteNext {
			return flow
		}
	}
	return agentLoopRunTurnToolsExecuteNext
}

func waitForAdmissionHook[H any](ex *agentLoopRunTurnToolsExecute, registrations []HookRegistration) agentLoopRunTurnToolsExecuteFlow {
	for _, reg := range registrations {
		if _, ok := reg.Hook.(H); ok {
			return ex.waitForEarlierCalls()
		}
	}
	return agentLoopRunTurnToolsExecuteNext
}

// waitForEarlierCalls is called before an admission decision that publishes
// a refusal or needs a person, even when it first looked eligible to overlap.
func (ex *agentLoopRunTurnToolsExecute) waitForEarlierCalls() agentLoopRunTurnToolsExecuteFlow {
	if ex.settleEarlierCalls == nil {
		return agentLoopRunTurnToolsExecuteNext
	}
	drain := ex.settleEarlierCalls
	ex.settleEarlierCalls = nil
	return drain()
}

// mayOverlap identifies the synchronous web lookups that need no tool-specific
// split. Keyed targets and the other eligible bodies are wired separately.
func (b *toolReply) mayOverlap(i int, call providers.ToolCall) bool {
	rq := b.rx.rr.rq
	rt := rq.ri.rf.rt
	ts := rt.ts
	if rt.turnCtx.Err() != nil || ts.cancelFired.Load() || verifierBudgetForTurn(ts.turnID) != nil {
		return false
	}
	if rt.al.hooks != nil {
		for _, reg := range rt.al.hooks.snapshotHooks() {
			switch reg.Hook.(type) {
			case ToolInterceptor, ToolApprover:
				return false
			}
		}
	}
	name := ts.agent.Tools.UnsanitizeToolName(call.Name)
	if tools.ToolExecutionOrderFor(name, call.Arguments) != tools.ToolTogether {
		return false
	}
	tool, _ := ts.agent.Tools.Get(name)
	if !isSynchronousWebLookup(tool) || rt.al.resolveToolPolicyAtExec(ts, name, rq.filterTimePolicyMap) != "allow" {
		return false
	}
	if i < len(b.rx.rr.argumentRefusals) && b.rx.rr.argumentRefusals[i] != nil {
		return false
	}
	if _, refused := rt.al.toolNotOfferedRefusal(ts, rq.offeredTools, call.Name, name, rq.filterTimePolicyMap, rq.goalForce, ts.manifestCompressed(rq.ri.cfg)); refused {
		return false
	}
	if _, _, quarantined := ts.quarantinedDenialFor(name); quarantined {
		return false
	}
	sig := toolCallSignature(name, call.Arguments)
	if _, tripped := ts.toolCircuitBreakerTripped(sig); tripped {
		return false
	}
	for j := b.firstPending; j < i; j++ {
		if slot := &b.slots[j]; slot.frame != nil && sig == slot.frame.toolCBSig {
			return false
		}
	}
	return true
}

func isSynchronousWebLookup(tool tools.Tool) bool {
	switch tool.(type) {
	case *tools.WebFetchTool, *tools.WebSearchTool:
		return true
	default:
		return false
	}
}

func (b *toolReply) launch(i int, call providers.ToolCall, frame *agentLoopRunTurnToolsExecute) agentLoopRunTurnToolsExecuteFlow {
	at := time.Now()
	execCtx, flow := frame.prepareToolDispatch(call)
	if flow != agentLoopRunTurnToolsExecuteNext {
		return flow
	}
	ctx, cancel := context.WithCancel(execCtx)
	ts := b.rx.rr.rq.ri.rf.rt.ts
	var body *tools.PreparedToolExecution
	refusal := frame.preApprovalRefusal
	if refusal == nil {
		body, refusal = ts.agent.Tools.PrepareExecution(ctx, frame.toolName, frame.toolArgs, ts.channel, ts.chatID)
	}
	// Use the selected implementation, not just the advertised name. A
	// replacement installed between admission and preparation runs alone.
	if refusal != nil || frame.settleEarlierCalls == nil || !isSynchronousWebLookup(body.Tool()) {
		cancel()
		if flow := frame.waitForEarlierCalls(); flow != agentLoopRunTurnToolsExecuteNext {
			return flow
		}
		b.firstPending = i + 1
		flow := frame.dispatchPreparedInline(execCtx, call, time.Now())
		if flow != agentLoopRunTurnToolsExecuteNext {
			return flow
		}
		if flow := b.settle(i, frame); flow != agentLoopRunTurnToolsExecuteNext {
			return flow
		}
		return frame.finishCall(i)
	}
	if flow := frame.startToolDispatch(ctx, call, at); flow != agentLoopRunTurnToolsExecuteNext {
		cancel()
		return flow
	}
	// The admitted frame will be settled by the drain; it must not drain itself.
	frame.settleEarlierCalls = nil
	body.LogStarted()
	result := make(chan tools.ToolBodyResult, 1)
	b.slots[i] = toolReplySlot{frame: frame, body: body, result: result, cancel: cancel}
	go invokeReplyToolBody(ctx, ts.admitUnlessStopped, body, result)
	return agentLoopRunTurnToolsExecuteNext
}

// The worker is given only its prepared call and its private result buffer. A
// Stop that wins the entry fence needs no wait on the worker.
func invokeReplyToolBody(ctx context.Context, admit func(func()) bool, body *tools.PreparedToolExecution, result chan<- tools.ToolBodyResult) {
	defer close(result)
	if ctx.Err() == nil && admit(func() {}) {
		result <- body.Invoke(nil)
	}
}

func (b *toolReply) drain(end int) agentLoopRunTurnToolsExecuteFlow {
	var last *agentLoopRunTurnToolsExecute
	var lastIndex int
	for b.firstPending < end {
		i := b.firstPending
		b.firstPending++
		slot := &b.slots[i]
		if slot.frame == nil {
			continue
		}
		frame := slot.frame
		rt := b.rx.rr.rq.ri.rf.rt
		var result tools.ToolBodyResult
		var entered bool
		select {
		case result, entered = <-slot.result:
		case <-rt.turnCtx.Done():
		}
		if rt.ts.hardAbortRequested() {
			// finishToolDispatch takes the already-requested hard-abort exit.
			return frame.finishToolDispatch(b.calls[i])
		}
		if entered {
			frame.toolResult = slot.body.Finish(result)
		} else {
			err := rt.turnCtx.Err()
			if err == nil {
				err = context.Canceled
			}
			frame.toolResult = tools.ErrorResult(err.Error()).WithError(err)
		}
		slot.cancel()
		*slot = toolReplySlot{}
		frame.toolDuration = result.Duration()
		flow := frame.finishToolDispatch(b.calls[i])
		if flow == agentLoopRunTurnToolsExecuteNext {
			flow = b.settle(i, frame)
		}
		if flow != agentLoopRunTurnToolsExecuteNext && flow != agentLoopRunTurnToolsExecuteContinue {
			return flow
		}
		last, lastIndex = frame, i
	}
	if last != nil {
		return last.finishCall(lastIndex)
	}
	return agentLoopRunTurnToolsExecuteNext
}

// settle is the common, ordered tool-result saver. Neither a worker nor the
// next model request can publish or checkpoint a result before this returns.
func (b *toolReply) settle(i int, frame *agentLoopRunTurnToolsExecute) agentLoopRunTurnToolsExecuteFlow {
	b.goalSucceeded = b.goalSucceeded || frame.setGoalSucceededThisRound
	frame.deliverToolOutput()
	if err := frame.recordToolResult(b.calls[i]); err != nil {
		return frame.contextWindowExit(err)
	}
	return frame.saveToolOutcome()
}

func (b *toolReply) cancelPending() {
	for i := b.firstPending; i < len(b.slots); i++ {
		if cancel := b.slots[i].cancel; cancel != nil {
			cancel()
		}
	}
}
