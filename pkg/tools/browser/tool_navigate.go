package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_navigate (US-5) ---

type NavigateTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res ManagerResolver
}

func (t *NavigateTool) Name() string                 { return "browser_navigate" }
func (t *NavigateTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *NavigateTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *NavigateTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{
				"type":        "string",
				"description": "Address to open (http:// or https://). Leave out when action, view or answers is the point.",
			},
			"action": map[string]any{
				"type":        "string",
				"enum":        []string{"back", "forward"},
				"description": "History move instead of url.",
			},
			"view": map[string]any{
				"type":        "object",
				"description": "Screen size for this tab.",
				"properties": map[string]any{
					"preset": map[string]any{"type": "string", "enum": []string{"phone", "tablet", "desktop"}},
					"width":  map[string]any{"type": "integer"},
					"height": map[string]any{"type": "integer"},
					"touch":  map[string]any{"type": "boolean", "description": "Clicks arrive as taps."},
					"scheme": map[string]any{"type": "string", "enum": []string{"light", "dark"}},
					"off":    map[string]any{"type": "boolean"},
				},
			},
			"answers": map[string]any{
				"type":        "array",
				"maxItems":    maxAnswerRules,
				"description": "Imitated network answers; [] removes them.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"address": map[string]any{"type": "string", "description": "Pattern; * matches anything."},
						"method":  map[string]any{"type": "string"},
						"status":  map[string]any{"type": "integer", "default": http.StatusOK},
						"type":    map[string]any{"type": "string"},
						"body":    map[string]any{"type": "string", "description": "Up to 256 KB."},
						"fail":    map[string]any{"type": "boolean", "description": "True: no connection."},
					},
				},
			},
		},
	}
}

// tabAbandonTimeout bounds each recovery CDP call in
// abandonTabAfterFailedLoad. Short: the tab is already in a bad state and the
// caller is on an error path, so a recovery that itself hangs must not extend
// the tool call -- but long enough for a Location read and an about:blank
// navigation on a busy browser.
//
// EACH call gets its OWN budget of this size, never a shared one -- see
// abandonTabAfterFailedLoad's "independent budgets" note for the SSRF window
// a shared budget left open.
const tabAbandonTimeout = 5 * time.Second

func (t *NavigateTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	if refusal := onlyOneOf(t.Name(), args, "url", "action"); refusal != nil {
		return refusal
	}
	rawURL, _ := args["url"].(string)
	action, _ := args["action"].(string)
	setup, refusal := parseTabSetup(t.Name(), args)
	if refusal != nil {
		return refusal
	}
	if rawURL == "" && action == "" && setup.empty() {
		return tools.ErrorResult(t.Name() + ": give the url to open, action \"back\" or \"forward\", a view or answers. Nothing was done.")
	}
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, key, owner, sid := scope.mgr, scope.key, scope.owner, scope.sid
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	wait := personWait(t.Name())
	if rawURL == "" && action == "" {
		wait = personWaitLimit // the page stays
	}
	deferred, release := leaseWriteWithin(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name(), wait)
	if deferred != nil {
		return deferred
	}
	defer release()

	// Log the attempt after admission but before page work, including failures.
	if rawURL == "" {
		t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfChatTab(ctx, mgr, sid))
		if action != "" {
			return t.stepInHistory(ctx, scope, action, setup)
		}
		return t.changeTab(ctx, mgr, sid, setup)
	}
	t.recordBrowserAction(ctx, key, owner, t.Name(), targetHostForTool(rawURL))

	if refusal := mgr.addressRefusal(ctx, t.Name(), rawURL); refusal != "" {
		return tools.ErrorResult(refusal)
	}

	sessionCtx, opened, err := mgr.tabForAddress(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_navigate: %s", err))
	}
	setup.opened = opened
	if refusal := t.refuseBehindDialog(mgr, sessionCtx, setup, true); refusal != nil {
		return refusal
	}
	if failure := t.applySetup(ctx, mgr, sid, sessionCtx, setup); failure != nil {
		return failure
	}
	return t.openPage(ctx, scope, sessionCtx, rawURL, func(tab context.Context) error {
		return chromedp.Do(tab, chromedp.Navigate(rawURL))
	}, setup)
}

