// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"sync"
)

// A redirect waits for the chat's stopped turn to end before it starts its
// new turn (stop_redirect_root.go::continueOrdinaryAfterStop). A Stop that
// arrives during that wait would otherwise go unseen: the record is already
// stopped, so the Stop changes nothing durable, and the instruction would run
// anyway. #2043 FR-036 (case 6): a Stop accepted after the redirect's own stop
// and before the new turn starts drops the instruction, and the chat is told.
//
// There is no moment in which a Stop can reach neither the waiting
// instruction nor its new turn:
//
//   - The redirect is registered before its own Stop is requested, so a later
//     Stop always finds it. Its own Stop never marks it, and neither does
//     another redirect's.
//   - A Stop marks a waiting redirect only once it was accepted (FR-036: "the
//     signal is the accepted Stop itself"); a Stop that fails leaves it alone.
//     While such a Stop is in flight, the redirect does not start its new
//     turn: it waits for that Stop's outcome.
//   - From the moment the redirect starts handing its instruction over (its
//     transcript write or capture, its routing, its admission) until the new
//     turn is admitted, a new Stop waits. Once the turn is admitted the Stop
//     proceeds and stops that turn like any other. If the hand-over ends
//     without a turn, the instruction is not run anyway.
//
// The waits are held in memory only: a pending redirect does not survive a
// restart. They are keyed by loop and session so loops never share entries;
// an entry leaves the registry when it finishes, whatever the outcome.

// stopRedirectWaitTestHook is a test-only synchronization seam fired just
// before p.cond.Wait() in the two waits of this file: with "stop" in
// holdPendingRedirects (a Stop waits out a hand-over in progress) and with
// "redirect" in pendingRedirect.beginHandoff (a redirect waits for a Stop in
// flight to report its outcome). It lets a test see that a waiter has reached
// its wait (#2043 FR-036), without timing. The pendingRedirect mutex is held
// when it is called, so the hook must only signal (for example a
// non-blocking channel send): it must never block and never take that lock.
// It receives the waiter kind only. Always nil in production; set only by
// tests in this package, which restore it with t.Cleanup.
var stopRedirectWaitTestHook func(waiter string)

// pendingRedirect is one redirect waiting to start its new turn.
type pendingRedirect struct {
	al        *AgentLoop
	sessionID string

	mu   sync.Mutex
	cond *sync.Cond
	// inFlight counts Stops that found this redirect waiting and have not yet
	// reported whether they were accepted.
	inFlight int
	// stopped: an accepted Stop dropped the instruction.
	stopped bool
	// handoff: the instruction is being handed to its new turn.
	handoff bool
	// handedOver: the new turn's goroutine now owns finishing this entry.
	handedOver bool
	// done: the new turn was admitted, or the redirect gave up. The entry is
	// out of the registry; no Stop waits for it or marks it any more.
	done bool
}

type pendingRedirectKey struct {
	loop      *AgentLoop
	sessionID string
}

var (
	pendingRedirectsMu sync.Mutex
	pendingRedirects   = map[pendingRedirectKey]map[*pendingRedirect]struct{}{}
)

// registerPendingRedirect records a redirect of sessionID that will wait to
// start. It is called before the redirect's own Stop, so that no later Stop
// can miss it; the redirect's own Stop never marks it (fromRedirect).
func (al *AgentLoop) registerPendingRedirect(sessionID string) *pendingRedirect {
	p := &pendingRedirect{al: al, sessionID: sessionID}
	p.cond = sync.NewCond(&p.mu)
	key := pendingRedirectKey{loop: al, sessionID: sessionID}
	pendingRedirectsMu.Lock()
	defer pendingRedirectsMu.Unlock()
	set := pendingRedirects[key]
	if set == nil {
		set = make(map[*pendingRedirect]struct{})
		pendingRedirects[key] = set
	}
	set[p] = struct{}{}
	return p
}

// finish ends p: its new turn was admitted, or the redirect gave up. Stops
// waiting on it continue, and it leaves the registry. Safe to call more than
// once and on a nil p.
func (p *pendingRedirect) finish() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return
	}
	p.done = true
	p.handoff = false
	p.cond.Broadcast()
	p.mu.Unlock()
	key := pendingRedirectKey{loop: p.al, sessionID: p.sessionID}
	pendingRedirectsMu.Lock()
	defer pendingRedirectsMu.Unlock()
	if set := pendingRedirects[key]; set != nil {
		delete(set, p)
		if len(set) == 0 {
			delete(pendingRedirects, key)
		}
	}
}

