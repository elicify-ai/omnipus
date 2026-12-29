package browser

import (
	"context"
	"fmt"
	"time"
)

const liveTabCommandTimeout = 5 * time.Second

type liveTabCommandGate struct {
	gate     chan struct{}
	users    int
	lifetime context.Context
	stop     context.CancelCauseFunc
	retired  bool // guarded by BrowserManager.mu; rejected users drain normally.
}

// acquireLiveTabCommand serializes a tab set's target operations, including
// their callbacks. It is separate from the live input gate: callbacks can acquire
// that gate to publish a new target. Never wait while holding BrowserManager.mu.
func (m *BrowserManager) acquireLiveTabCommand(ctx context.Context, sessionID string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.tabCommands == nil {
		m.tabCommands = make(map[string]*liveTabCommandGate)
	}
	gate := m.tabCommands[sessionID]
	if gate == nil {
		gate = &liveTabCommandGate{gate: make(chan struct{}, 1)}
		m.tabCommands[sessionID] = gate
	}
	gate.users++
	m.mu.Unlock()
	drop := func() {
		m.mu.Lock()
		gate.users--
		if gate.users == 0 {
			delete(m.tabCommands, sessionID)
		}
		m.mu.Unlock()
	}
	select {
	case gate.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate.gate
			drop()
			return nil, err
		}
		m.mu.Lock()
		retired := gate.retired
		m.mu.Unlock()
		if retired {
			<-gate.gate
			drop()
			return nil, errBrowserSessionChanged
		}
		return func() { <-gate.gate; drop() }, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}

// liveTabSessionLocked never starts or recreates a browsing context. These APIs
// are for an already-attached viewer; legacy OpenTab retains lazy startup.
func (m *BrowserManager) liveTabSessionLocked(ctx context.Context, sessionID string) (*sessionEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	se := m.sessions[sessionID]
	if !m.started || se == nil || len(se.tabs) == 0 || se.browserCtx == nil || se.browserCtx.Err() != nil {
		return nil, fmt.Errorf("browser: no active session for attached tab set %q", sessionID)
	}
	return se, nil
}

// liveTabFocus applies the remaining command lifetime to existing targets;
// canceling these child contexts never cancels a healthy target's lifetime.
func (m *BrowserManager) liveTabFocus(ctx context.Context, sessionID string, current, previous context.Context) error {
	var foregroundErr error
	focus := func(target context.Context, activate bool) {
		if target == nil {
			return
		}
		child, cancel := context.WithCancel(target)
		stop := context.AfterFunc(ctx, cancel)
		if ctx.Err() == nil {
			if activate {
				foregroundErr = m.runTabFocusCDP(child, foregroundTabActions()...)
			} else {
				m.releaseTabFocusInChrome(child, sessionID)
			}
		}
		stop()
		cancel()
	}
	focus(current, true)
	focus(previous, false)
	if err := ctx.Err(); err != nil {
		return err
	}
	return foregroundErr
}

// createLiveTab ties only creation to the caller. After successful creation the
// disposable parent scope belongs to the tab and outlives the command deadline.
func (m *BrowserManager) createLiveTab(ctx, parent context.Context) (*tabEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, cancel)
	tab, err := m.createTab(scope, "")
	stop()
	if callerErr := ctx.Err(); callerErr != nil {
		err = callerErr
	}
	if err != nil {
		if tab != nil {
			tab.cancel()
		}
		cancel()
		return nil, err
	}
	originalCancel := tab.cancel
	tab.cancel = func() { originalCancel(); cancel() }
	return tab, nil
}

// SwitchTabContext changes an existing attached tab set, honoring caller
// cancellation before mutation and during foreground CDP work. Once committed,
// the captured model snapshot is broadcast even if its foreground call expires.
// A person calls it, so it counts as something they did in that tab. So do
// OpenTabContext, and CloseTabContext when another tab comes to the front.
func (m *BrowserManager) SwitchTabContext(caller context.Context, sessionID, tabID string) (Tab, error) {
	ctx, cancel := context.WithTimeout(caller, liveTabCommandTimeout)
	defer cancel()
	release, err := m.acquireLiveTabCommand(ctx, sessionID)
	if err != nil {
		return Tab{}, err
	}
	defer release()
	m.mu.Lock()
	index := 0
	se, err := m.liveTabSessionLocked(ctx, sessionID)
	if err == nil {
		se, index, err = m.lookupTabIDLocked(sessionID, tabID)
	}
	if err != nil {
		m.mu.Unlock()
		return Tab{}, err
	}
	moved := se.activeIdx != index
	var previous context.Context
	if moved && se.activeIdx >= 0 && se.activeIdx < len(se.tabs) {
		previous = se.tabs[se.activeIdx].ctx
	}
	m.personShows(sessionID, se.tabs[index].ctx)
	se.activeIdx = index
	m.touchTabLocked(se.tabs[index])
	tabs := snapshotTabsLocked(se)
	current := se.tabs[index].ctx
	m.mu.Unlock()
	err = m.liveTabFocus(ctx, sessionID, current, previous)
	m.notifyTabsChanged(sessionID, tabs, index)
	if !moved {
		m.recaptureForTabChange(sessionID)
	}
	return tabs[index], err
}

