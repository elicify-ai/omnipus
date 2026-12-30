// closed_tabs.go: tabs that are gone, in the browser or for this program.

package browser

import (
	"context"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// closedCheckTimeout bounds the question whether a tab still exists. The browser
// itself answers it, not the page, so a busy page doesn't delay it.
const closedCheckTimeout = 2 * time.Second

// closedInChrome asks the browser whether the tab of tabCtx still exists. Only the
// browser's word that it knows no such tab counts as closed. After any other error the
// call itself reports what is wrong.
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
	check, cancel := context.WithTimeout(ctx, closedCheckTimeout)
	defer cancel()
	_, err := cdp.Call(check, c.Browser, target.GetTargetInfo, target.GetTargetInfoParams{TargetID: c.Target.TargetID})
	return isNoSuchTarget(err)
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
