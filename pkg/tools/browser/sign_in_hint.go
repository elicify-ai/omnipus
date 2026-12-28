package browser

// sign_in_hint.go: the line behind a result that names the next call when the page
// asks for a sign-in. It is built from the kind of the fields and the address of the
// page, never from its words.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// hintStart begins every line of Omnipus behind a result.
	hintStart = "Note from Omnipus, not from the page: "

	// maxShortPage is how many visible characters a page has at most that may only
	// be waiting for the person.
	maxShortPage = 1000
	// minCodeBoxes is how many fields in a row are the boxes of a code, whatever its
	// length.
	minCodeBoxes = 4
	// hintEmbeddedTime is the time that all embedded pages together get to answer
	// after the main page has. A call that reads the page never waits longer for the line.
	hintEmbeddedTime = 200 * time.Millisecond

	// loadHint is for an agent that doesn't have the tool of the line yet.
	loadHint = " Load a tool you don't have yet with ToolSearch."

	loginHint = "this page has a password field for %[1]s. If your task needs this sign-in, do it now: fill the form with " +
		"browser_type and saved_login. If no login is stored, or the page has just refused it, call request_secret with " +
		"website \"%[1]s\" at once and say why in purpose. That card is the question to the person, also if your " +
		"instructions say to ask before signing in. Never ask for a password in the chat." + loadHint
	loginWithoutCardHint = "this page has a password field for %s. If your task needs this sign-in, fill the form with " +
		"browser_type and saved_login. If that is refused, its message says what to do." + loadHint
	codeHint = "this page asks for a one-time code. Call browser_type with ask_person and name the field, with several " +
		"boxes the first one. The person enters the code on a card, and Omnipus puts it into the page. If the page has " +
		"just refused a code, do the same again at once and say so on the card. Never ask for a code in the chat, with " +
		"AskUserQuestion or with request_secret." + loadHint
	shortPageHint = "if the page says that nobody is signed in and doesn't show what the person asked for, open the " +
		"website's sign-in page and sign in, without asking first; otherwise don't sign in. If it waits for the person, for " +
		"example for an approval on their phone: tick a box about remembering this device, if there is one, then call " +
		"browser_wait with ask_person (say what to do, with any number shown), a text from the page and state \"gone\". They " +
		"see a card, and you go on when the page does. If it asks for a code: browser_type with ask_person." + loadHint

	keepSignInHint = " Once you are signed in, offer to keep the sign-in with browser_login."
	codeDoneHint   = "the code is in the page."
	untickedHint   = " Boxes not ticked yet are listed in \"unticked\". If one is about remembering this device or staying " +
		"signed in, tick it now; Omnipus always does this, so don't ask."
	afterCodeHint = " Then press the page's button. Don't read the code back, repeat it or save it in memory." + keepSignInHint
	approvalHint  = "if the page now offers to remember this device or to stay signed in, accept it; Omnipus always does " +
		"this, so don't ask." + keepSignInHint
)

// pageReaders are the calls after which an agent decides what to do on a page.
var pageReaders = map[string]bool{
	"browser_snapshot": true, "browser_get_text": true, "browser_evaluate": true, "browser_screenshot": true,
}

// readsPage reports whether the call showed the page itself to the agent, and not
// its messages or requests.
func (call *browserCall) readsPage() bool {
	source, _ := call.args["source"].(string)
	return pageReaders[call.tool] && (source == "" || source == sourcePage) && call.args["request"] == nil
}

// signInHint returns the line for the result of a call that has just ended, "" for
// none.
func signInHint(ctx context.Context, call *browserCall, result *tools.ToolResult) string {
	if result.IsError || !call.readsPage() || result.CutText != nil && result.CutText.Cut {
		return ""
	}
	mgr, key, owner := call.scope.mgr, call.scope.key, call.scope.owner
	if personTookWheel(ctx, mgr, key, owner) {
		return ""
	}
	tab, err := mgr.activeTabContext(call.scope.sid)
	if err != nil || hasMadeUpContent(tab) {
		return "" // an error means that no page is open
	}
	asks, err := lookForSignIn(ctx, mgr, tab)
	if err != nil {
		logger.WarnCF("browser", "Could not look whether the page asks for a sign-in", map[string]any{
			"tool": call.tool, "agent_id": tools.ToolAgentID(ctx), "error": err.Error(),
		})
		return ""
	}
	if asks.leftOut > 0 {
		logger.DebugCF("browser", "Embedded pages did not say in time whether they ask for a sign-in", map[string]any{
			"tool": call.tool, "agent_id": tools.ToolAgentID(ctx), "pages": asks.leftOut,
		})
	}
	if personTookWheel(ctx, mgr, key, owner) {
		return ""
	}
	nobody := tools.NobodyForSignIn(ctx) != ""
	switch {
	case asks.passwordAt != "":
		access, err := loginAccess(call.scope.res)
		if nobody || err != nil || !access.MayAskForLogin(ctx) {
			return hintStart + fmt.Sprintf(loginWithoutCardHint, asks.passwordAt)
		}
		return hintStart + fmt.Sprintf(loginHint, asks.passwordAt)
	case nobody:
		return ""
	case asks.code:
		return hintStart + codeHint
	case asks.leftOut == 0 && asks.fields <= 1 && asks.chars <= maxShortPage:
		return hintStart + shortPageHint
	}
	return ""
}