// tabSetup is what a call changes about the tab itself: its view and its
// imitated answers.
type tabSetup struct {
	view       *viewRequest
	answers    []answerRule
	setAnswers bool
	// opened is the tab that the call opened, because the chat had none.
	opened *Tab
}

func parseTabSetup(toolName string, args map[string]any) (setup tabSetup, refusal *tools.ToolResult) {
	if setup.view, refusal = parseView(toolName, args); refusal != nil {
		return setup, refusal
	}
	setup.answers, setup.setAnswers, refusal = parseAnswers(toolName, args)
	return setup, refusal
}

func (s tabSetup) empty() bool { return s.view == nil && !s.setAnswers }

// refuseBehindDialog refuses the call when a dialog that is open in the tab would
// block it, and returns nil otherwise. leaves says that the tab goes to another
// page.
//
// An alert, a confirm or a prompt closes when the tab goes to another page, so
// that is a way out and stays possible. The question whether to leave the page
// holds the tab. The view can't change behind any dialog.
func (t *NavigateTool) refuseBehindDialog(
	mgr *BrowserManager, tab context.Context, setup tabSetup, leaves bool,
) *tools.ToolResult {
	dialog := mgr.blockedByDialog(tab)
	if dialog == nil || leaves && setup.view == nil && dialog.Type != string(page.DialogTypeBeforeunload) {
		return nil
	}
	return tools.ErrorResult(dialogBlockedError(t.Name(), dialog).Error())
}

// changeTab changes the view or the answers of the open page and does not load
// it again.
func (t *NavigateTool) changeTab(ctx context.Context, mgr *BrowserManager, sid string, setup tabSetup) *tools.ToolResult {
	sessionCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	if refusal := t.refuseBehindDialog(mgr, sessionCtx, setup, false); refusal != nil {
		return refusal
	}
	if failure := t.applySetup(ctx, mgr, sid, sessionCtx, setup); failure != nil {
		return failure
	}
	tabCtx, cancel := context.WithTimeout(sessionCtx, mgr.PageTimeout())
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	var title, location string
	err = runTab(tabCtx, tabRead(chromedp.Title(), &title), tabRead(chromedp.Location(), &location))
	if err != nil {
		if gone := tabGone(ctx, t.Name(), sessionCtx); gone != nil {
			return gone
		}
		if routed, ok := dialogTimeoutIn(mgr, sid, sessionCtx, t.Name(), err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("%s: the tab was changed, but the page could not be read: %s", t.Name(), err))
	}
	result := map[string]any{"url": location, "title": title}
	addView(result, sessionCtx, setup.view)
	return jsonResult(result)
}

// applySetup changes the tab before the page loads, so that the page starts
// with it.
func (t *NavigateTool) applySetup(
	ctx context.Context, mgr *BrowserManager, sid string, tab context.Context, setup tabSetup,
) *tools.ToolResult {
	what, err := "view", error(nil)
	if setup.view != nil {
		if setup.view.off {
			err = endView(ctx, tab)
		} else {
			err = mgr.setView(ctx, sid, tab, setup.view.view)
		}
	}
	if err == nil && setup.setAnswers {
		what, err = "answers", mgr.setAnswers(ctx, sid, tab, setup.answers)
	}
	if err == nil {
		return nil
	}
	if gone := tabGone(ctx, t.Name(), tab); gone != nil {
		return gone
	}
	if routed, ok := dialogTimeoutIn(mgr, sid, tab, t.Name(), err); ok {
		return tools.ErrorResult(routed.Error())
	}
	return tools.ErrorResult(fmt.Sprintf("%s: the %s could not be set, so no page was opened: %s", t.Name(), what, err))
}

// tabClosedMessage is the answer when a tab that a person can see was closed
// during the call.
const tabClosedMessage = "the tab was closed meanwhile, so nothing was done. Open a new one with browser_open_tab."

// tabGone is the answer for a tab that was closed during the call, nil if it is
// still there.
func tabGone(ctx context.Context, tool string, tab context.Context) *tools.ToolResult {
	if !closedInChrome(ctx, tab) {
		return nil
	}
	return tools.ErrorResult(tool + ": " + tabClosedMessage)
}

