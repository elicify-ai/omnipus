package browser

// tab_set_opening.go — for a caller that is about to open a first tab, a tab set
// that is being opened counts like one that is there. Without this, the live view and the agent that start together on a cold
// browser each open a tab set of their own, and the person sees another page
// than the one the agent works in.

import (
	"context"
	"fmt"
	"time"
)

// openingTabSet marks a tab set whose first tab is on its way, from before Chrome
// starts until the tab is there or nobody is opening it any more. Guarded by
// BrowserManager.mu.
type openingTabSet struct {
	users int
	done  chan struct{} // closed when the mark goes away
	err   error         // set before done is closed when the browser itself went away
}

// markOpeningLocked marks sessionID as being opened until the returned function
// is called or its first tab is there. Several callers can hold the same mark.
// Caller must hold m.mu; the returned function takes it.
func (m *BrowserManager) markOpeningLocked(sessionID string) func() {
	mark := m.opening[sessionID]
	if mark == nil {
		if m.opening == nil {
			m.opening = make(map[string]*openingTabSet)
		}
		mark = &openingTabSet{done: make(chan struct{})}
		m.opening[sessionID] = mark
	}
	mark.users++
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		mark.users--
		if mark.users == 0 && m.opening[sessionID] == mark {
			m.endOpeningLocked(sessionID, nil)
		}
	}
}

// endOpeningLocked takes the mark away and wakes everybody who waits for it. A
// waiter gets err, or chooses again when it is nil. Caller must hold m.mu.
func (m *BrowserManager) endOpeningLocked(sessionID string, err error) {
	mark := m.opening[sessionID]
	if mark == nil {
		return
	}
	delete(m.opening, sessionID)
	mark.err = err
	close(mark.done)
}

// stopOpeningsLocked ends every opening because its Chrome is gone. Those who
// wait and those who open get err. The manager stays usable: the next call for the
// same set starts afresh. Caller must hold m.mu.
func (m *BrowserManager) stopOpeningsLocked(err error) {
	for id := range m.opening {
		m.endOpeningLocked(id, err)
		if gate := m.tabCommands[id]; gate != nil {
			gate.endLifetime(err)
		}
	}
}

// endLifetime cancels the operation that holds the gate now. The next one gets a
// lifetime of its own. Caller must hold BrowserManager.mu.
func (g *liveTabCommandGate) endLifetime(err error) {
	if g.stop != nil {
		g.stop(err)
		g.lifetime, g.stop = nil, nil
	}
}

// thereOrOpeningLocked reports whether owner's set has a tab or is getting its
// first one. Caller must hold m.mu.
func (m *BrowserManager) thereOrOpeningLocked(owner TabOwner) bool {
	return m.hasTabsLocked(owner) || m.opening[sessionKey(m.key, owner)] != nil
}

// claimTabSet picks a tab set with choose, which runs under m.mu, and marks it as
// being opened in the same step, so of two callers that start together only one
// opens a set. When the choice is a set that somebody else is opening, it waits
// for that tab and then chooses again: after a failed or stopped opening the
// caller gets own, the set it opens itself when nothing else is there.
//
// The wait is limited like the wait for a tab command, and by ctx. No lock is
// held during it. Call release when the caller no longer intends to open the set.
func (m *BrowserManager) claimTabSet(
	ctx context.Context, own TabOwner, choose func() TabOwner,
) (owner TabOwner, release func(), err error) {
	limit, cancel := context.WithTimeout(ctx, m.tabCommandLimit())
	defer cancel()
	for {
		m.mu.Lock()
		owner = choose()
		if m.hasTabsLocked(owner) {
			m.mu.Unlock()
			return owner, func() {}, nil
		}
		mark := m.opening[sessionKey(m.key, owner)]
		if owner == own || mark == nil {
			release = m.markOpeningLocked(sessionKey(m.key, owner))
			m.mu.Unlock()
			return owner, release, nil
		}
		m.mu.Unlock()
		select {
		case <-mark.done:
			if mark.err != nil {
				return TabOwner{}, nil, mark.err
			}
			if limit.Err() != nil {
				return TabOwner{}, nil, limit.Err()
			}
		case <-limit.Done():
			return TabOwner{}, nil, fmt.Errorf("browser: waiting for a tab that is being opened: %w", limit.Err())
		}
	}
}

// ClaimPanelTabSet is PanelTabSetID for a live view that is about to attach. It
// waits for a tab the chat's agent is just opening, and marks the operator's set
// as being opened when the view will open that one. Call release after the attach.
func (m *BrowserManager) ClaimPanelTabSet(
	ctx context.Context, chatSessionID string,
) (sessionID string, release func(), err error) {
	owner, release, err := m.claimTabSet(ctx, TabOwnerWorkspace(), func() TabOwner {
		return m.panelTabSetLocked(chatSessionID, m.thereOrOpeningLocked)
	})
	if err != nil {
		return "", nil, err
	}
	return sessionKey(m.key, owner), release, nil
}

// claimFocusedTabSet is focusedTabSet for a call that will open the first tab of
// its set if there is none.
func (m *BrowserManager) claimFocusedTabSet(ctx context.Context, home TabOwner) (TabOwner, func(), error) {
	return m.claimTabSet(ctx, home, func() TabOwner { return m.focusedTabSetLocked(home, m.thereOrOpeningLocked) })
}

// firstTabTools open the first tab of a tab set that has none. A tool that is
// missing here still marks the set when the opening starts, but not yet when it
// chooses the set.
var firstTabTools = map[string]bool{
	openTabToolName:         true,
	loginToolName:           true,
	"browser_click":         true,
	"browser_evaluate":      true,
	"browser_get_text":      true,
	"browser_hover":         true,
	"browser_navigate":      true,
	"browser_press_key":     true,
	"browser_screenshot":    true,
	"browser_select_option": true,
	"browser_snapshot":      true,
	"browser_type":          true,
	"browser_upload_file":   true,
	"browser_wait":          true,
}

// opensFirstTab reports whether this call opens a tab when its set has none.
func opensFirstTab(ctx context.Context, toolName string) bool {
	if !firstTabTools[toolName] {
		return false
	}
	call, ok := ctx.Value(currentCallKey{}).(*browserCall)
	if !ok {
		return true
	}
	// Two forms of these tools only look something up.
	return (toolName != "browser_wait" || call.args["state"] != waitDownload) &&
		(toolName != loginToolName || call.args["action"] != "list")
}

// tabCommandLimit is how long a caller waits for another tab operation.
func (m *BrowserManager) tabCommandLimit() time.Duration {
	if timeout := m.PageTimeout(); timeout > 0 {
		return timeout
	}
	return liveTabCommandTimeout
}
