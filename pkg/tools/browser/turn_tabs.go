// turn_tabs.go: The tabs an agent opens for itself, for one turn, while a person drives the browser - open, find closed ones, close at the end of the turn, and keep the person's tab in front.

package browser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// ownTabCheckTimeout bounds the question whether a tab still exists. The browser's
// browser process answers it, not the page, so a busy page doesn't delay it.
const ownTabCheckTimeout = 2 * time.Second

// errOwnTabGone says that the tab a turn opened for itself no longer exists.
var errOwnTabGone = errors.New("your own tab is gone (it was closed, or the browser started again), " +
	"so nothing was done. Open a new one with browser_open_tab")

// opensOwnTabKey marks the one call that may create a turn's own tab set.
type opensOwnTabKey struct{}

// mayCreateTabSet reports whether sessionID's tab set may be created by the call
// behind ctx. Every set is created on first use, except a turn's own: that one
// only by browser_open_tab, so a call that meets a tab closed a moment ago says
// so instead of working in a fresh blank one.
func mayCreateTabSet(ctx context.Context, sessionID string) bool {
	return !isTurnTabSet(sessionID) || ctx.Value(opensOwnTabKey{}) != nil
}

// OpenTurnTab opens a tab in a turn's own set, creating the set if needed. It
// ends with ctx, so a turn that is stopped leaves no tab behind that was still
// opening. The person's tab is put back in front.
func (m *BrowserManager) OpenTurnTab(ctx context.Context, sessionID string) (Tab, error) {
	return m.openTab(context.WithValue(ctx, opensOwnTabKey{}, true), sessionID)
}

// ownTabsInUse reports whether the turn chose to work in its own tabs although
// nobody is driving any more (browser_switch_tab to one of them).
func (m *BrowserManager) ownTabsInUse(own TabOwner) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	se := m.sessions[sessionKey(m.key, own)]
	return se != nil && se.inUse
}

// useOwnTabs records that choice, or takes it back.
func (m *BrowserManager) useOwnTabs(own TabOwner, use bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if se := m.sessions[sessionKey(m.key, own)]; se != nil {
		se.inUse = use
	}
}

// dropClosedTabs forgets the tabs of sessionID that no longer exist in the browser
// (closed by hand, or lost with the browser). It returns the address of one of
// them, whether there was one, and how many tabs are left. It opens nothing.
func (m *BrowserManager) dropClosedTabs(ctx context.Context, sessionID string) (address string, dropped bool, left int) {
	m.mu.Lock()
	se := m.sessions[sessionID]
	if se == nil {
		m.mu.Unlock()
		return "", false, 0
	}
	tabs := slices.Clone(se.tabs)
	m.mu.Unlock()

	var closed []*tabEntry
	for _, tab := range tabs {
		if closedInChrome(ctx, tab.ctx) {
			closed = append(closed, tab)
		}
	}
	if len(closed) == 0 {
		return "", false, len(tabs)
	}
	browserGone := closedInChrome(ctx, se.browserCtx)

	m.mu.Lock()
	address = closed[0].url
	if m.sessions[sessionID] != se {
		m.mu.Unlock()
		return address, true, 0
	}
	active := se.active()
	se.tabs = slices.DeleteFunc(se.tabs, func(t *tabEntry) bool { return slices.Contains(closed, t) })
	se.activeIdx = min(se.activeIdx, max(len(se.tabs)-1, 0))
	if i := slices.Index(se.tabs, active); i >= 0 {
		se.activeIdx = i
	}
	left = len(se.tabs)
	var cancels []func()
	for _, tab := range closed {
		cancels = append(cancels, tab.cancel)
	}
	if left == 0 && browserGone {
		cancels = append(cancels, m.removeTabSetLocked(sessionID)...)
	} else {
		m.installTargetListenerLocked(sessionID, se)
		m.syncDialogListenersLocked(sessionID, se)
	}
	m.mu.Unlock()
	if err := cancelAll(ctx, cancels, map[string]any{"session_id": sessionID, "origin": "tab_closed_in_chrome"}); err != nil {
		logger.WarnCF("browser", "Clean-up after a tab that was closed in Chrome was cut short", map[string]any{"error": err.Error()})
	}
	return address, true, left
}

// closedInChrome asks the browser whether the tab of tabCtx still exists. No answer
// in time counts as "exists": the call itself then reports what is wrong.
func closedInChrome(ctx, tabCtx context.Context) bool {
	if tabCtx == nil {
		return false
	}
	if tabCtx.Err() != nil {
		return true
	}
	c := chromedp.FromContext(tabCtx)
	if c == nil || c.Browser == nil || c.Target == nil {
		return false
	}
	check, cancel := context.WithTimeout(ctx, ownTabCheckTimeout)
	defer cancel()
	_, err := cdp.Call(check, c.Browser, target.GetTargetInfo, target.GetTargetInfoParams{TargetID: c.Target.TargetID})
	return err != nil && check.Err() == nil
}

// noteTabOpened counts the tabs a turn really opened.
func (m *BrowserManager) noteTabOpened(turnID string) {
	if turnID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.turnTabsOpened == nil {
		m.turnTabsOpened = make(map[string]int)
	}
	m.turnTabsOpened[turnID]++
}

// TurnTabsOpened returns how many tabs the turn has really opened in this
// browser so far with browser_open_tab.
func (m *BrowserManager) TurnTabsOpened(turnID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.turnTabsOpened[turnID]
}

