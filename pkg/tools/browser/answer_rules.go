package browser

// answer_rules.go — imitated network answers: browser_navigate gives a tab
// rules, and a request that matches one gets the answer of the rule instead of
// going out. Only the agent gets them, not a person who uses the tab. A page that such
// a rule could have reached is marked in every result, so that nobody takes it for the
// real one.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	maxAnswerRules = 20
	maxAnswerBody  = 256 << 10
	// answerTimeout bounds one command for a request that waits for its answer.
	answerTimeout = 5 * time.Second
	// endRequestTimeout bounds the command that ends such a request after that.
	endRequestTimeout = 2 * time.Second
)

// answerRule is one imitated answer.
type answerRule struct {
	address     string
	matches     *regexp.Regexp
	method      string
	status      int64
	contentType string
	body        []byte
	fail        bool
}

func (r *answerRule) applies(request *network.Request) bool {
	method := request.Method
	if asked := askedMethod(request); asked != "" {
		method = asked
	}
	return (r.method == "" || strings.EqualFold(r.method, method)) && r.matches.MatchString(request.URL)
}

// askedMethod returns the method that the browser asks another site to allow
// before it sends the real request, "" for a real request.
func askedMethod(request *network.Request) string {
	if request.Method != http.MethodOptions {
		return ""
	}
	return requestHeader(request, "Access-Control-Request-Method")
}

func requestHeader(request *network.Request, name string) string {
	for key, value := range request.Headers {
		if text, ok := value.(string); ok && strings.EqualFold(key, name) {
			return text
		}
	}
	return ""
}

// parseAnswers reads the answers option of a call. given is false when the call
// has none; an empty list is given and removes the rules.
func parseAnswers(toolName string, args map[string]any) (rules []answerRule, given bool, refusal *tools.ToolResult) {
	list, given := args["answers"].([]any)
	if !given {
		return nil, false, nil
	}
	if len(list) > maxAnswerRules {
		return nil, true, tools.ErrorResult(fmt.Sprintf(
			"%s: %d rules were given, at most %d are possible. Nothing was done.", toolName, len(list), maxAnswerRules,
		))
	}
	for i, item := range list {
		fields, _ := item.(map[string]any)
		rule, err := parseAnswerRule(toolName, fields)
		if err != nil {
			return nil, true, tools.ErrorResult(fmt.Sprintf("%s: rule %d: %s. Nothing was done.", toolName, i+1, err))
		}
		rules = append(rules, rule)
	}
	return rules, true, nil
}

func parseAnswerRule(toolName string, fields map[string]any) (answerRule, error) {
	var r answerRule
	r.address, _ = fields["address"].(string)
	if r.address == "" {
		return r, errors.New("an address is needed")
	}
	pattern := strings.ReplaceAll(regexp.QuoteMeta(r.address), `\*`, `.*`)
	r.matches = regexp.MustCompile(`(?s)\A` + pattern + `\z`)
	r.method, _ = fields["method"].(string)
	r.contentType, _ = fields["type"].(string)
	body, _ := fields["body"].(string)
	r.body = []byte(body)
	if len(r.body) > maxAnswerBody {
		return r, fmt.Errorf("the body has %d bytes, at most %d are possible", len(r.body), maxAnswerBody)
	}
	r.status = http.StatusOK
	if status, given, err := wholeNumber(toolName, fields, "status"); given {
		if err != nil || status < http.StatusOK || status > 599 {
			return r, errors.New("the status must be a whole number from 200 to 599")
		}
		r.status = int64(status)
	}
	r.fail, _ = fields["fail"].(bool)
	if r.fail {
		for _, other := range []string{"status", "type", "body"} {
			if _, ok := fields[other]; ok {
				return r, fmt.Errorf("fail and %s can't be used together", other)
			}
		}
	}
	if r.contentType == "" {
		r.contentType = http.DetectContentType(r.body)
		if json.Valid(r.body) {
			r.contentType = "application/json"
		}
	}
	return r, nil
}

// answerMark belongs to one loaded page: how many imitated answers it got.
type answerMark struct {
	answers int
	// madeUp is how many of them had content. The others only failed.
	madeUp int
}

func (m *answerMark) count(r *answerRule) {
	m.answers++
	if !r.fail {
		m.madeUp++
	}
}