// stepInHistory goes to the page before or after the current one in the tab.
func (t *NavigateTool) stepInHistory(
	ctx context.Context, scope turnScope, action string, setup tabSetup,
) *tools.ToolResult {
	mgr, sid := scope.mgr, scope.sid
	sessionCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	if refusal := t.refuseBehindDialog(mgr, sessionCtx, setup, true); refusal != nil {
		return refusal
	}
	readCtx, cancel := context.WithTimeout(sessionCtx, mgr.PageTimeout())
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	history, err := chromedp.Run(readCtx, chromedp.NavigationEntries())
	if err != nil {
		if routed, ok := dialogTimeoutIn(mgr, sid, sessionCtx, t.Name(), err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("%s: the history of the tab could not be read: %s", t.Name(), err))
	}
	entry := neighborPage(history, action)
	if entry == nil {
		return tools.ErrorResult(fmt.Sprintf("%s: there is no page to go %s to in this tab.", t.Name(), action))
	}
	if refusal := mgr.addressRefusal(ctx, t.Name(), entry.URL); refusal != "" {
		return tools.ErrorResult(refusal)
	}
	if failure := t.applySetup(ctx, mgr, sid, sessionCtx, setup); failure != nil {
		return failure
	}
	return t.openPage(ctx, scope, sessionCtx, entry.URL, func(tab context.Context) error {
		return goToHistoryEntry(tab, entry.ID)
	}, setup)
}

// goToHistoryEntry goes to a page of the tab's history and waits until it is
// there. The browser can show such a page from its memory, or only move within the
// open one. Then nothing loads, and the wait for the load must not go on.
func goToHistoryEntry(tab context.Context, id int64) error {
	mainFrame := cdp.FrameID(chromedp.FromContext(tab).Target.TargetID)
	wait, stopWaiting := context.WithCancel(tab)
	defer stopWaiting()
	var loads, arrived atomic.Bool
	listenTab(wait, func(ev any) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Type == network.ResourceTypeDocument && e.FrameID == mainFrame {
				loads.Store(true)
			}
			return
		case *page.EventFrameNavigated:
			if e.Frame.ID != mainFrame || e.Type != page.NavigationTypeBackForwardCacheRestore {
				return
			}
		case *page.EventNavigatedWithinDocument:
			if e.FrameID != mainFrame || loads.Load() {
				return
			}
		default:
			return
		}
		arrived.Store(true)
		stopWaiting()
	})
	err := chromedp.Do(wait, chromedp.NavigateToHistoryEntry(id))
	if arrived.Load() {
		return nil
	}
	return err
}

// neighborPage returns the nearest page before or after the current one, or nil
// if there is none. A blank tab is not a page: every tab starts as one, and a
// page that failed to open is replaced by one.
func neighborPage(history page.GetNavigationHistoryResult, action string) *page.NavigationEntry {
	step := 1
	if action == "back" {
		step = -1
	}
	for i := int(history.CurrentIndex) + step; i >= 0 && i < len(history.Entries); i += step {
		if entry := history.Entries[i]; entry.URL != "about:blank" && !isBrowserErrorPage(entry.URL) {
			return entry
		}
	}
	return nil
}

