package agent

import (
	"errors"
	"fmt"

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

	// A query nobody answered, or answered with "model not found", is asked
	// again by this message (FR-12), once: when the message's model switch
	// already did so for this pair, the outcome on record is this message's
	// own and stays.
	if asked := rp.switchAsked; asked == nil || asked[0] != provider || asked[1] != model {
		retryUnansweredWindowQuery(cfg, provider, model)
	}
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

// noteSwitchAsked records that the model switch of this message resolved the
// window of switched's model, and so was free to ask a failed question for it
// again (handleModelSwitch). switched is the turn's own copy after a switch
// that succeeded. The pair is read the way settleUnknownWindow reads it.
func (rp *agentLoopRunTurnPrepare) noteSwitchAsked(switched *AgentInstance) {
	// The turn's own config copy is read later (assembleInitialContext).
	cfg := rp.rc.rx.rr.rq.ri.rf.rt.al.GetConfig()
	if cfg == nil {
		return
	}
	switched.mu.RLock()
	candidates, agentModel := switched.Candidates, switched.Model
	switched.mu.RUnlock()
	provider, model := primaryWindowPair(candidates, cfg.Agents.Defaults.DefaultModel.Provider, agentModel)
	rp.switchAsked = &[2]string{provider, model}
}

// ErrWindowProviderUnreachable refuses a turn whose model has no known context
// window because nobody answered the question for it: the provider can't be
// reached, and setting a context length is not the advice to give (FR-12).
var ErrWindowProviderUnreachable = errors.New("the provider did not answer the context window question; turn refused")

// ErrWindowModelMissing refuses a turn whose model the provider says it does
// not have, when the question for the context window was answered so (FR-7).
var ErrWindowModelMissing = errors.New("the provider does not have the model asked for its context window; turn refused")

// unknownWindowError is the refusal of a turn whose window is still unknown,
// by the way the last question for it ended. Without such a record it is
// ErrContextWindowUnknown, as before.
func (rp *agentLoopRunTurnPrepare) unknownWindowError() error {
	ts := rp.rc.rx.rr.rq.ri.rf.rt.ts
	cfg := rp.rc.rx.rr.rq.ri.cfg
	ts.agent.mu.RLock()
	candidates, agentModel := ts.agent.Candidates, ts.agent.Model
	ts.agent.mu.RUnlock()
	cause := ErrContextWindowUnknown
	if cfg != nil {
		provider, model := primaryWindowPair(candidates, cfg.Agents.Defaults.DefaultModel.Provider, agentModel)
		if windowConnectionUnusable(cfg, provider, model) {
			// Nothing was asked: the refusal is the chat's own for a pair
			// without a usable connection.
			return &providers.ModelRouteUnavailableError{
				Provider: provider, Model: model,
				Cause: fmt.Errorf("no usable configured client for provider %q and model %q", provider, model),
			}
		}
		switch lastWindowFailure(cfg, provider, model) {
		case LiveWindowNoAnswer:
			cause = ErrWindowProviderUnreachable
		case LiveWindowModelMissing:
			cause = ErrWindowModelMissing
		}
	}
	return fmt.Errorf("%w: agent_id=%s model=%s", cause, ts.agent.ID, agentModel)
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