// signInAsks is what a tab asks for, its embedded pages included.
type signInAsks struct {
	passwordAt string // the website of the first page with a password field
	code       bool
	fields     int
	chars      int
	// leftOut counts the embedded pages that nothing is known about.
	leftOut int
}

// add puts what comes later in the tab behind what is there.
func (a *signInAsks) add(later signInAsks) {
	if a.passwordAt == "" {
		a.passwordAt = later.passwordAt
	}
	a.code = a.code || later.code
	a.fields += later.fields
	a.chars += later.chars
	a.leftOut += later.leftOut
}

func lookForSignIn(ctx context.Context, mgr *BrowserManager, tab context.Context) (signInAsks, error) {
	defer mgr.EnterCall()()
	c, done := startTabCall(mgr, ctx, tab, embeddedPageTimeout+checkTimeout)
	defer done()
	pages := newPageFrames(c)
	defer pages.close()
	main, err := pages.lookAtMain()
	if err != nil {
		return signInAsks{}, err
	}
	pages.main = main
	asks, err := main.asksForSignIn(c.call)
	if err != nil || asks.passwordAt != "" {
		return asks, err
	}

	if t := chromedp.FromContext(tab); t != nil && t.Target != nil {
		for _, fs := range attachedFrames.ofTab(t.Target) {
			if fs.unanswered.Load() {
				pages.silent[fs.key.frame] = noAnswer
			}
		}
	}
	limit, cancel := context.WithTimeout(c.call, hintEmbeddedTime)
	defer cancel()
	var asked atomic.Int32
	asks.add(pages.askInside(limit, main, &asked))
	pages.keep(main)
	return asks, nil
}

// askInside asks the pages in a page, all at the same time, and the pages in them.
func (p *pageFrames) askInside(limit context.Context, around *pageFrame, asked *atomic.Int32) signInAsks {
	parts := make([]signInAsks, len(around.children))
	var wg sync.WaitGroup
	for i, f := range around.children {
		wg.Go(func() { parts[i] = p.askEmbedded(limit, f, asked) })
	}
	wg.Wait()
	var all signInAsks // in document order
	for _, part := range parts {
		all.add(part)
	}
	return all
}

func (p *pageFrames) askEmbedded(limit context.Context, f *pageFrame, asked *atomic.Int32) signInAsks {
	if f.depth > maxEmbeddedDepth || asked.Add(1) > maxEmbeddedPages {
		return signInAsks{leftOut: 1}
	}
	var asks signInAsks
	err := p.connect(f, limit)
	if err == nil {
		err = f.read(limit)
	}
	if err == nil {
		asks, err = f.asksForSignIn(limit)
	}
	if err != nil {
		p.failed(f, err, limit)
		f.children = nil
		if limit.Err() != nil || errors.Is(err, context.DeadlineExceeded) { // the question has a timer of its own
			f.awaitAnswer()
			f.session = nil // the end of the call has nothing to ask it
		}
		return signInAsks{leftOut: 1}
	}
	asks.add(p.askInside(limit, f, asked))
	return asks
}

// awaitAnswer marks the page that was asked last: this one, or the one around it when
// this one is not attached itself.
func (f *pageFrame) awaitAnswer() {
	for ; f != nil; f = f.parent {
		if f.session != nil {
			f.session.awaitAnswer(f.group)
			return
		}
	}
}