// openPage runs load, which brings the tab to rawURL, and returns what the
// agent learns about the page. The caller has checked the address.
func (t *NavigateTool) openPage(
	ctx context.Context, scope turnScope, sessionCtx context.Context,
	rawURL string, load func(tab context.Context) error, setup tabSetup,
) *tools.ToolResult {
	mgr, sid := scope.mgr, scope.sid
	if err := ctx.Err(); err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: page load failed: %s", t.Name(), err)) // the tab stays as it is
	}
	tabCtx, timeoutCancel := context.WithTimeout(sessionCtx, mgr.PageTimeout())
	defer timeoutCancel()

	hops := watchRedirectHops(tabCtx)
	began := time.Now()

	next, err := loadPage(ctx, tabCtx, hops, func(tab context.Context) error {
		// An explicit address, history move or reload starts a different visit.
		forgetConfirmedSignIn(tab)
		return load(tab)
	})
	if dialog := hops.leaveQuestion(); dialog != nil && ctx.Err() == nil {
		return tools.ErrorResult(dialogBlockedError(t.Name(), dialog).Error())
	}
	if next != nil && mgr.refusedHop(ctx, t.Name(), rawURL, hops.urls()) != "" {
		next, err = nil, context.DeadlineExceeded // the tab must not go there
	}
	if next != nil {
		rememberMissingPage(sessionCtx, next)
		var cancel context.CancelFunc
		tabCtx, cancel = context.WithTimeout(sessionCtx, tabAbandonTimeout)
		defer cancel()
	}
	// A Stop also ends the look at the page: a page that is busy with its own
	// script doesn't answer.
	lookCtx, stopLook := context.WithCancel(tabCtx)
	defer stopLook()
	defer context.AfterFunc(ctx, stopLook)()
	look := func() (openedPage, error) {
		if next == nil {
			shown, readErr := readShownPage(hops.dialog.until(lookCtx), hops)
			if hops.dialog.opened() == nil {
				return shown, readErr
			}
		}
		return pageInHistory(lookCtx, hops) // the page itself doesn't answer
	}
	var opened openedPage
	if err == nil {
		opened, err = look()
	}
	if err != nil {
		// Never answer with a dialog here, not even with a suspected one: the tab
		// would stay parked on the target. What a dialog stopped is told above and
		// below. An alert of the page before stops nothing, and about:blank closes it.
		if note := downloadNote(ctx, mgr, sessionCtx, t.Name(), rawURL, hops, began, err); note != "" {
			return tools.NewToolResult(note)
		}
		// A failed load must not leave the tab on the target URL.
		return tools.ErrorResult(abandonTabAfterFailedLoad(
			ctx, mgr, sessionCtx, "browser_navigate", rawURL, hops, err,
		))
	}

	// The tab can go on to another page at any moment. What is said about the page
	// must be about the one that is there in the end, so look again if it changed.
	var check personCheck
	for looks := 1; ; looks++ {
		if isBrowserErrorPage(opened.URL) {
			return tools.ErrorResult(abandonTabAfterFailedLoad(
				ctx, mgr, sessionCtx, t.Name(), rawURL, hops, errBrowserErrorPage,
			))
		}
		// Post-redirect SSRF check: the browser's networking stack follows redirects
		// internally, so a public URL could redirect to a private IP (e.g.
		// 169.254.169.254). Validate the final URL and kill the page if blocked.
		if opened.URL != rawURL {
			if refusal := mgr.addressRefusal(ctx, t.Name(), opened.URL); refusal != "" {
				// Navigate away from the blocked page to prevent data exfiltration
				leaveCtx, cancelLeave := context.WithTimeout(sessionCtx, tabAbandonTimeout)
				defer cancelLeave()
				_ = chromedp.Do(leaveCtx, chromedp.Navigate("about:blank"))
				return tools.ErrorResult(refusal)
			}
		}
		if next != nil {
			break // a page that is about to go doesn't answer any more
		}
		check, err = findCheck(hops.dialog.until(lookCtx))
		if hops.document() == opened.document || looks == maxPageLooks {
			break
		}
		if opened, err = look(); err != nil {
			return tools.ErrorResult(abandonTabAfterFailedLoad(
				ctx, mgr, sessionCtx, t.Name(), rawURL, hops, err,
			))
		}
	}
	dialog := hops.dialog.opened()
	if dialog != nil && err != nil {
		check, err = personCheck{}, nil // it only says that the page didn't answer
	}
	if opened.Status >= http.StatusBadRequest && opened.Empty {
		return tools.ErrorResult(emptyErrorPageText(t.Name(), opened.Status))
	}
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf(
			"%s: the page was opened, but it could not be looked at: %s", t.Name(), err,
		))
	}
	if check.state >= checkPuzzle {
		return handOverCheck(
			ctx, mgr, scope.key, scope.owner, sid, t.Name(), &t.browserAudit, &personCheckError{check},
		)
	}

	result := map[string]any{
		"url":    opened.URL,
		"title":  opened.Title,
		"status": opened.Status,
	}
	addCheck(result, check)
	addView(result, sessionCtx, setup.view)
	if dialog != nil {
		result["dialog"] = openedDialogNote(dialog)
	}
	if tab := setup.opened; tab != nil {
		applyReconcileOutcome(result, ReconcileOutcome{Adopted: true, NewActive: &Tab{ID: tab.ID, URL: opened.URL}})
	}
	switch {
	case hops.overtaken(rawURL):
		result["asked_for"] = rawURL
		result["note"] = fmt.Sprintf(
			"Another page change came in between: %s was asked for, the tab is now at %s. This answer describes that page.",
			rawURL, opened.URL,
		)
	case next != nil:
		result["note"] = "This page is sending the tab on to another address, but the next page isn't there yet."
	}
	if opened.URL != rawURL && result["asked_for"] == nil {
		result["redirected_from"] = rawURL
	}
	openedAddress(ctx, sessionCtx, began)
	return jsonResult(result)
}