// tabAnswers holds the rules of one tab and the marks of its pages.
type tabAnswers struct {
	mgr       *BrowserManager
	sid       string
	tab       context.Context
	mainFrame cdp.FrameID

	mu    sync.Mutex
	rules []answerRule
	// release drops the step that ends the rules with the turn.
	release func()
	// document is the page that is open.
	document cdp.LoaderID
	// marks are kept by document, because going back shows an earlier page
	// again without loading it.
	marks map[cdp.LoaderID]*answerMark
	// opening counts the answers for a page that is not shown yet.
	opening answerMark
	// embedded holds the embedded pages of other sites and the workers of the
	// page. Each runs apart from the tab and is told the rules by itself.
	embedded map[*chromedp.Target]context.Context
	// leave ends the connection that finds them. It is open while rules hold.
	leave context.CancelFunc
}

// answeredTabs holds the tabs that ever had rules, by the context of the tab.
var answeredTabs = struct {
	mu    sync.Mutex
	byTab map[context.Context]*tabAnswers
}{byTab: make(map[context.Context]*tabAnswers)}

func tabAnswersOf(tab context.Context) *tabAnswers {
	answeredTabs.mu.Lock()
	defer answeredTabs.mu.Unlock()
	return answeredTabs.byTab[tab]
}

// setAnswers gives the tab these rules in place of the ones it has. No rules
// remove them; the marks stay.
func (m *BrowserManager) setAnswers(ctx context.Context, sid string, tab context.Context, rules []answerRule) error {
	a := tabAnswersOf(tab)
	if a == nil {
		if len(rules) == 0 {
			return nil
		}
		var err error
		if a, err = m.followAnswers(ctx, sid, tab); err != nil {
			return err
		}
	}
	if len(rules) == 0 {
		return a.use(ctx, nil) // the end of the turn still opens the real page
	}
	a.mu.Lock()
	dropOld := a.release
	a.release = func() {}
	a.mu.Unlock()
	release, err := m.atTurnEnd(ctx, "imitated answers", a.remove)
	if err != nil {
		dropOld()
		return err
	}
	a.mu.Lock()
	a.release = release
	a.mu.Unlock()
	err = a.use(ctx, rules)
	if tab.Err() != nil {
		dropOld()
		release() // the rules went with the tab
		return tab.Err()
	}
	if err != nil {
		return err
	}
	dropOld()
	return nil
}

// remove ends the rules with the turn, and the pages that they made with them. Those go
// first: behind a dialog the browser doesn't let go of what it held back.
func (a *tabAnswers) remove(ctx context.Context) error {
	a.mu.Lock()
	a.rules = nil
	a.mu.Unlock()
	var err error
	if !turnGoesOn(ctx) { // the browser is shut down then, and its tabs with it
		err = a.mgr.openRealPages(ctx, a.sid)
	}
	return errors.Join(err, a.use(ctx, nil))
}

// imitated reports whether the open page, or the one on its way, got an answer from
// rules that have ended, and whether any page of the tab did.
func (a *tabAnswers) imitated() (now, ever bool) {
	if a == nil {
		return false, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.rules) > 0 {
		return false, false
	}
	for document, mark := range a.marks {
		now = now || document == a.document && mark.answers > 0
		ever = ever || mark.answers > 0
	}
	return now || a.opening.answers > 0, ever
}

// openRealPages puts a tab with the real page in the place of each tab of the set whose
// page rules made. In a new tab nothing is left of it: no history, no dialog, no load
// under way.
func (m *BrowserManager) openRealPages(ctx context.Context, sid string) error {
	m.mu.Lock()
	var tabs []*tabEntry
	if se := m.sessions[sid]; se != nil {
		tabs = slices.Clone(se.tabs)
	}
	m.mu.Unlock()
	made := slices.DeleteFunc(slices.Clone(tabs), func(tab *tabEntry) bool { return !madeByRules(tab.ctx) })
	var errs error
	for i, tab := range made {
		// One that doesn't answer leaves the others their part of the time.
		share, cancel := context.WithTimeout(ctx, inputRemaining(ctx)/time.Duration(len(made)-i))
		errs = errors.Join(errs, m.openRealPage(share, sid, tab))
		cancel()
	}
	for _, tab := range tabs {
		var actions []tabAction
		if madeByRules(tab.ctx) {
			// No new tab could be opened for it. An empty page is better than this one.
			actions = append(actions, tabStep(chromedp.Navigate(BlankPageURL)))
		}
		if _, ever := tabAnswersOf(tab.ctx).imitated(); ever || len(actions) > 0 {
			// "Back" must not show it either.
			actions = append(actions, newTabCommand(page.ResetNavigationHistory, cdp.Empty{}))
		}
		if len(actions) == 0 || tab.ctx.Err() != nil {
			continue
		}
		run, cancel := context.WithTimeout(tab.ctx, endRequestTimeout)
		errs = errors.Join(errs, runTab(run, actions...))
		cancel()
	}
	return errs
}