// finishUnlessHandedOver is the redirect goroutine's own end: it finishes p
// unless the new turn's goroutine took it over (that goroutine then finishes
// it at admission, or when it ends without one).
func (p *pendingRedirect) finishUnlessHandedOver() {
	if p == nil {
		return
	}
	p.mu.Lock()
	handedOver := p.handedOver
	p.mu.Unlock()
	if !handedOver {
		p.finish()
	}
}

// handOver records that the new turn's goroutine now owns finishing p. It is
// called just before that goroutine starts.
func (p *pendingRedirect) handOver() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.handedOver = true
	p.mu.Unlock()
}

// wasStopped reports whether an accepted Stop dropped p. A nil p (a caller
// that registered no wait) is never stopped.
func (p *pendingRedirect) wasStopped() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

// beginHandoff decides, once, whether p may start its new turn: false when an
// accepted Stop dropped it. It first waits for every Stop still in flight on
// p to report its outcome. After true, a new Stop waits until the new turn is
// admitted (or the hand-over ends without one) and then reaches that turn.
func (p *pendingRedirect) beginHandoff() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.inFlight > 0 && !p.done {
		if stopRedirectWaitTestHook != nil {
			stopRedirectWaitTestHook("redirect")
		}
		p.cond.Wait()
	}
	if p.stopped || p.done {
		return false
	}
	p.handoff = true
	return true
}

// pendingRedirectStops is one Stop's hold on the redirects that were waiting
// on its session when it started.
type pendingRedirectStops struct {
	held []*pendingRedirect
}

// holdPendingRedirects is called by a Stop that is not a redirect's own,
// before it is accepted. For every redirect of sessionID still waiting it
// waits out a hand-over in progress (so the Stop then reaches the admitted
// turn), and otherwise counts itself in flight on it. The Stop MUST call
// settle with its outcome on every path.
func (al *AgentLoop) holdPendingRedirects(sessionID string) *pendingRedirectStops {
	key := pendingRedirectKey{loop: al, sessionID: sessionID}
	pendingRedirectsMu.Lock()
	set := pendingRedirects[key]
	waiting := make([]*pendingRedirect, 0, len(set))
	for p := range set {
		waiting = append(waiting, p)
	}
	pendingRedirectsMu.Unlock()
	h := &pendingRedirectStops{}
	for _, p := range waiting {
		p.mu.Lock()
		for p.handoff && !p.done {
			if stopRedirectWaitTestHook != nil {
				stopRedirectWaitTestHook("stop")
			}
			p.cond.Wait()
		}
		if !p.done {
			p.inFlight++
			h.held = append(h.held, p)
		}
		p.mu.Unlock()
	}
	return h
}

// settle reports the Stop's outcome: an accepted Stop drops every redirect it
// held; a Stop that was not accepted leaves them waiting. It returns how many
// waiting instructions this Stop dropped (one already dropped by an earlier
// Stop is not counted again). Safe on nil, and a second call drops nothing.
func (h *pendingRedirectStops) settle(accepted bool) int {
	if h == nil {
		return 0
	}
	dropped := 0
	for _, p := range h.held {
		p.mu.Lock()
		p.inFlight--
		if accepted && !p.done && !p.stopped {
			p.stopped = true
			dropped++
		}
		p.cond.Broadcast()
		p.mu.Unlock()
	}
	h.held = nil
	return dropped
}

// pendingRedirectContextKey carries a redirect's hand-over into its new turn,
// so the turn's admission can finish it (runInboundTurnWithRevival).
type pendingRedirectContextKey struct{}

func withPendingRedirect(ctx context.Context, p *pendingRedirect) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, pendingRedirectContextKey{}, p)
}

// finishPendingRedirectAdmitted finishes the redirect hand-over the context
// carries, if any: its new turn was admitted, so a Stop from now on reaches
// that turn.
func finishPendingRedirectAdmitted(ctx context.Context) {
	if p, ok := ctx.Value(pendingRedirectContextKey{}).(*pendingRedirect); ok {
		p.finish()
	}
}