// loadPage runs load, and waits if the page sends the tab on while it loads. A
// Stop ends both. next is the change to a page that isn't there in time, when
// the page before it is; the load counts as done then.
func loadPage(
	ctx, tabCtx context.Context, hops *redirectHopRecorder, load func(tab context.Context) error,
) (next *pageChange, err error) {
	loadCtx, stopLoad := context.WithCancel(tabCtx)
	defer stopLoad()
	defer context.AfterFunc(ctx, stopLoad)()
	change := watchPageChange(loadCtx)
	err = load(hops.dialog.until(loadCtx))
	if hops.dialog.opened() != nil && ctx.Err() == nil {
		return nil, nil //nolint:nilnil // the load goes on when the dialog is answered
	}
	overtaken := (browserLoadErrorIs(err, "net::ERR_ABORTED") || isPageGone(err)) && hops.waitForOther(loadCtx)
	missing := change.wait()
	switch {
	case ctx.Err() != nil || hops.document() == "":
		return nil, err
	case missing:
		return change, nil
	case overtaken:
		return nil, nil //nolint:nilnil // another page came instead, and it is there
	}
	return nil, err
}

// rememberMissingPage lets the next call on the tab wait for the page that this
// call could not wait for.
func rememberMissingPage(tab context.Context, change *pageChange) {
	at := chromedp.FromContext(tab)
	if at == nil || at.Target == nil {
		return
	}
	listenTab(tab, change.event)
	missingPages.Store(at.Target, change)
	context.AfterFunc(tab, func() { missingPages.CompareAndDelete(at.Target, change) })
}

// maxPageLooks is how often one call looks at a page that keeps changing.
const maxPageLooks = 3

// downloadNote says that the address is a file, "" if it is none. The browser ends
// the load of such an address, starts a download, and the tab stays where it
// was. An address that led to a refused one is no such case.
func downloadNote(
	ctx context.Context, mgr *BrowserManager, tab context.Context, toolName, rawURL string,
	hops *redirectHopRecorder, began time.Time, loadErr error,
) string {
	if !browserLoadErrorIs(loadErr, "net::ERR_ABORTED") || mgr.refusedHop(ctx, toolName, rawURL, hops.urls()) != "" {
		return ""
	}
	name, ok := downloadOfAddress(ctx, mgr, chromedp.FromContext(tab).Target.TargetID, began)
	if !ok {
		return ""
	}
	return fmt.Sprintf(
		"%s: the address is a file. Download of %q started; wait for it with browser_wait and state \"download\".",
		toolName, name,
	)
}

// chromeErrorScheme starts the address of the page that the browser shows in place
// of one that it could not load. It is the browser's own and is never passed on.
const chromeErrorScheme = "chrome-error:"

var errBrowserErrorPage = errors.New("the browser could not show the page")

func isBrowserErrorPage(location string) bool {
	return strings.HasPrefix(location, chromeErrorScheme)
}

func emptyErrorPageText(toolName string, status int64) string {
	return fmt.Sprintf("%s: the page answered with %d and no contents.", toolName, status)
}

// openedPage is the page that a tab shows, read in one go so that its parts
// belong together. Status is 0 when it did not come from a web server.
type openedPage struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Status int64  `json:"status"`
	// Empty is true for a page without contents.
	Empty bool `json:"empty"`

	document cdp.LoaderID
}

// pageInHistory describes the page that is open now from the history of the tab.
// While the next page is on its way, the page itself may not answer.
func pageInHistory(tabCtx context.Context, hops *redirectHopRecorder) (openedPage, error) {
	entry, err := entryShown(tabCtx)
	if err != nil {
		return openedPage{}, err
	}
	document := hops.document()
	return openedPage{URL: entry.URL, Title: entry.Title, Status: hops.statusOf(document), document: document}, nil
}

// entryShown is the page that is open now in the history of the tab.
func entryShown(tabCtx context.Context) (*page.NavigationEntry, error) {
	history, err := chromedp.Run(tabCtx, chromedp.NavigationEntries())
	if err != nil {
		return nil, err
	}
	if history.CurrentIndex < 0 || int(history.CurrentIndex) >= len(history.Entries) {
		return nil, errors.New("the tab has no page")
	}
	return history.Entries[history.CurrentIndex], nil
}

