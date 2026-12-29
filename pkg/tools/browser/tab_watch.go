package browser

// tab_watch.go — one place that says when a browser, a tab or an embedded page
// becomes ours, so that a feature can listen from the very start.

import (
	"context"
	"sync"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// browserWatcher is told what the managers open. Every field is optional.
//
// Each function gets two contexts. ctx is for the commands it sends now and has
// a time limit. The other one lives as long as the browser, tab or embedded
// page and is for listening. The functions run before the page is used: a new
// tab has not loaded anything yet, a tab that a page opened is already loading.
//
// An error is logged and does not close the tab: the feature itself says that
// it is not available when it is asked for.
type browserWatcher struct {
	// name says in the log which feature is meant.
	name string
	// browserStarted runs once per browser that a manager connects to, and again
	// after a restart. It is repeated with the next tab when it failed.
	// Commands for the browser itself go to chromedp.FromContext(browser).Browser.
	browserStarted func(ctx context.Context, m *BrowserManager, browser context.Context) error
	// tabOpened runs once per tab: the agent's, the person's, and those that a
	// page opens.
	tabOpened func(ctx context.Context, m *BrowserManager, tab context.Context, id target.ID) error
	// frameAttached runs each time an embedded page of another site is attached.
	// tab is the id of the tab that shows it.
	frameAttached func(ctx context.Context, m *BrowserManager, tab target.ID, frame context.Context, id target.ID) error
}

// browserWatchers is filled while the package is initialized and only read
// afterwards. The order has no meaning.
var browserWatchers []*browserWatcher

// watchBrowsers adds a watcher. Call it from the feature's own file:
//
//	var _ = watchBrowsers(browserWatcher{name: "downloads", browserStarted: ...})
func watchBrowsers(w browserWatcher) struct{} {
	browserWatchers = append(browserWatchers, &w)
	return struct{}{}
}

// startedBrowsers remembers the connected browsers and which watchers know them.
// The zero value is ready.
type startedBrowsers struct {
	mu   sync.Mutex
	open map[*chromedp.Browser]*startedBrowser
}

type startedBrowser struct {
	// ctx ends when the connection to this browser ends, not with a tab.
	ctx  context.Context
	told map[*browserWatcher]bool
}

// announceTab tells the watchers about a tab that was just attached, and first
// about its browser if that is new. No BrowserManager lock may be held.
func (m *BrowserManager) announceTab(tab context.Context, id target.ID) {
	m.announceBrowser(tab)
	for _, w := range browserWatchers {
		if w.tabOpened == nil {
			continue
		}
		m.tellWatcher(w, "tab", tab, func(ctx context.Context) error {
			return w.tabOpened(ctx, m, tab, id)
		})
	}
}

// announceFrame tells the watchers about an embedded page that was just
// attached. The function that attaches embedded pages calls it. No
// BrowserManager lock may be held.
func (m *BrowserManager) announceFrame(tab target.ID, frame context.Context, id target.ID) {
	for _, w := range browserWatchers {
		if w.frameAttached == nil {
			continue
		}
		m.tellWatcher(w, "embedded page", frame, func(ctx context.Context) error {
			return w.frameAttached(ctx, m, tab, frame, id)
		})
	}
}

func (m *BrowserManager) announceBrowser(tab context.Context) {
	c := chromedp.FromContext(tab)
	if c == nil || c.Browser == nil || len(browserWatchers) == 0 {
		return
	}
	// Held across the calls, so that a second tab waits until the browser is
	// set up. It is not the manager's own lock.
	m.startedBrowsers.mu.Lock()
	defer m.startedBrowsers.mu.Unlock()

	started := m.startedBrowsers.connectedLocked(tab, c.Browser)
	for _, w := range browserWatchers {
		if w.browserStarted == nil || started.told[w] {
			continue
		}
		started.told[w] = m.tellWatcher(w, "browser", started.ctx, func(ctx context.Context) error {
			return w.browserStarted(ctx, m, started.ctx)
		})
	}
}

// connectedLocked returns the entry of a browser and creates it at the first
// call. It is removed when the connection ends.
func (s *startedBrowsers) connectedLocked(tab context.Context, browser *chromedp.Browser) *startedBrowser {
	if known := s.open[browser]; known != nil {
		return known
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(tab))
	started := &startedBrowser{ctx: ctx, told: make(map[*browserWatcher]bool)}
	if s.open == nil {
		s.open = make(map[*chromedp.Browser]*startedBrowser)
	}
	s.open[browser] = started
	go func() {
		<-browser.LostConnection
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.open, browser)
	}()
	return started
}

// tellWatcher runs one call with a time limit and reports whether it succeeded.
func (m *BrowserManager) tellWatcher(
	w *browserWatcher, what string, parent context.Context, call func(ctx context.Context) error,
) bool {
	ctx, cancel := context.WithTimeout(parent, m.PageTimeout())
	defer cancel()
	if err := call(ctx); err != nil {
		logger.WarnCF("browser", "A browser feature could not follow a new "+what, map[string]any{
			"feature": w.name,
			"error":   err.Error(),
		})
		return false
	}
	return true
}
