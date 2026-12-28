package agent

import (
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// settleUnknownWindow gives a turn whose model has no known context window one
// more chance before the ADR-066 D3 gate refuses it (#2366). The first use of a
// local model starts the size query in the background, so the first message
// would be refused while the answer is on its way. When a query for the turn's
// model is running, the turn waits for it to end and resolves the window once
// more. It waits at most as long as that query may take
// (liveLimitsRequestTimeout) and holds no lock meanwhile. With no query running,
// for example after a failed one, nothing waits.
//
// A window that is known now goes onto a copy of the agent that only this turn
// uses; the shared agent stays as it is. The pre-turn check in
// selectTurnProvider then trims a long history against the new budget. The next
// turn finds the window in the cache.
//
// stop is true when the turn was stopped during the wait.
func (rp *agentLoopRunTurnPrepare) settleUnknownWindow() (flow agentLoopRunTurnConductorFlow, stop bool) {
	rt := rp.rc.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	cfg := rp.rc.rx.rr.rq.ri.cfg
	if _, exempt, unknown := ts.agent.windowSnapshot(); !unknown || exempt || cfg == nil {
		return 0, false
	}
	// Copied before the wait, so a change of the shared agent's model meanwhile
	// can't pair this window with another model.
	sized := ts.agent.snapshotForExternalDispatch()
	provider, model := primaryWindowPair(sized.Candidates, cfg.Agents.Defaults.DefaultModel.Provider, sized.Model)

	window := ResolveWindow(cfg, provider, model, sized.ID)
	if window.Unknown {
		if ended := runningWindowQuery(cfg, provider, model); ended != nil {
			logger.InfoCF("agent", "Context window unknown; waiting for the running size query",
				map[string]any{"agent_id": sized.ID, "provider": provider, "model": model})
			select {
			case <-ended:
			case <-rt.turnCtx.Done():
			case <-ts.cancelWake():
			}
			if flow, stopped := rp.endStoppedWait(); stopped {
				return flow, true
			}
		}
		// Also without a wait: the query may have ended since the line above.
		window = ResolveWindow(cfg, provider, model, sized.ID)
	}
	if window.Unknown {
		return 0, false
	}

	sized.mu.Lock()
	sized.applyWindowResolutionLocked(window)
	sized.MaxTokens = clampMaxTokensForWindow(window.Window, sized.configuredMaxTokensLocked(), sized.Model)
	sized.mu.Unlock()
	ts.setAgent(sized)
	return 0, false
}

// endStoppedWait ends a turn that was stopped while it waited. A user Stop
// keeps the message and takes the loop's own stop exit (endTurnAtStop), without
// passing the budget checks, which have no window to compare with. Every other
// cancel aborts the turn. It is never reported as an unknown window.
func (rp *agentLoopRunTurnPrepare) endStoppedWait() (flow agentLoopRunTurnConductorFlow, stopped bool) {
	rt := rp.rc.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	aborted := rt.turnCtx.Err() != nil || ts.hardAbortRequested()
	if !aborted && !ts.cancelRequestedBeforeRetry() {
		return 0, false
	}
	if !aborted && ts.stopRequested.Load() {
		if flow, failed := rp.saveTurnInput(); failed {
			return flow, true
		}
		rp.queueInitialSteering()
		return agentLoopRunTurnConductorNext, true
	}
	rp.rc.rx.rr.rq.ri.turnStatus = TurnEndStatusAborted
	rp.rc.ret0, rp.rc.ret1 = rt.al.abortTurn(ts, "context_window", hardInterruptAbortReason)
	return agentLoopRunTurnConductorReturn, true
}

// queueInitialSteering hands the steering messages the turn started with to the
// loop.
func (rp *agentLoopRunTurnPrepare) queueInitialSteering() {
	ri := rp.rc.rx.rr.rq.ri
	opts := ri.rf.rt.ts.opts
	ri.pendingMessages = append([]providers.Message(nil), opts.InitialSteeringMessages...)
	ri.pendingSteeringReceipts = append([]string(nil), opts.InitialSteeringCorrelationIDs...)
}