// readShownPage reads the page that is open now. A page that comes back from the browser's
// memory sends no request, so its answer code is asked from the page itself.
func readShownPage(tabCtx context.Context, hops *redirectHopRecorder) (openedPage, error) {
	const script = `(async () => {
	if (document.readyState === 'loading') {
		await new Promise(done => document.addEventListener('DOMContentLoaded', done, {once: true}));
	}
	const entry = performance.getEntriesByType('navigation')[0];
	const body = document.body;
	return {
		url: location.href,
		title: document.title,
		status: (entry && entry.responseStatus) || 0,
		empty: !body || (body.childElementCount === 0 && body.textContent.trim() === ''),
	};
})()`
	for looks := 1; ; looks++ {
		before := hops.document()
		opened := openedPage{document: before}
		err := runTab(tabCtx, evaluateScript(script, &opened, chromedp.EvalAwaitPromise))
		if hops.document() != before && looks < maxPageLooks {
			continue // it may be the page before
		}
		if err != nil {
			return openedPage{}, err
		}
		if answered := hops.statusOf(before); answered != 0 {
			opened.Status = answered
		}
		return opened, nil
	}
}

// abandonTabAfterFailedLoad tries to move a failed navigation to about:blank
// so a later call cannot read a partially loaded, potentially refused target.
// It reads the stranded location first to explain a refused redirect.
//
// The read and the navigation each get a fresh bounded context from sessionCtx:
// the original call may have timed out, and a stalled read must not consume the
// navigation's time budget. A failed recovery is included in the returned error.
func abandonTabAfterFailedLoad(
	ctx context.Context,
	mgr *BrowserManager,
	sessionCtx context.Context,
	toolName string,
	rawURL string,
	hops *redirectHopRecorder,
	loadErr error,
) string {
	// Budget 1 of 2 -- diagnostic only. Scoped and released here so that a
	// read which burns its whole budget cannot touch budget 2.
	// Skipped after a Stop: nobody reads the answer, and Stop must not wait.
	readCtx, cancelRead := context.WithTimeout(sessionCtx, tabAbandonTimeout)
	var stranded string
	readErr := ctx.Err()
	if readErr == nil {
		readErr = mgr.runAbandonCDP(readCtx, tabRead(chromedp.Location(), &stranded))
	}
	cancelRead()
	if readErr != nil && ctx.Err() == nil {
		logger.WarnCF("browser", "could not read the stranded location after a failed load", map[string]any{
			"tool":          toolName,
			"requested_url": rawURL,
			"error":         readErr.Error(),
		})
	}

	// Budget 2 of 2 -- the security-critical step, on its own fresh deadline.
	// Unconditional: even when the location is unreadable (or reads as the
	// pre-validated rawURL), a half-loaded page must not remain addressable
	// by the next tool call.
	navCtx, cancelNav := context.WithTimeout(sessionCtx, tabAbandonTimeout)
	defer cancelNav()
	toBlank := func() error {
		return mgr.runAbandonCDP(navCtx, tabStep(chromedp.Navigate("about:blank")))
	}
	abandonErr := toBlank()
	if browserLoadErrorIs(abandonErr, "net::ERR_ABORTED") {
		abandonErr = toBlank() // that was the end of the load that this one replaces
	}
	if abandonErr != nil {
		// ERROR, not WARN: this is the one outcome in which the SSRF window
		// this whole helper closes is still open.
		logger.ErrorCF("browser", "could not steer the tab to about:blank after a failed load", map[string]any{
			"tool":          toolName,
			"requested_url": rawURL,
			"stranded_url":  stranded,
			"error":         abandonErr.Error(),
		})
	}

	// Appended to every message below when the abandon navigation did not
	// land, so the failure is visible to the agent reading the result and not
	// only in the operator's log.
	var stillParked string
	if abandonErr != nil {
		stillParked = fmt.Sprintf(
			" (WARNING: the tab could NOT be steered away from the page and may still hold its content: %s)",
			abandonErr,
		)
	}

	// Prefer the OBSERVED redirect chain over the stranded location. When a
	// redirect target merely HANGS, the browser never commits the document, so
	// Location still reports the previous page and cannot name the target at
	// all -- exactly the macOS link-local case that exposed this path. The
	// hop recorder saw the URL when the request was issued.
	//
	// Only a refusal counts here. That a name could not be looked up a second
	// time is not one, and why the page failed is the browser's to say, below.
	requested := hops.urls()
	if refusal := mgr.refusedHop(ctx, toolName, rawURL, append(requested, stranded)); refusal != "" {
		return refusal + stillParked
	}
	if status := hops.status(); status >= http.StatusBadRequest && isEmptyAnswer(loadErr) {
		return emptyErrorPageText(toolName, status) + stillParked
	}
	if isNameNotResolved(loadErr) {
		last := rawURL
		if len(requested) > 0 {
			last = requested[len(requested)-1]
		}
		return nameNotFoundText(toolName, targetHostForTool(last)) + stillParked
	}
	return fmt.Sprintf("%s: page load failed: %s%s", toolName, loadErr, stillParked)
}