// asksForSignIn asks one page.
func (f *pageFrame) asksForSignIn(limit context.Context) (signInAsks, error) {
	ctx, cancel := within(limit, f.ctx)
	defer cancel()
	var found signInFields
	if err := callOn(ctx, f.doc, signInFieldsJS, &found, minCodeBoxes, maxShortPage); err != nil {
		return signInAsks{}, err
	}
	asks := signInAsks{code: found.asksForCode(), fields: found.Fields, chars: found.Chars}
	if site, ok := asSite(found.At); ok && found.Password {
		asks.passwordAt = site
	}
	return asks, nil
}

// signInFields is what one page has for a sign-in.
type signInFields struct {
	Password bool `json:"password"`
	Code     bool `json:"code"`
	Boxes    bool `json:"boxes"`
	// Fields counts the visible text fields.
	Fields int `json:"fields"`
	// Chars counts the visible characters. The count stops above maxShortPage.
	Chars int    `json:"chars"`
	At    string `json:"at"`
}

func (f signInFields) asksForCode() bool { return f.Code || f.Boxes }

// signInFieldsJS runs on the document of a page. A field for a one-time code is not
// one for a password, whatever its type. The boxes of a code are empty or show one
// sign each. Fields with a longer placeholder, such as "City" or "MM/YY", are a form.
const signInFieldsJS = `function(minBoxes, maxChars) {` + domHelpersJS + boxRunJS + `
  var found = {password: false, code: false, boxes: false, fields: 0, chars: 0, at: (` + pageSiteJS + `)()};
  var inRun = new Set();
  eachElement(this, function(el) {
    if (isTextField(el) || el.localName === 'textarea') {
      if (!seen(el)) { return; }
      found.fields++;
      var filledWith = (el.getAttribute('autocomplete') || '').toLowerCase().split(/\s+/);
      if (filledWith.indexOf('one-time-code') >= 0) { found.code = true; }
      else if (el.type === 'password') { found.password = true; }
      if (el.localName === 'input' && !inRun.has(el)) {
        var run = boxRun(el);
        run.forEach(function(box) { inRun.add(box); });
        var form = run.some(function(box) { return (box.getAttribute('placeholder') || '').trim().length > 1; });
        found.boxes = found.boxes || run.length >= minBoxes && !form;
      }
      return;
    }
    if (found.chars > maxChars) { return; }
    var own = '';
    el.childNodes.forEach(function(node) { if (node.nodeType === Node.TEXT_NODE) { own += node.data; } });
    own = own.replace(/\s+/g, ' ').trim();
    if (own !== '' && seen(el)) { found.chars += own.length; }
  });
  return found;
}`

// eachWithFields visits the pages of the tab, the main page first, until visit has
// seen enough.
func (p *pageFrames) eachWithFields(visit func(found signInFields) (enough bool)) error {
	for _, page := range append([]*pageFrame{p.main}, p.embedded...) {
		if page.notLookedInto != "" {
			continue
		}
		var found signInFields
		err := callOn(page.ctx, page.doc, signInFieldsJS, &found, minCodeBoxes, maxShortPage)
		if page.parent != nil && isPageGone(err) {
			continue
		}
		if err != nil {
			return err
		}
		if visit(found) {
			return nil
		}
	}
	return nil
}

const (
	maxUnticked     = 5
	maxUntickedName = 80
)

// untickedJS runs on the field of a code. It names the visible boxes of its form that
// are not ticked. A page can hide the box itself and show only its label.
const untickedJS = `function(most) {` + domHelpersJS + `
  var names = [];
  if (!this.isConnected) { return names; }
  eachElement(this.form || this.getRootNode(), function(el) {
    var own = el.localName === 'input' && el.type === 'checkbox';
    if (names.length === most || !own && !/^(checkbox|switch)$/.test(el.getAttribute('role') || '')) { return; }
    if (own ? el.checked : el.getAttribute('aria-checked') === 'true') { return; }
    var labels = Array.prototype.slice.call(el.labels || []);
    if (el.matches(':disabled') || !seen(el) && !labels.some(seen)) { return; }
    names.push(el.getAttribute('aria-label') || labels.map(function(l) { return l.innerText; }).join(' ') ||
      (own ? '' : el.innerText) || el.title || el.name || 'without a name');
  });
  return names;
}`

var brackets = strings.NewReplacer("[", " ", "]", " ")

// unticked returns the names on one line each and without square brackets: they are
// words of the page and must not look like the end of its contents.
func (el *foundElement) unticked() ([]string, error) {
	var names []string
	if err := el.call(untickedJS, &names, maxUnticked); err != nil {
		return nil, err
	}
	for i, name := range names {
		names[i] = shorten(onOneLine(brackets.Replace(name)), maxUntickedName)
	}
	return names, nil
}
