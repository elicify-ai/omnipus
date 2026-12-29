package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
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

	// acting says that the tool's own input goes out. Only a change that begins
	// after that is caused by the call: mine says that one has begun, others holds
	// the loads that had begun before. asked is set while a change that the page
	// asked for before is about to start.
	acting, mine, asked bool
	others              map[cdp.LoaderID]bool
	// address is what the tab showed when the input went out, "" when unknown.
	address string
	// count says how many calls have acted in these tabs so far, nil when nobody asks.
	// actions is that number at the moment the input went out.
	count   func() int
	actions int
	// led says that the call led to another page, or to another address of this one.
	led bool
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
			if p.acting && !p.asked {
				p.mine = true
			} else {
				if p.others == nil {
					p.others = map[cdp.LoaderID]bool{}
				}
				p.others[e.LoaderID] = true
			}
			p.asked = false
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
			p.led = p.led || p.mine && !p.others[e.Frame.LoaderID]
			p.address = e.Frame.URL + e.Frame.URLFragment
			p.mu.Unlock()
			p.end()
		}
	case *page.EventNavigatedWithinDocument:
		if e.FrameID == p.main {
			p.mu.Lock()
			p.led = p.led || p.acting && e.URL != p.address
			p.address = e.URL
			p.mu.Unlock()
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
	p.asked = !p.acting && !started
	p.mine = p.mine || p.acting
	p.begun++
	if p.over == nil {
		p.over = make(chan struct{})
	}
}

// act is called when the first input of the tool goes out.
func (p *pageChange) act() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.acting {
		return
	}
	p.acting = true
	if p.count != nil {
		p.actions = p.count()
	}
	if c := chromedp.FromContext(p.ctx); c != nil && c.Target != nil && p.address == "" {
		address, _ := shownAddresses.Load(c.Target)
		p.address, _ = address.(string)
	}
}

// hasLed reports whether the call led to another page or address.
func (p *pageChange) hasLed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.led
}

// shownAddresses holds the address that each tab shows.
var shownAddresses sync.Map

// typedSignIns remembers tabs that were sent a password or code, without the
// value. The entry records the last site with a confirmed sign-in fill, or "".
var typedSignIns sync.Map // *chromedp.Target -> string

func rememberSignInFill(tab context.Context, site string) {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		var present bool
		if site == "" {
			_, present = typedSignIns.LoadOrStore(c.Target, site)
		} else {
			_, present = typedSignIns.Swap(c.Target, site)
		}
		if !present {
			context.AfterFunc(tab, func() { typedSignIns.Delete(c.Target) })
		}
	}
}

// pageResultAddress names a page without the query or fragment after a sign-in fill.
func pageResultAddress(tab context.Context, address string) string {
	if _, sensitive := signInFillOf(tab); sensitive {
		if cut := strings.IndexAny(address, "?#"); cut >= 0 {
			return bareAddress(address[:cut]) + "..."
		}
	}
	return address
}

func signInFillOf(tab context.Context) (string, bool) {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		site, _ := typedSignIns.Load(c.Target)
		value, ok := site.(string)
		return value, ok
	}
	return "", false
}

// forgetConfirmedSignIn ends the approval step without changing how the tab names pages.
func forgetConfirmedSignIn(tab context.Context) {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		if site, ok := signInFillOf(tab); ok && site != "" {
			typedSignIns.CompareAndSwap(c.Target, site, "")
		}
	}
}

// pageResultError shortens the tab's address when it occurs in an error message.
func pageResultError(tab context.Context, text string) string {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		if address, _ := shownAddresses.Load(c.Target); address != nil {
			if raw, ok := address.(string); ok && raw != "" {
				return strings.ReplaceAll(text, raw, pageResultAddress(tab, raw))
			}
		}
	}
	return text
}

// rememberAddress follows the address of a tab as long as it lives. address is where
// it is now, "" when unknown.
func rememberAddress(tab context.Context, address string) {
	c := chromedp.FromContext(tab)
	if c == nil || c.Target == nil {
		return
	}
	at, main := c.Target, cdp.FrameID(c.Target.TargetID)
	if address != "" {
		shownAddresses.Store(at, address)
	}
	listenTab(tab, func(ev any) {
		switch e := ev.(type) {
		case *page.EventFrameNavigated:
			if e.Frame != nil && e.Frame.ID == main {
				shownAddresses.Store(at, e.Frame.URL+e.Frame.URLFragment)
			}
		case *page.EventNavigatedWithinDocument:
			if e.FrameID == main {
				shownAddresses.Store(at, e.URL)
			}
		}
	})
	context.AfterFunc(tab, func() { shownAddresses.Delete(at) })
}

func (p *pageChange) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endLocked()
}