// refusedHop returns the refusal of the first address that rawURL led to and
// that may not be opened, "" if there is none.
func (m *BrowserManager) refusedHop(ctx context.Context, toolName, rawURL string, addresses []string) string {
	for _, address := range addresses {
		if address == "" || address == rawURL || address == "about:blank" || isBrowserErrorPage(address) {
			continue
		}
		if err := m.checkAddress(ctx, address); security.IsBlockedAddress(err) {
			logger.WarnCF("browser", "a page that did not load had led to a refused address", map[string]any{
				"tool":          toolName,
				"requested_url": rawURL,
				"refused_url":   address,
			})
			return addressFailureText(toolName, address, err)
		}
	}
	return ""
}

// isEmptyAnswer reports whether the browser gave up on a page because the web server
// sent an error code and nothing else.
func isEmptyAnswer(loadErr error) bool {
	return errors.Is(loadErr, errBrowserErrorPage) ||
		browserLoadErrorIs(loadErr, "net::ERR_HTTP_RESPONSE_CODE_FAILURE")
}

func isNameNotResolved(loadErr error) bool {
	return browserLoadErrorIs(loadErr, "net::ERR_NAME_NOT_RESOLVED")
}

func browserLoadErrorIs(loadErr error, text string) bool {
	var failed *chromedp.LoadError
	return errors.As(loadErr, &failed) && failed.ErrorText == text
}

// runAbandonCDP runs one recovery request within the caller's bounded context.
// Tests can replace the transport to simulate a renderer that does not answer.
func (m *BrowserManager) runAbandonCDP(ctx context.Context, actions ...tabAction) error {
	if m == nil {
		return runTab(ctx, actions...)
	}
	m.mu.Lock()
	fn := m.abandonCDPFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, actions...)
	}
	return runTab(ctx, actions...)
}

// redirectHopRecorder records requested URLs before a navigation commits.
// A slow redirect may never commit a document, so reading the current location
// alone cannot identify the target. Without network events, the current-location
// check remains available.
//
// It also keeps the answer code of the last of these requests, and which page
// the tab shows, so that a page change that nobody asked for is noticed.
type redirectHopRecorder struct {
	mu      sync.Mutex
	seen    []string
	request network.RequestID
	code    int64
	failed  bool // the last of these requests failed
	// shown is the page that the tab shows since the recording began, "" if it
	// has not changed. pages holds what is known about each page on the way.
	shown cdp.LoaderID
	pages map[cdp.LoaderID]*pageOnTheWay
	moved bool // the load led to another place of the page that was there
	// dialog notices a dialog that holds up the load: one of the page that came,
	// or, with leaving, the question of the page before whether to leave it.
	dialog  dialogWatch
	leaving bool
}

// leaveQuestion returns the question whether to leave the page before, if this
// load raised it.
func (r *redirectHopRecorder) leaveQuestion() *PendingDialog {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leaving {
		return nil
	}
	return r.dialog.opened()
}

type pageOnTheWay struct {
	first string // the address before any redirect
	code  int64
}