// madeByRules reports whether the open page got an answer from rules that have ended, or
// was opened by a page with content from rules.
func madeByRules(tab context.Context) bool {
	now, _ := tabAnswersOf(tab).imitated()
	return now || openedByRules(tab)
}

// openRealPage does that for one tab. It doesn't wait for the page to load.
func (m *BrowserManager) openRealPage(ctx context.Context, sid string, old *tabEntry) error {
	release, err := m.acquireTabCommand(ctx, sid)
	if err != nil {
		return err
	}
	defer release()
	run, cancel := within(ctx, old.ctx)
	defer cancel()
	shown, err := entryShown(run)
	if err != nil {
		return err
	}
	m.mu.Lock()
	se, err := m.liveTabSessionLocked(ctx, sid)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	inFront, chosen := m.personInputOf(old.ctx).inFront.Load(), m.personInputOf(old.ctx).shown.Load()
	_, _, opened, err := m.replaceTab(ctx, sid, se, old, func() bool { return madeByRules(old.ctx) })
	if opened == nil {
		if !madeByRules(old.ctx) {
			return nil // somebody has opened a real page in it, and that stays
		}
		return err
	}
	m.personInputOf(opened.ctx).inFront.Store(inFront)
	m.personInputOf(opened.ctx).shown.Store(chosen)
	m.chatsFollow(sid, old.ctx, opened.ctx, chatName{})
	if address := realAddress(shown); strings.HasPrefix(address, "http") {
		go m.loadInNewTab(opened.ctx, address)
	}
	return err
}

// realAddress is what is opened in place of a page that rules made. A link, a script or a
// form may have led to that page, and its request must not do for real what was only
// imitated. So the address counts only if it was opened as an address. Else it is the
// start page of the website.
func realAddress(shown *page.NavigationEntry) string {
	if shown.TransitionType == page.TransitionTypeTyped && shown.UserTypedURL != "" {
		return shown.UserTypedURL
	}
	at, err := url.Parse(shown.URL)
	if err != nil || at.Host == "" {
		return ""
	}
	return at.Scheme + "://" + at.Host + "/"
}

// loadInNewTab opens the address in a tab that shows nothing yet, with the checks that
// browser_navigate has.
func (m *BrowserManager) loadInNewTab(tab context.Context, address string) {
	ctx, cancel := context.WithTimeout(tab, m.PageTimeout())
	defer cancel()
	err := m.checkAddress(ctx, address)
	if shown, readErr := entryShown(ctx); readErr == nil && shown.URL != "" && shown.URL != BlankPageURL {
		return // somebody has already opened something else there
	}
	if err == nil {
		err = chromedp.Do(ctx, chromedp.Navigate(address))
		check, cancelCheck := context.WithTimeout(tab, tabAbandonTimeout)
		defer cancelCheck()
		if ctx.Err() != nil {
			err = errors.Join(err, runTab(check, newTabCommand(page.StopLoading, cdp.Empty{})))
		}
		// It can have led somewhere else.
		shown, readErr := entryShown(check)
		if readErr == nil && security.IsBlockedAddress(m.checkAddress(check, shown.URL)) {
			err = errors.Join(errors.New("it led to an address that may not be opened"),
				runTab(check, navigationInputAction{url: BlankPageURL}))
		}
	}
	if err != nil && tab.Err() == nil {
		logger.WarnCF("browser", "The real page could not be opened after imitated answers",
			map[string]any{"host": targetHostForTool(address), "error": err.Error()})
	}
}