func (p *pageChange) endLocked() {
	p.asked = false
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
	missing := c.change.wait()
	call, _ := c.turn.Value(currentCallKey{}).(*browserCall)
	if call != nil && c.change.hasLed() {
		call.ledTab, call.actions = c.tab, c.change.actions
	}
	if !missing || c.tab.Err() != nil {
		return
	}
	if at := chromedp.FromContext(c.tab); at != nil && at.Target != nil {
		listenTab(c.tab, c.change.event)
		missingPages.Store(at.Target, c.change)
		context.AfterFunc(c.tab, func() { missingPages.CompareAndDelete(at.Target, c.change) })
	}
	if call != nil {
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

// actions is how many calls have acted in these tabs so far.
func (s turnScope) actions() int { return s.mgr.writeLeases().actions(sessionKey(s.key, s.owner)) }

// pageNotReadNote stands in a result when nobody knows what the page shows after the call.
var pageNotReadNote = resultNote{
	"page_change", "The page may have changed, but it could not be read. Look at it before you repeat anything.",
}

// newPageReadTime is how long the new page may take to say its address and title.
const newPageReadTime = 2 * time.Second

// newPage is the page that a call led to.
type newPage struct {
	URL   string  `json:"url"`
	Title *string `json:"title,omitempty"` // nil when it isn't known yet
}

// This note says which page is open after a call that led to another one. The call
// has waited for the page by now. Without it an agent took a form that it had sent for
// one that wasn't, and sent it again.
var _ = noteResults(func(ctx context.Context, scope turnScope) []resultNote {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	if call == nil {
		return nil
	}
	tab := call.ledTab
	if tab == nil {
		tab = call.silentTab
	}
	if tab == nil || ctx.Err() != nil || missingPage(tab) != nil ||
		personTookWheel(ctx, scope.mgr, scope.key, scope.owner) {
		return nil
	}
	if call.ledTab == nil {
		return []resultNote{pageNotReadNote}
	}
	opened, err := readNewPage(ctx, scope.mgr, call.ledTab)
	// Somebody may have taken the wheel, or stopped the agent, while the page was read.
	if ctx.Err() != nil || personTookWheel(ctx, scope.mgr, scope.key, scope.owner) {
		return nil
	}
	if err != nil {
		logger.WarnCF("browser", "Could not read the page that a call led to",
			map[string]any{"tool": call.tool, "error": err.Error()})
		return []resultNote{pageNotReadNote}
	}
	if call.scope.actions() != call.actions {
		return []resultNote{pageNotReadNote} // another call has acted here, so this may be its page
	}
	if opened == nil {
		return nil
	}
	return []resultNote{{newPageNote, opened}}
})

// readNewPage reads the page that is open now as browser_navigate does. A page that
// doesn't answer, or that a dialog blocks, is described from the history of the tab. nil
// is an error page of the browser, which is not named.
func readNewPage(turn context.Context, mgr *BrowserManager, tab context.Context) (*newPage, error) {
	limit, cancel := context.WithTimeout(tab, newPageReadTime)
	defer cancel()
	defer context.AfterFunc(turn, cancel)()
	var opened openedPage
	err := errPageBlocked
	if mgr.blockedByDialog(tab) == nil {
		hops := watchRedirectHops(limit)
		opened, err = readShownPage(hops.dialog.until(limit), hops)
	}
	named := &newPage{Title: &opened.Title}
	if err != nil {
		history, done := context.WithTimeout(tab, newPageReadTime)
		defer done()
		defer context.AfterFunc(turn, done)()
		var historyErr error
		if opened, historyErr = pageInHistory(history, watchRedirectHops(history)); historyErr != nil {
			return nil, errors.Join(err, historyErr)
		}
		if named.Title = &opened.Title; opened.Title == "" {
			named.Title = nil
		}
	}
	if isBrowserErrorPage(opened.URL) {
		return nil, nil //nolint:nilnil // Such a page is not named, see above.
	}
	named.URL = pageResultAddress(tab, opened.URL)
	return named, nil
}

const (
	newPageNote    = "new_page"
	maxStepTitle   = 200
	maxStepAddress = 1000
)

// short is the page in JSON, with a title and an address that are cut to fit into a
// result of browser_steps. Three dots mark a cut.
func (p newPage) short() string {
	p.URL = shortenWritten(p.URL, maxStepAddress)
	if p.Title != nil {
		title := shortenWritten(*p.Title, maxStepTitle)
		p.Title = &title
	}
	return written(p)
}

// written is the value as JSON. A "&" stays one character, addresses are full of them.
func written(value any) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return strconv.Quote("not available: " + err.Error())
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// shortenWritten is shorten for a text that takes at most limit characters in JSON.
func shortenWritten(text string, limit int) string {
	fits := shorten(text, limit)
	for chars := limit; utf8.RuneCountInString(written(fits))-len(`""`) > limit; {
		chars = chars * 9 / 10
		fits = shorten(text, chars)
	}
	return fits
}

// ShortenNewPage makes the field new_page of a result short, so that it stays whole when
// browser_steps cuts the text. The field stands at the start; the same name anywhere
// else is text of the page.
func ShortenNewPage(text string) string {
	for _, start := range []string{`{"` + newPageNote + `":`, newPageNote + ": "} {
		rest, found := strings.CutPrefix(text, start)
		if !found {
			continue
		}
		var opened newPage
		field := json.NewDecoder(strings.NewReader(rest))
		if err := field.Decode(&opened); err != nil {
			return text
		}
		return start + opened.short() + rest[field.InputOffset():]
	}
	return text
}

var errPageBlocked = errors.New("a dialog blocks the page")