// watchRedirectHops registers a hop recorder for the lifetime of tabCtx.
// listenTab's registration is scoped to the context it is given,
// so a per-navigation context (as both callers use) unregisters on its own.
func watchRedirectHops(tabCtx context.Context) *redirectHopRecorder {
	r := &redirectHopRecorder{pages: make(map[cdp.LoaderID]*pageOnTheWay), dialog: dialogWatch{ctx: tabCtx}}
	c := chromedp.FromContext(tabCtx)
	if c == nil || c.Target == nil {
		return r
	}
	// The main frame of a tab has the id of the tab. An embedded page is a
	// document too, but its destination says nothing about the page itself.
	mainFrame := cdp.FrameID(c.Target.TargetID)
	heldUp, holdUp := context.WithCancelCause(tabCtx)
	r.dialog = dialogWatch{ctx: heldUp}
	listenTab(tabCtx, func(ev any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request == nil || e.Type != network.ResourceTypeDocument || e.FrameID != mainFrame {
				return
			}
			r.seen = append(r.seen, e.Request.URL)
			r.request, r.code, r.failed = e.RequestID, 0, false
			if r.pages[e.LoaderID] == nil {
				r.pages[e.LoaderID] = &pageOnTheWay{first: e.Request.URL}
			}
		case *network.EventResponseReceived:
			if e.Response == nil {
				return
			}
			if r.request != "" && e.RequestID == r.request {
				r.code = e.Response.Status
			}
			if known := r.pages[e.LoaderID]; known != nil && e.Type == network.ResourceTypeDocument && e.FrameID == mainFrame {
				known.code = e.Response.Status
			}
		case *network.EventLoadingFailed:
			if e.RequestID == r.request {
				r.failed = true
			}
		case *page.EventJavascriptDialogOpening:
			if r.shown == "" && !r.moved {
				if e.Type != page.DialogTypeBeforeunload {
					return // an alert of the page before stops nothing
				}
				r.leaving = true
			}
			holdUp(&dialogOpenedError{PendingDialog{Type: string(e.Type), Message: e.Message}})
		case *page.EventNavigatedWithinDocument:
			// Without a request it is this load, to another place of the same page.
			if e.FrameID == mainFrame && r.request == "" {
				r.moved = true
			}
		case *page.EventFrameNavigated:
			if e.Frame.ID != mainFrame {
				return
			}
			r.shown = e.Frame.LoaderID
			if r.pages[r.shown] == nil {
				r.pages[r.shown] = &pageOnTheWay{first: e.Frame.URL}
			}
		}
	})
	return r
}

// waitForOther reports whether a load was ended by another page change, and waits
// until a page is there. After a form that was sent just before, that can be the
// form's page or the one asked for. A file or an empty answer also ends a load,
// but no other page is asked for then.
func (r *redirectHopRecorder) waitForOther(ctx context.Context) bool {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	began := time.Now()
	for {
		r.mu.Lock()
		others, there, failed := len(r.pages) > 1, r.shown != "", r.failed
		r.mu.Unlock()
		switch {
		case others && there:
			return true
		case others && failed, !others && time.Since(began) > otherPageGrace:
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
}

// otherPageGrace is how long after an aborted load the browser may take to name the
// page that aborted it.
const otherPageGrace = 200 * time.Millisecond

// document names the page that the tab shows.
func (r *redirectHopRecorder) document() cdp.LoaderID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shown
}

// statusOf returns the answer code of a page, 0 if no web server answered.
func (r *redirectHopRecorder) statusOf(document cdp.LoaderID) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if known := r.pages[document]; known != nil {
		return known.code
	}
	return 0
}

// overtaken reports whether the tab shows a page that was not opened with the
// address asked for: it is one of several, and began with another address.
func (r *redirectHopRecorder) overtaken(asked string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	shown := r.pages[r.shown]
	return shown != nil && len(r.pages) > 1 && !isSameAddress(shown.first, asked)
}

// isSameAddress compares two addresses in the way that a browser writes them.
// The part behind # does not count.
func isSameAddress(a, b string) bool {
	written := func(address string) string {
		u, err := url.Parse(address)
		if err != nil {
			return address
		}
		host := strings.ToLower(u.Hostname())
		if port := u.Port(); port != "" && (port != "80" || u.Scheme != "http") && (port != "443" || u.Scheme != "https") {
			host = net.JoinHostPort(host, port)
		}
		return u.Scheme + "://" + host + "/" + strings.TrimPrefix(u.EscapedPath(), "/") + "?" + u.RawQuery
	}
	return written(a) == written(b)
}

func (r *redirectHopRecorder) status() int64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.code
}

func (r *redirectHopRecorder) urls() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}