// use makes the browser hold back the requests that the rules are about. Without
// rules nothing is held back. A tab that is gone counts as done; setAnswers
// reports it.
func (a *tabAnswers) use(ctx context.Context, rules []answerRule) error {
	a.mu.Lock()
	a.rules = rules
	embedded := maps.Clone(a.embedded)
	leave := a.leave
	if len(rules) == 0 {
		a.leave = nil
	}
	a.mu.Unlock()
	if a.tab.Err() != nil {
		return nil //nolint:nilerr // A tab that is gone counts as done, see above.
	}
	if len(rules) == 0 && leave != nil {
		leave() // The browser lets go of what it held back there
		clear(embedded)
	}
	embedded[chromedp.FromContext(a.tab).Target] = a.tab
	var wg sync.WaitGroup
	errs := make(chan error, len(embedded))
	for t, life := range embedded {
		wg.Go(func() { errs <- intercept(ctx, life, t, rules) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	if len(rules) > 0 && leave == nil {
		return a.findEmbedded(ctx)
	}
	return nil
}

// intercept tells the rules to a tab or an embedded page that lives as long as
// life. One that is gone needs none.
func intercept(ctx, life context.Context, s cdp.Session, rules []answerRule) error {
	run, cancel := context.WithTimeout(life, answerTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	if err := interceptCommand(rules).Do(run, s); err != nil && life.Err() == nil {
		return errors.Join(err, ctx.Err())
	}
	return nil
}

// findEmbedded opens a second connection to the tab. Through it the browser stops
// every new embedded page of another site before its first request, until it
// knows the rules. The end of the connection leaves the tab as it is.
func (a *tabAnswers) findEmbedded(ctx context.Context) error {
	connection, leave := chromedp.NewContext(a.tab,
		chromedp.WithTargetID(target.ID(a.mainFrame)), chromedp.WithDetachOnCancel(),
		chromedp.WithChildTargets(func(life context.Context, t *chromedp.Target, _ *target.Info) error {
			return a.followEmbedded(life, t)
		}))
	limit, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	// The connection lives as long as the context of its first command, so the
	// time limit cannot be part of that context.
	inTime := context.AfterFunc(limit, leave)
	if err := chromedp.Do(connection); err != nil || !inTime() {
		leave()
		return errors.Join(err, limit.Err())
	}
	a.mu.Lock()
	a.leave = leave
	a.mu.Unlock()
	return nil
}

func (a *tabAnswers) followEmbedded(life context.Context, t *chromedp.Target) error {
	requests := cdp.Events(life, t, fetch.RequestPaused)
	go func() {
		for e, err := range requests {
			if err != nil {
				return // it is gone
			}
			go a.answer(life, t, &e)
		}
	}()
	a.mu.Lock()
	a.embedded[t] = life //nolint:fatcontext // Each embedded page has a context of its own, not one built on the last.
	rules := a.rules
	a.mu.Unlock()
	context.AfterFunc(life, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.embedded, t)
	})
	return intercept(life, life, t, rules)
}

func interceptCommand(rules []answerRule) tabAction {
	if len(rules) == 0 {
		return newTabCommand(fetch.Disable, cdp.Empty{})
	}
	// In the browser's pattern ? stands for one character. Here it is a plain sign.
	escape := strings.NewReplacer(`\`, `\\`, `?`, `\?`)
	patterns := make([]*fetch.RequestPattern, 0, len(rules))
	for _, rule := range rules {
		patterns = append(patterns, &fetch.RequestPattern{URLPattern: escape.Replace(rule.address)})
	}
	return newTabCommand(fetch.Enable, fetch.EnableParams{Patterns: patterns})
}

// followAnswers starts to listen on a tab, for as long as the tab lives: the
// marks outlast the rules.
func (m *BrowserManager) followAnswers(ctx context.Context, sid string, tab context.Context) (*tabAnswers, error) {
	var open cdp.LoaderID
	run, cancel := context.WithTimeout(tab, answerTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	err := runTab(run, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		tree, err := readFrameTree(ctx, s)
		if err == nil && tree != nil && tree.Frame != nil {
			open = tree.Frame.LoaderID
		}
		return err
	}))
	if err != nil {
		return nil, err
	}
	a := &tabAnswers{
		mgr: m, sid: sid, tab: tab, release: func() {}, document: open,
		mainFrame: cdp.FrameID(chromedp.FromContext(tab).Target.TargetID),
		marks:     make(map[cdp.LoaderID]*answerMark),
		embedded:  make(map[*chromedp.Target]context.Context),
	}
	answeredTabs.mu.Lock()
	answeredTabs.byTab[tab] = a
	answeredTabs.mu.Unlock()
	context.AfterFunc(tab, func() {
		leavePage(tab)
		answeredTabs.mu.Lock()
		defer answeredTabs.mu.Unlock()
		delete(answeredTabs.byTab, tab)
	})
	listenTab(tab, func(ev any) {
		switch e := ev.(type) {
		case *fetch.EventRequestPaused:
			go a.answer(tab, chromedp.FromContext(tab).Target, e)
		case *page.EventFrameNavigated:
			if e.Frame != nil && e.Frame.ID == a.mainFrame {
				a.pageShown(e.Frame.LoaderID, e.Frame.URL)
			}
		}
	})
	return a, nil
}

// pageShown gives the page that the tab shows now its mark.
func (a *tabAnswers) pageShown(document cdp.LoaderID, address string) {
	leavePage(a.tab)
	forPerson := a.mgr.personActedLast(a.sid) // the rules don't apply to it then
	a.mu.Lock()
	defer a.mu.Unlock()
	if last := a.marks[a.document]; last != nil && madeByPage(address) {
		a.opening = *last
	}
	if a.marks[document] == nil && (a.opening.answers > 0 || len(a.rules) > 0 && !forPerson) {
		mark := a.opening
		a.marks[document] = &mark
	}
	a.document, a.opening = document, answerMark{}
}

// madeByPage reports whether the page before made this one itself, without a request.
func madeByPage(address string) bool { return strings.HasPrefix(address, "blob:") }

// madeUp reports whether the open page got content from a rule.
func (a *tabAnswers) madeUp() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	mark := a.marks[a.document]
	return mark != nil && mark.madeUp > 0
}

// openedTab is a tab that the page of another tab opened. It keeps the mark of that
// page for as long as both are open.
type openedTab struct {
	opener context.Context
	// madeUp: the opener had content from a rule while this page was open.
	madeUp bool
	// reached: another tab that can reach this page had such content while this page
	// was open.
	reached bool
	// byRules: the opener had content from a rule when it opened this tab, and the tab
	// has not gone on from the page it was opened with.
	byRules bool
	// first is the address of that page, "" while the tab is still empty.
	first string
}

// replaceOpener gives a tab whose opener has closed the opener of that one.
func (o *openedTab) replaceOpener(closed, next context.Context) {
	if o.opener == closed {
		o.opener = next
	}
}

// openedTabs holds them by the context of the tab.
var openedTabs = struct {
	mu    sync.Mutex
	byTab map[context.Context]*openedTab
	// imitated holds the tabs that ever showed content from a rule, and the tabs
	// opened from them. The page may go on before its new tab is ours.
	imitated map[target.ID]bool
}{byTab: make(map[context.Context]*openedTab), imitated: make(map[target.ID]bool)}

func noteOpenedTab(info *target.Info) {
	openedTabs.mu.Lock()
	defer openedTabs.mu.Unlock()
	if openedTabs.imitated[info.OpenerID] {
		openedTabs.imitated[info.TargetID] = true
	}
}

var _ = watchBrowsers(browserWatcher{
	name: "imitated answers in opened tabs",
	tabOpened: func(ctx context.Context, m *BrowserManager, tab context.Context, id target.ID) error {
		c := chromedp.FromContext(tab)
		if c == nil || c.Browser == nil {
			return errors.New("the new tab has no connection to a browser")
		}
		found, err := cdp.Call(ctx, c.Browser, target.GetTargetInfo, target.GetTargetInfoParams{TargetID: id})
		if err == nil && found.TargetInfo == nil {
			err = errors.New("the browser gave no information about the new tab")
		}
		if err != nil {
			return err
		}
		_, tabs := m.tabSetsByTarget()
		noteOpenedTab(found.TargetInfo)
		closed, err := chromedp.Detached(tab)
		if err != nil {
			return err
		}
		o := &openedTab{opener: tabs[found.TargetInfo.OpenerID]}
		hadContent := o.opener == nil || tabAnswersOf(o.opener).madeUp() || openedByRules(o.opener)
		openedTabs.mu.Lock()
		o.madeUp = openedTabs.imitated[id]
		o.byRules = o.madeUp && hadContent
		openedTabs.byTab[tab] = o
		openedTabs.mu.Unlock()
		go func() {
			// A tab that closes itself stays in the tab set for a while.
			select {
			case <-closed:
			case <-tab.Done():
			}
			leavePage(tab)
			openedTabs.mu.Lock()
			defer openedTabs.mu.Unlock()
			delete(openedTabs.byTab, tab)
			for _, next := range openedTabs.byTab {
				next.replaceOpener(tab, o.opener)
			}
		}()
		listenTab(tab, func(ev any) {
			// The main page of a tab has the id of the tab.
			e, ok := ev.(*page.EventFrameNavigated)
			if ok && e.Frame != nil && e.Frame.ID == cdp.FrameID(id) && !madeByPage(e.Frame.URL) {
				leavePage(tab)
				openedTabs.mu.Lock()
				defer openedTabs.mu.Unlock()
				o.madeUp, o.reached = false, false
				o.byRules = o.byRules && (o.first == "" || o.first == e.Frame.URL)
				if o.first == "" && e.Frame.URL != BlankPageURL {
					o.first = e.Frame.URL
				}
			}
		})
		if !openedByRules(tab) {
			return nil
		}
		// It can have been there before anybody listened.
		shown, err := entryShown(ctx)
		if err != nil {
			return err
		}
		openedTabs.mu.Lock()
		defer openedTabs.mu.Unlock()
		if o.first == "" && shown.URL != BlankPageURL {
			o.first, _, _ = strings.Cut(shown.URL, "#")
		}
		return nil
	},
})

// openedByMadeUp reports whether the page that opened the tab has content from a
// rule, or had it while the tab showed the page it shows now.
func openedByMadeUp(tab context.Context) bool {
	openedTabs.mu.Lock()
	var o openedTab
	if known := openedTabs.byTab[tab]; known != nil {
		o = *known
	}
	openedTabs.mu.Unlock()
	return o.madeUp || o.opener != nil && hasMadeUpContent(o.opener)
}

// openedByRules reports whether the tab still shows the page with which a page with
// content from a rule opened it.
func openedByRules(tab context.Context) bool {
	openedTabs.mu.Lock()
	defer openedTabs.mu.Unlock()
	o := openedTabs.byTab[tab]
	return o != nil && o.byRules
}

// imitatedNextDoor reports whether another tab that can reach this page has content
// from a rule, or had it while this page was open.
func imitatedNextDoor(tab context.Context) bool {
	openedTabs.mu.Lock()
	near, o := connectedLocked(tab), openedTabs.byTab[tab]
	seen := o != nil && o.reached
	openedTabs.mu.Unlock()
	for other := range near {
		seen = seen || other != tab && hasMadeUpContent(other)
	}
	return seen
}

// connectedLocked returns the tabs whose pages can reach each other, since one
// opened the other. The caller holds openedTabs.mu.
func connectedLocked(tab context.Context) map[context.Context]bool {
	near := map[context.Context]bool{tab: true}
	for more := true; more; {
		more = false
		for t, o := range openedTabs.byTab {
			if o.opener != nil && near[t] != near[o.opener] {
				near[t], near[o.opener], more = true, true, true
			}
		}
	}
	return near
}

// leavePage passes the mark of the open page on to the tabs that it opened, and
// notes it with those that it could reach. Call it before the tab shows another page
// or closes.
func leavePage(tab context.Context) {
	if !hasMadeUpContent(tab) {
		return
	}
	openedTabs.mu.Lock()
	defer openedTabs.mu.Unlock()
	near := connectedLocked(tab)
	for t, o := range openedTabs.byTab {
		if o.opener == tab {
			o.madeUp = true
		}
		o.reached = o.reached || near[t] && t != tab
	}
}

// answer decides about one request that the browser holds back in the tab or in an
// embedded page, which lives as long as life.
func (a *tabAnswers) answer(life context.Context, s cdp.Session, e *fetch.EventRequestPaused) {
	if e.Request == nil {
		e.Request = &network.Request{} // it still needs an answer
	}
	var action tabAction = newTabCommand(fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID})
	// The rules are for the agent. What a person's act asks for gets the real answer.
	var rule *answerRule
	if !a.mgr.personActedLast(a.sid) {
		rule = a.take(e)
	}
	if rule != nil {
		// Harmless for a question before the real request: the list has none.
		noteImitatedAnswer(target.ID(a.mainFrame), e.NetworkID)
		action = rule.command(e)
	}
	ctx, cancel := context.WithTimeout(life, answerTimeout)
	defer cancel()
	err := action.Do(ctx, s)
	if err == nil || life.Err() != nil {
		return
	}
	// The page may have dropped the request meanwhile. If not, it must not wait
	// for ever. The time of the first command may be over, so this has its own.
	end, cancelEnd := context.WithTimeout(life, endRequestTimeout)
	defer cancelEnd()
	_, failed := cdp.Call(end, s, fetch.FailRequest, fetch.FailRequestParams{
		RequestID: e.RequestID, ErrorReason: network.ErrorReasonFailed,
	})
	logger.WarnCF("browser", "A request held back for imitated answers could not be answered", map[string]any{
		"host": targetHostForTool(e.Request.URL), "error": err.Error(), "ended": failed == nil,
	})
}

// take returns the first rule for the request and counts the answer. Counted
// before it is sent, so that a page never shows it without the mark.
func (a *tabAnswers) take(e *fetch.EventRequestPaused) *answerRule {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.rules {
		if !a.rules[i].applies(e.Request) {
			continue
		}
		switch {
		case askedMethod(e.Request) != "" && !a.rules[i].fail:
			// Only the question. The real request follows and is counted.
		case e.ResourceType == network.ResourceTypeDocument && e.FrameID == a.mainFrame:
			a.opening.count(&a.rules[i])
		default:
			if a.marks[a.document] == nil {
				// The page was loaded before the rules. It is marked from now on.
				a.marks[a.document] = &answerMark{}
			}
			a.marks[a.document].count(&a.rules[i])
		}
		if !a.rules[i].fail {
			openedTabs.mu.Lock()
			openedTabs.imitated[target.ID(a.mainFrame)] = true
			openedTabs.mu.Unlock()
		}
		return &a.rules[i]
	}
	return nil
}

func (r *answerRule) command(e *fetch.EventRequestPaused) tabAction {
	if r.fail {
		return newTabCommand(fetch.FailRequest, fetch.FailRequestParams{
			RequestID: e.RequestID, ErrorReason: network.ErrorReasonInternetDisconnected,
		})
	}
	if askedMethod(e.Request) != "" {
		return newTabCommand(fetch.FulfillRequest, fetch.FulfillRequestParams{
			RequestID: e.RequestID, ResponseCode: http.StatusNoContent, ResponseHeaders: crossSiteHeaders(e.Request),
		})
	}
	return newTabCommand(fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID: e.RequestID, ResponseCode: r.status, Body: r.body,
		ResponseHeaders: append(crossSiteHeaders(e.Request), &fetch.HeaderEntry{Name: "Content-Type", Value: r.contentType}),
	})
}

// crossSiteHeaders let a page read an answer from another site, as the real
// site would have to allow it.
func crossSiteHeaders(request *network.Request) []*fetch.HeaderEntry {
	origin := requestHeader(request, "Origin")
	if origin == "" {
		return nil
	}
	headers := []*fetch.HeaderEntry{
		{Name: "Access-Control-Allow-Origin", Value: origin},
		{Name: "Access-Control-Allow-Credentials", Value: "true"},
	}
	if method := askedMethod(request); method != "" {
		headers = append(headers, &fetch.HeaderEntry{Name: "Access-Control-Allow-Methods", Value: method})
	}
	if names := requestHeader(request, "Access-Control-Request-Headers"); names != "" {
		headers = append(headers, &fetch.HeaderEntry{Name: "Access-Control-Allow-Headers", Value: names})
	}
	return headers
}

var _ = noteResults(func(ctx context.Context, scope turnScope) []resultNote {
	tab, err := scope.mgr.chatTab(ctx, scope.sid)
	if err != nil {
		return nil // no tab, so no page
	}
	a := tabAnswersOf(tab.ctx)
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	mark := a.marks[a.document]
	if mark == nil {
		return nil
	}
	return []resultNote{{name: "imitated_answers", value: mark.answers}}
})
