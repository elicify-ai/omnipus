package browser

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// pageAfterStop is how long a new page may still come after the browser said that the
// tab stopped loading. A page from the browser's memory (back, forward) is reported 1
// to 4 ms after that; a download or an empty answer brings none.
const pageAfterStop = 200 * time.Millisecond

// pageChange watches whether the main page of a tab is about to be replaced.
//
// The browser announces such a change before it answers the click that caused it. The
// old page stays usable until the new one is there: a form that was sent can
// still be read, and opening another address then competes with the form.
type pageChange struct {
	ctx  context.Context
	main cdp.FrameID

	mu sync.Mutex
	// over closes when the announced change has happened or won't happen. It is
	// nil when none is announced.
	over    chan struct{}
	started bool
	begun   int // how many changes have begun
	// left says that another page has replaced the one that was there.
	left bool
}

// watchPageChange watches the tab of ctx until ctx ends.
func watchPageChange(ctx context.Context) *pageChange {
	p := &pageChange{ctx: ctx}
	if c := chromedp.FromContext(ctx); c != nil && c.Target != nil {
		p.main = cdp.FrameID(c.Target.TargetID) // the main page has the id of the tab
	}
	listenTab(ctx, p.event)
	return p
}

// event takes over one event of the tab. It must not block.
func (p *pageChange) event(ev any) {
	switch e := ev.(type) {
	case *page.EventFrameRequestedNavigation:
		if e.FrameID == p.main && e.Disposition == page.ClientNavigationDispositionCurrentTab {
			p.begin()
		}
	case *page.EventFrameStartedNavigating:
		if e.FrameID == p.main {
			p.mu.Lock()
			p.started = true
			p.mu.Unlock()
		}
	case *page.EventFrameStoppedLoading:
		// A download or an empty answer ends like this and leaves the page as it
		// is. Before the start it is the end of an earlier load.
		if e.FrameID == p.main {
			p.endSoon()
		}
	case *page.EventFrameNavigated:
		if e.Frame != nil && e.Frame.ID == p.main {
			p.mu.Lock()
			p.left = true
			p.mu.Unlock()
			p.end()
		}
	case *page.EventNavigatedWithinDocument:
		if e.FrameID == p.main {
			p.end()
		}
	case *page.EventJavascriptDialogOpening:
		p.end() // the page asks whether it may be left
	}
}

func (p *pageChange) begin() { p.beginAt(false) }

// beginAt begins a change. started says that the browser has reported its start
// already.
func (p *pageChange) beginAt(started bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = started
	p.begun++
	if p.over == nil {
		p.over = make(chan struct{})
	}
}

func (p *pageChange) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endLocked()
}

func (p *pageChange) endLocked() {
	if p.over != nil {
		close(p.over)
		p.over = nil
	}
}

// endSoon ends a change that has started, unless another one begins until then.
// The new page ends it earlier. A call that is over doesn't wait for it.
func (p *pageChange) endSoon() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over == nil || !p.started {
		return
	}
	begun := p.begun
	time.AfterFunc(pageAfterStop, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.begun == begun {
			p.endLocked()
		}
	})
}

// hasLeft reports whether another page has replaced the one that was there when
// the watch began.
func (p *pageChange) hasLeft() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.left
}

// underWay returns the end of the announced change, or nil when there is none.
func (p *pageChange) underWay() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.over
}

// wait returns when no change is under way any more, or with the context. It
// reports whether the new page is still missing then.
func (p *pageChange) wait() (missing bool) {
	for {
		over := p.underWay()
		if over == nil {
			return false
		}
		select {
		case <-over:
		case <-p.ctx.Done():
			return true
		}
	}
}

// settle waits until a page change that began during the call is over. A tool
// that looks at the page after its input calls it before the look.
//
// What the tool did stays done when the new page doesn't come in time. Its result
// then says so, or the agent would send a form twice.
func (c tabCall) settle() {
	if !c.change.wait() || c.tab.Err() != nil {
		return
	}
	if at := chromedp.FromContext(c.tab); at != nil && at.Target != nil {
		listenTab(c.tab, c.change.event)
		missingPages.Store(at.Target, c.change)
		context.AfterFunc(c.tab, func() { missingPages.CompareAndDelete(at.Target, c.change) })
	}
	if call, ok := c.turn.Value(currentCallKey{}).(*browserCall); ok {
		unfinishedCalls.Store(tabSetKey{call.scope.mgr, call.scope.sid}, true)
	}
}

// missingPages holds, by tab, the change that a call could not wait for.
var missingPages sync.Map

// missingPage returns the end of a change that an earlier call could not wait
// for, or nil when there is none.
func missingPage(tab context.Context) <-chan struct{} {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		known, _ := missingPages.Load(c.Target)
		if change, ok := known.(*pageChange); ok {
			return change.underWay()
		}
	}
	return nil
}

// awaitMissingPage lets a call begin only when the page is there that an earlier
// call could not wait for, or its time is over.
func awaitMissingPage(call context.Context) {
	if over := missingPage(call); over != nil {
		select {
		case <-over:
		case <-call.Done():
		}
	}
}

// nextPageMissing explains a call that got no answer because the next page of
// the tab is still on the way, or returns nil.
func nextPageMissing(tab context.Context, tool string) error {
	if missingPage(tab) == nil {
		return nil
	}
	return fmt.Errorf("%s: the next page is still loading and isn't there yet. Nothing was done.", tool)
}

type tabSetKey struct {
	mgr *BrowserManager
	sid string
}

// unfinishedCalls holds the tab sets of calls that ended before the new page was
// there, until the result of the call is written.
var unfinishedCalls sync.Map

var _ = noteResults(func(_ context.Context, scope turnScope) []resultNote {
	if _, ok := unfinishedCalls.LoadAndDelete(tabSetKey{scope.mgr, scope.sid}); !ok {
		return nil
	}
	return []resultNote{{"page_change", "This call was done, don't repeat it. The next page is still loading; your next call waits for it."}}
})
