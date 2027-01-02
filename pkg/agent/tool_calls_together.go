package agent

import (
	"context"
	"errors"
	"time"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/vaultprops"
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
	access toolReplyAccess
}

func (rx *agentLoopRunTurnTools) executeToolCalls() agentLoopRunTurnToolsFlow {
	calls := rx.rr.normalizedToolCalls
	batch := toolReply{rx: rx, calls: calls}
	if len(calls) > 1 && validToolReplyIDs(calls) && !rx.rr.rq.ri.rf.rt.al.forceSerialToolCalls() {
		batch.slots = make([]toolReplySlot, len(calls))
	}
	defer batch.cancelPending()
	flow := batch.execute()
	batch.cancelPending()
	rt := rx.rr.rq.ri.rf.rt
	if rt.ts.hardAbortRequested() {
		if flow == agentLoopRunTurnToolsReturn && rt.ts.settleCancelledTool() == nil {
			return flow
		}
		return (&agentLoopRunTurnToolsExecute{rx: rx}).abortToolDispatch("tool_loop").toolRoundFlow()
	}
	if flow == agentLoopRunTurnToolsReturn {
		if err := rt.ts.closeUnresolvedToolEnds(); err != nil {
			frame := &agentLoopRunTurnToolsExecute{rx: rx}
			if rt.ts.hardAbortRequested() || rx.ret1 == nil {
				return frame.startedWriteFailure(err).toolRoundFlow()
			}
			rt.al.showToolEndSaveFailure(rt.ts, &messageNotSavedError{role: "tool", cause: err}, true)
		}
	}
	return flow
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
	rt := b.rx.rr.rq.ri.rf.rt
	for i, call := range b.calls {
		if i > 0 && rt.turnCtx.Err() == nil && !rt.ts.cancelFired.Load() && rt.al.toolSteeringWaiting(rt.ts.sessionKey) {
			if flow := b.drain(i); flow != agentLoopRunTurnToolsExecuteNext {
				return flow.toolRoundFlow()
			}
			if rt.al.toolSteeringWaiting(rt.ts.sessionKey) {
				frame := &agentLoopRunTurnToolsExecute{rx: b.rx}
				if flow := frame.finishCall(i - 1); flow != agentLoopRunTurnToolsExecuteNext {
					return flow.toolRoundFlow()
				}
			}
		}
		together := b.slots != nil && b.mayOverlap(i, call)
		if !together {
			if flow := b.drain(i); flow != agentLoopRunTurnToolsExecuteNext {
				return flow.toolRoundFlow()
			}
			b.firstPending = i + 1
		}
		frame := &agentLoopRunTurnToolsExecute{rx: b.rx, replyIndex: i, setGoalSucceededThisRound: b.goalSucceeded}
		if together {
			frame.cancelUnsettledBodies = b.cancelPending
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
			flow = b.finishInline(i, frame, frame.guardAndDispatch(call))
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

// mayOverlap is only the early admission check. The final implementation and
// its authorized targets decide whether it actually gets a worker.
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
	tool, _ := ts.agent.Tools.Get(name)
	if !canOverlapToolCall(tool, name, call.Arguments) || rt.al.resolveToolPolicyAtExec(ts, name, rq.filterTimePolicyMap) != "allow" {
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

func isTogetherBody(tool tools.Tool) bool {
	switch t := tool.(type) {
	case *tools.WebFetchTool, *tools.WebSearchTool,
		*tools.WriteFileTool, *tools.EditFileTool, *tools.AppendFileTool,
		*tools.ReadFileTool, *tools.LibraryReadTool, *tools.GrepTool, *tools.ListDirTool, *tools.LibraryListTool,
		*tools.CreateImageTool, *knowledge.ReadTool, *knowledge.EditTool,
		*tools.FindSkillsTool, *tools.GoalGetTool, *tools.PlanGetTool, *tools.TaskGetTool,
		*tools.InspectSessionTool, *tools.AgentListTool, *tools.ListJobsTool, *tools.ListMountsTool, *tools.TaskListTool,
		*tools.ListEmailAttachmentsTool, *tools.ReadEmailAttachmentTool, *tools.ReadInboxTool, *tools.SearchEmailTool,
		*tools.RecallMemoryTool, *tools.RememberTool,
		*knowledge.DescribeTool, *knowledge.ListTool, *vaultprops.FindTool,
		*systools.AgentGetTool, *systools.ConfigGetTool, *systools.UsageQueryTool, *systools.DoctorRunTool,
		*systools.ChannelListTool, *systools.MCPListTool, *systools.ProviderListTool,
		*systools.WorkspaceGetTool, *systools.WorkspaceListTool:
		return true
	case *tools.MCPTool:
		return t.ReadOnlyHint()
	default:
		return false
	}
}

func canOverlapToolCall(tool tools.Tool, name string, args map[string]any) bool {
	if !isTogetherBody(tool) {
		return false
	}
	// Connected tool names are dynamic and have no built-in table entry. The
	// concrete wrapper's read-only hint is a scheduling decision, not policy.
	if _, connected := tool.(*tools.MCPTool); connected {
		return true
	}
	return tools.ToolExecutionOrderFor(name, args) != tools.ToolOrdered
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
	// Recheck the selected implementation: an ineligible replacement installed
	// between admission and preparation must run alone.
	var access toolReplyAccess
	independent := false
	if refusal == nil && frame.settleEarlierCalls != nil && canOverlapToolCall(body.Tool(), frame.toolName, frame.toolArgs) {
		access, independent = b.independentAccess(i, frame.toolName, body)
	}
	if !independent {
		cancel()
		if flow := frame.waitForEarlierCalls(); flow != agentLoopRunTurnToolsExecuteNext {
			return flow
		}
		b.firstPending = i + 1
		flow := frame.dispatchPreparedInline(execCtx, call, time.Now())
		return b.finishInline(i, frame, flow)
	}
	if _, picture := body.Tool().(*tools.CreateImageTool); picture {
		body.DeferPictureFinish()
		frame.pictureBody = body
	}
	if flow := frame.startToolDispatch(ctx, call, at); flow != agentLoopRunTurnToolsExecuteNext {
		cancel()
		return flow
	}
	// The admitted frame will be settled by the drain; it must not drain itself.
	frame.settleEarlierCalls = nil
	body.LogStarted()
	result := make(chan tools.ToolBodyResult, 1)
	b.slots[i] = toolReplySlot{frame: frame, body: body, result: result, cancel: cancel, access: access}
	go invokeReplyToolBody(ctx, frame.started.enter, body, result, i, b.rx.rr.rq.ri.rf.rt.al.onToolReplyBodyReady)
	return agentLoopRunTurnToolsExecuteNext
}

// The worker is given only its prepared call and its private result buffer. A
// Stop that wins the entry fence needs no wait on the worker.
func invokeReplyToolBody(ctx context.Context, enter func(context.Context) bool, body *tools.PreparedToolExecution, result chan<- tools.ToolBodyResult, position int, bodyReady func(int)) {
	defer close(result)
	if enter(ctx) {
		result <- body.Invoke(nil)
		if bodyReady != nil {
			bodyReady(position)
		}
	}
}

func (b *toolReply) drain(end int) agentLoopRunTurnToolsExecuteFlow {
	if b.slots == nil {
		return agentLoopRunTurnToolsExecuteNext
	}
	var last, parked *agentLoopRunTurnToolsExecute
	var lastIndex int
	for b.firstPending < end {
		i := b.firstPending
		slot := &b.slots[i]
		if slot.frame == nil {
			b.firstPending++
			continue
		}
		frame := slot.frame
		flow := b.settleSlot(i, end, slot)
		if slot.cancel != nil {
			slot.cancel()
		}
		*slot = toolReplySlot{}
		b.firstPending++
		switch flow {
		case agentLoopRunTurnToolsExecuteNext, agentLoopRunTurnToolsExecuteContinue:
			// Continue is local to this slot (for example a headless self-
			// refusal). The later started calls are still owed their ends.
			last, lastIndex = frame, i
			if parked == nil && frame.toolResult != nil && frame.toolResult.ParksTurn {
				parked = frame
			}
		default:
			return flow
		}
	}
	if parked != nil {
		return parked.finishCall(lastIndex)
	}
	if last != nil {
		return last.finishCall(lastIndex)
	}
	return agentLoopRunTurnToolsExecuteNext
}

func (b *toolReply) settleSlot(i, end int, slot *toolReplySlot) agentLoopRunTurnToolsExecuteFlow {
	rt := b.rx.rr.rq.ri.rf.rt
	var result tools.ToolBodyResult
	var entered bool
	select {
	case result, entered = <-slot.result:
	case <-rt.turnCtx.Done():
		select {
		case result, entered = <-slot.result:
		default:
		}
	}
	if rt.ts.hardAbortRequested() {
		return slot.frame.abortToolDispatch("tool_result")
	}
	// Use the same settlement if both the result and the context were ready.
	if ctxErr := rt.turnCtx.Err(); ctxErr != nil {
		return b.settleContextDone(i, end, result, entered, ctxErr)
	}
	if !entered {
		return slot.frame.settleUnentered(b.calls[i])
	}
	return b.settleFinishedSlot(i, slot.frame, slot.body.Finish(result), result.Duration())
}

func (b *toolReply) settleFinishedSlot(i int, frame *agentLoopRunTurnToolsExecute, result *tools.ToolResult, duration time.Duration) agentLoopRunTurnToolsExecuteFlow {
	frame.toolResult = result
	frame.toolDuration = duration
	// A prepared result carries the body's own duration, so it is an explicit
	// measurement; the cancellation paths settle elsewhere and never mark it.
	frame.durationMeasured = frame.measuredToolReturn(frame.rx.ctx)
	if flow := frame.finishToolDispatch(b.calls[i]); flow != agentLoopRunTurnToolsExecuteNext {
		return flow
	}
	return b.settle(i, frame)
}

func (b *toolReply) settleContextDone(first, end int, result tools.ToolBodyResult, entered bool, ctxErr error) agentLoopRunTurnToolsExecuteFlow {
	const cancelledText = "Cancelled: this turn ran out of time or was cancelled while this tool call was running."
	rt := b.rx.rr.rq.ri.rf.rt
	firstFrame := b.slots[first].frame
	var pictures []func()
	defer func() { finishPicturesPrivately(pictures) }()
	for i := first; i < end; i++ {
		slot := &b.slots[i]
		frame := slot.frame
		if frame == nil {
			continue // An empty slot in the admitted prefix has already been answered.
		}
		if rt.ts.hardAbortRequested() {
			return frame.abortToolDispatch("tool_result")
		}
		if i != first {
			select {
			case result, entered = <-slot.result:
			default:
				entered = false
			}
		}
		var finished *tools.ToolResult
		if entered {
			finished = slot.body.Finish(result)
		}
		var flow agentLoopRunTurnToolsExecuteFlow
		if finished != nil && !errors.Is(finished.Err, context.Canceled) && !errors.Is(finished.Err, context.DeadlineExceeded) {
			flow = b.settleFinishedSlot(i, frame, finished, result.Duration())
			slot.cancel()
		} else {
			// Close this start before a later slot can publish its end.
			slot.cancel()
			if started := frame.started; started != nil {
				if started.picture != nil {
					if finish := started.picture.TakePictureCleanup(); finish != nil {
						pictures = append(pictures, finish)
					}
				}
				call := started.terminalRecord("cancelled", cancelledText)
				flow = frame.settleStartedDecision(b.calls[i], call, cancelledText)
			}
		}
		if flow != agentLoopRunTurnToolsExecuteNext && flow != agentLoopRunTurnToolsExecuteContinue {
			return flow
		}
		*slot = toolReplySlot{}
	}
	return firstFrame.skipToolsAfterContextDone(end, ctxErr)
}

func (b *toolReply) finishInline(i int, frame *agentLoopRunTurnToolsExecute, flow agentLoopRunTurnToolsExecuteFlow) agentLoopRunTurnToolsExecuteFlow {
	if flow == agentLoopRunTurnToolsExecuteNext {
		flow = b.settle(i, frame)
	}
	if flow == agentLoopRunTurnToolsExecuteNext || (flow == agentLoopRunTurnToolsExecuteContinue && frame.started != nil) {
		return frame.finishCall(i)
	}
	return flow
}

func (b *toolReply) settle(i int, frame *agentLoopRunTurnToolsExecute) agentLoopRunTurnToolsExecuteFlow {
	b.goalSucceeded = b.goalSucceeded || frame.setGoalSucceededThisRound
	return frame.saveToolOutcome(b.calls[i])
}

func (b *toolReply) cancelPending() {
	for i := b.firstPending; i < len(b.slots); i++ {
		if cancel := b.slots[i].cancel; cancel != nil {
			cancel()
		}
	}
}
