// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"sync"
)

// A redirect waits for the chat's stopped turn to end before it starts its
// new turn (stop_redirect_root.go::continueOrdinaryAfterStop). A Stop that
// arrives during that wait would otherwise go unseen: the record is already
// stopped, so the Stop changes nothing durable, and the instruction would run
// anyway. #2043 case 6 (Chief Architect brief): a Stop before the new turn
// starts drops the instruction, and the chat is told.
//
// The waits are held in memory only: a pending redirect does not survive a
// restart. They are keyed by loop and session so loops never share entries;
// an entry is removed when its wait ends, whatever the outcome.

// pendingRedirect is one redirect waiting to start its new turn.
type pendingRedirect struct {
	mu       sync.Mutex
	stopped  bool // a later Stop dropped it
	consumed bool // it started its new turn, or its wait ended otherwise
}

type pendingRedirectKey struct {
	loop      *AgentLoop
	sessionID string
}

var (
	pendingRedirectsMu sync.Mutex
	pendingRedirects   = map[pendingRedirectKey]map[*pendingRedirect]struct{}{}
)

// registerPendingRedirect records a redirect of sessionID that waits to start.
// It is called after the redirect's own Stop, so that Stop never drops it.
func (al *AgentLoop) registerPendingRedirect(sessionID string) *pendingRedirect {
	p := &pendingRedirect{}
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

// releasePendingRedirect removes p once its wait has ended.
func (al *AgentLoop) releasePendingRedirect(sessionID string, p *pendingRedirect) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.consumed = true
	p.mu.Unlock()
	key := pendingRedirectKey{loop: al, sessionID: sessionID}
	pendingRedirectsMu.Lock()
	defer pendingRedirectsMu.Unlock()
	if set := pendingRedirects[key]; set != nil {
		delete(set, p)
		if len(set) == 0 {
			delete(pendingRedirects, key)
		}
	}
}

// stopPendingRedirects drops every redirect of sessionID still waiting to
// start its new turn. Called by a Stop that is not itself a redirect's.
func (al *AgentLoop) stopPendingRedirects(sessionID string) {
	key := pendingRedirectKey{loop: al, sessionID: sessionID}
	pendingRedirectsMu.Lock()
	set := pendingRedirects[key]
	waiting := make([]*pendingRedirect, 0, len(set))
	for p := range set {
		waiting = append(waiting, p)
	}
	pendingRedirectsMu.Unlock()
	for _, p := range waiting {
		p.mu.Lock()
		if !p.consumed {
			p.stopped = true
		}
		p.mu.Unlock()
	}
}

// wasStopped reports whether a later Stop dropped p. A nil p (a caller that
// registered no wait) is never stopped.
func (p *pendingRedirect) wasStopped() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

// claim decides, once, whether p may start its new turn: false when a later
// Stop already dropped it. After a successful claim no Stop drops it any more
// (that Stop then reaches the new turn itself).
func (p *pendingRedirect) claim() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return false
	}
	p.consumed = true
	return true
}