// CloseTurnTabs closes the extra tabs of one turn, also one that is still
// opening and the windows they opened. The person's tabs and their wheel stay
// as they are. Call it when the turn has ended and its context is cancelled;
// calling it again does nothing. An error says that a tab may still be closing
// because ctx ended first.
func (m *BrowserManager) CloseTurnTabs(ctx context.Context, turnID string) error {
	own, err := TabOwnerTurn(turnID)
	if err != nil {
		return nil //nolint:nilerr // no turn, so no tabs of its own
	}
	sid := sessionKey(m.key, own)
	m.mu.Lock()
	delete(m.turnTabsOpened, turnID)
	se, opening := m.sessions[sid], m.tabCommands[sid] != nil
	cancels := m.removeTabSetLocked(sid)
	m.mu.Unlock()
	if se == nil && !opening {
		return nil
	}
	if se != nil {
		cancels = append(cancels, m.windowsOpenedBy(ctx, se)...)
	}
	err = cancelAll(ctx, cancels, map[string]any{"session_id": sid, "origin": "turn_ended"})
	m.bringPersonTabToFront()
	return err
}

// windowsOpenedBy returns a close function for every window that the tabs of se
// opened and that is in no tab set, for example one that could not be adopted
// because the machine was short of memory.
func (m *BrowserManager) windowsOpenedBy(ctx context.Context, se *sessionEntry) []func() {
	c := chromedp.FromContext(se.browserCtx)
	if c == nil || c.Browser == nil {
		return nil
	}
	ask, cancel := context.WithTimeout(ctx, ownTabCheckTimeout)
	defer cancel()
	list, err := cdp.Call(ask, c.Browser, target.GetTargets, target.GetTargetsParams{})
	if err != nil {
		logger.WarnCF("browser", "Could not look for windows that an agent's extra tab opened; one may stay open",
			map[string]any{"error": err.Error()})
		return nil
	}
	ours := make(map[target.ID]bool)
	for _, tab := range se.tabs {
		ours[tab.targetID] = true
	}
	var closers []func()
	for found := true; found; {
		found = false
		for _, info := range list.TargetInfos {
			if info.Type != "page" || ours[info.TargetID] || !ours[info.OpenerID] {
				continue
			}
			ours[info.TargetID], found = true, true
			id := info.TargetID
			closers = append(closers, func() { closeTargetBestEffort(c.Browser, id, "the turn that opened it has ended") })
		}
	}
	return closers
}

// bringPersonTabToFront puts the active tab of the tab set a person drives or
// watches in front in the browser. The browser draws only the tab in front at full speed,
// and a window that an agent's own tab opens comes forward. Nothing else about
// the person's tab changes.
func (m *BrowserManager) bringPersonTabToFront() {
	sid := m.personTabSet()
	if sid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTabCommandTimeout)
	defer cancel()
	release, err := m.acquireLiveTabCommand(ctx, sid)
	if err == nil {
		defer release()
		m.mu.Lock()
		var tabCtx context.Context
		if tab := m.sessions[sid].active(); tab != nil {
			tabCtx = tab.ctx
		}
		m.mu.Unlock()
		err = m.runTabFocusCDP(tabCtx, foregroundTabActions()...)
	}
	if err != nil {
		logger.WarnCF("browser", "Could not put the person's tab back in front; their live picture may be slow",
			map[string]any{"session_id": sid, "error": err.Error()})
	}
}

// personTabSet names the tab set a person drives, else one a person watches, or
// "" when nobody does either.
func (m *BrowserManager) personTabSet() string {
	watched := make(map[string]bool)
	m.mu.Lock()
	now := m.now()
	for sid, se := range m.sessions {
		if !isTurnTabSet(sid) && len(se.tabs) > 0 {
			watched[sid] = m.liveViewersLocked(se, now) > 0
		}
	}
	m.mu.Unlock()
	best, bestRank := "", 0
	for sid, seen := range watched {
		rank := 0
		if seen {
			rank = 1
		}
		if m.Live().IsStoodDown(sid) {
			rank += 2
		}
		if rank > bestRank || rank == bestRank && rank > 0 && sid < best {
			best, bestRank = sid, rank
		}
	}
	return best
}

// removeTabSetLocked takes sessionID's tab set out of the manager and returns
// what closes it. An operation still running on it ends without effect. The
// caller holds m.mu and runs the result after releasing it.
func (m *BrowserManager) removeTabSetLocked(sessionID string) []func() {
	m.retireTabCommandsLocked(sessionID)
	se, ok := m.sessions[sessionID]
	if !ok {
		return nil
	}
	var cancels []func()
	for _, t := range se.tabs {
		cancels = append(cancels, t.cancel)
	}
	if se.browserCancel != nil {
		cancels = append(cancels, se.browserCancel)
	}
	delete(m.sessions, sessionID)
	return cancels
}

// cancelAll runs cancels side by side, each with its own time limit, and waits
// for all of them, but not longer than ctx.
func cancelAll(ctx context.Context, cancels []func(), fields map[string]any) error {
	var wg sync.WaitGroup
	for _, cancel := range cancels {
		wg.Go(func() { cancelBounded(cancel, fields) })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("browser: %d tab(s) may still be closing: %w", len(cancels), context.Cause(ctx))
	}
}

// ownTabAddress is the address of the active tab of sessionID as the page
// reports it now, or as last seen when the page does not answer.
func (m *BrowserManager) ownTabAddress(sessionID string) (string, error) {
	tabCtx, err := m.activeTabContext(sessionID)
	if err != nil {
		return "", fmt.Errorf("%w", errOwnTabGone)
	}
	if _, address := refreshTabMeta(tabCtx, ownTabCheckTimeout); address != "" {
		return address, nil
	}
	tab, err := m.activeTabSnapshot(sessionID)
	return tab.URL, err
}