// OpenTabContext opens a target only within an existing attached tab set. A
// stale attachment fails rather than launching/recreating a different browser.
func (m *BrowserManager) OpenTabContext(caller context.Context, sessionID string) (Tab, error) {
	ctx, cancel := context.WithTimeout(caller, liveTabCommandTimeout)
	defer cancel()
	release, err := m.acquireLiveTabCommand(ctx, sessionID)
	if err != nil {
		return Tab{}, err
	}
	defer release()
	m.mu.Lock()
	expected, err := m.liveTabSessionLocked(ctx, sessionID)
	if err == nil && m.memoryRefusesTabOpenLocked() {
		err = errMemoryPressureTabOpen
	}
	if err != nil {
		m.mu.Unlock()
		return Tab{}, err
	}
	parent := expected.browserCtx
	m.mu.Unlock()
	tab, err := m.createLiveTab(ctx, parent)
	if err != nil {
		return Tab{}, err
	}
	m.mu.Lock()
	se, err := m.liveTabSessionLocked(ctx, sessionID)
	if err == nil && se != expected {
		err = fmt.Errorf("browser: attachment changed while opening tab")
	}
	if err == nil && m.memoryRefusesTabOpenLocked() {
		err = errMemoryPressureTabOpen
	}
	if err != nil {
		m.mu.Unlock()
		tab.cancel()
		return Tab{}, err
	}
	var previous context.Context
	if se.activeIdx >= 0 && se.activeIdx < len(se.tabs) {
		previous = se.tabs[se.activeIdx].ctx
	}
	m.personShows(sessionID, tab.ctx)
	se.tabs = append(se.tabs, tab)
	se.activeIdx = len(se.tabs) - 1
	m.installTargetListenerLocked(sessionID, se)
	m.syncDialogListenersLocked(sessionID, se)
	tabs := snapshotTabsLocked(se)
	index := se.activeIdx
	m.mu.Unlock()
	err = m.liveTabFocus(ctx, sessionID, tab.ctx, previous)
	m.notifyTabsChanged(sessionID, tabs, index)
	return tabs[index], err
}

// CloseTabContext preserves the final target until a replacement is ready to
// commit. A canceled creation never destroys that last usable target. Already
// committed closes are not replayed or rolled back after a foreground timeout.
func (m *BrowserManager) CloseTabContext(caller context.Context, sessionID, tabID string) ([]Tab, int, error) {
	ctx, cancel := context.WithTimeout(caller, liveTabCommandTimeout)
	defer cancel()
	release, err := m.acquireLiveTabCommand(ctx, sessionID)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	m.mu.Lock()
	index := 0
	se, err := m.liveTabSessionLocked(ctx, sessionID)
	if err == nil {
		se, index, err = m.lookupTabIDLocked(sessionID, tabID)
	}
	if err != nil {
		m.mu.Unlock()
		return nil, 0, err
	}
	closing := se.tabs[index]
	if len(se.tabs) == 1 {
		if m.memoryRefusesTabOpenLocked() {
			m.mu.Unlock()
			return nil, 0, errMemoryPressureTabOpen
		}
		m.mu.Unlock()
		tabs, active, _, closeErr := m.replaceTab(ctx, sessionID, se, closing, nil)
		if front, _, noTab := m.activeTargetSnapshot(sessionID); tabs != nil && noTab == nil {
			m.personShows(sessionID, front)
		}
		return tabs, active, closeErr
	}
	inFront := se.activeIdx == index
	se.tabs = append(se.tabs[:index], se.tabs[index+1:]...)
	switch {
	case se.activeIdx == index && index >= len(se.tabs):
		se.activeIdx = len(se.tabs) - 1
	case se.activeIdx > index:
		se.activeIdx--
	}
	m.installTargetListenerLocked(sessionID, se)
	m.syncDialogListenersLocked(sessionID, se)
	tabs := snapshotTabsLocked(se)
	active := se.activeIdx
	current := se.tabs[active].ctx
	if inFront {
		m.personShows(sessionID, current)
	}
	m.mu.Unlock()
	closing.cancel()
	err = m.liveTabFocus(ctx, sessionID, current, nil)
	m.notifyTabsChanged(sessionID, tabs, active)
	return tabs, active, err
}

// replaceTab closes closing, a tab of se. The tab that takes its place is
// opened first: when ctx ends before that, no tab appears later and the old one stays.
// tabs is nil unless the old tab was closed; an error after that is about bringing the
// new one to the front. The caller owns the tab-command gate and holds no lock.
//
// With still, the new tab is empty instead of on the start page, and the old one stays
// if still is false when it is about to be closed. It is called with m.mu held.
func (m *BrowserManager) replaceTab(
	ctx context.Context, sessionID string, se *sessionEntry, closing *tabEntry, still func() bool,
) (tabs []Tab, active int, replacement *tabEntry, err error) {
	parent := se.browserCtx
	if still != nil {
		parent = context.WithValue(parent, emptyTabKey{}, true)
	}
	replacement, err = m.createLiveTab(ctx, parent)
	if err != nil {
		return nil, 0, nil, err
	}
	m.mu.Lock()
	now, err := m.liveTabSessionLocked(ctx, sessionID)
	index := se.indexOf(closing)
	if err == nil && (now != se || index < 0 || still != nil && !still()) {
		err = fmt.Errorf("browser: tab set changed while preparing the replacement of a tab")
	}
	if err != nil {
		m.mu.Unlock()
		replacement.cancel()
		return nil, 0, nil, err
	}
	se.tabs[index] = replacement
	replacement.byChat, replacement.opener = closing.byChat, closing.opener
	replacement.chat, replacement.before = closing.chat, closing.before
	active = se.activeIdx
	front := se.tabs[active].ctx
	m.installTargetListenerLocked(sessionID, se)
	m.syncDialogListenersLocked(sessionID, se)
	tabs = snapshotTabsLocked(se)
	m.mu.Unlock()
	closing.cancel()
	err = m.liveTabFocus(ctx, sessionID, front, nil)
	m.notifyTabsChanged(sessionID, tabs, active)
	return tabs, active, replacement, err
}
