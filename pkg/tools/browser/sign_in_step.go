package browser

// sign_in_step.go: a person does the second step of a sign-in from a card in the
// chat. They enter a code, or approve on another device. The call waits for them,
// so the turn goes on and the page stays open.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/runtime"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// maxAskedChars is how long the agent's words on the card can be.
	maxAskedChars = 500
	// signInLookInterval is the time between two looks at the page while the card
	// is open. signInLookTimeout is how long one of them may take.
	signInLookInterval = time.Second
	signInLookTimeout  = 3 * time.Second

	notChangedNote = "The person says it is done, but the page has not changed yet. Look at the page before you go on."
	notSeenNote    = "The person says it is done, but the page could not be read, so it is not known whether it has changed. " +
		"Look at the page before you go on."
)

// personAsk reads the option ask_person. asked is false without it. It goes with
// none of the options in others.
func personAsk(tool string, args map[string]any, others ...string) (words string, asked bool, refused *tools.ToolResult) {
	value := args["ask_person"]
	if value == nil {
		return "", false, nil
	}
	for _, other := range others {
		if refused := onlyOneOf(tool, args, "ask_person", other); refused != nil {
			return "", true, refused
		}
	}
	words, _ = value.(string)
	words = strings.TrimSpace(words)
	if n := utf8.RuneCountInString(words); n == 0 || n > maxAskedChars {
		return "", true, tools.ErrorResult(fmt.Sprintf("%s: ask_person must say what is needed, in 1 to %d characters. Nothing was done.",
			tool, maxAskedChars))
	}
	return words, true, nil
}

// signInStep is one question to a person. site is the page that asks.
type signInStep struct {
	tool  string
	ctx   context.Context
	res   ManagerResolver
	audit *browserAudit
	scope turnScope
	tab   context.Context
	site  string
	card  tools.SignInCard
}

// ask shows the card and waits until it has ended or a person has answered. look
// is asked about once a second; it returns why the card has to close, or "".
// After an error there is no card.
func (s *signInStep) ask(words string, field bool, look func() tools.SignInEnd) (tools.SignInAnswer, error) {
	cards, ok := s.res.(tools.SignInCards)
	if !ok {
		return tools.SignInAnswer{}, errors.New("the cards in the chat are not connected to this tool")
	}
	card, err := cards.OpenSignInCard(s.ctx, tools.SignInAsk{Site: s.site, Words: words, Field: field})
	if err != nil {
		return tools.SignInAnswer{}, err
	}
	s.card = card
	next := time.NewTicker(signInLookInterval)
	defer next.Stop()
	for {
		select {
		case answer := <-card.Answer():
			return answer, nil
		case <-next.C:
		}
		end := s.lookAtTab()
		if end == "" {
			end = look()
		}
		if end == "" {
			continue
		}
		if card.Close(end) != end {
			return <-card.Answer(), nil // it had ended before
		}
		return tools.NewSignInAnswer(end, 0, ""), nil
	}
}

// close ends the card, if there is one.
func (s *signInStep) close(end tools.SignInEnd) {
	if s.card != nil {
		s.card.Close(end)
	}
}

// lookAtTab keeps the tab open and says why the card has to close, whatever the
// page shows.
func (s *signInStep) lookAtTab() tools.SignInEnd {
	switch {
	case s.ctx.Err() != nil:
		return "" // the card ends by itself
	case closedInChrome(s.ctx, s.tab):
		return tools.SignInTabClosed
	case personTookWheel(s.ctx, s.scope.mgr, s.scope.key, s.scope.owner):
		return tools.SignInPersonDrives
	}
	s.scope.mgr.keepTabInUse(s.tab)
	return ""
}

// address is where the tab is now.
func (s *signInStep) address() string {
	_, address := refreshTabMeta(s.tab, signInLookTimeout)
	return pageResultAddress(s.tab, address)
}

// withoutCard is the result when nothing came of the card.
func (s *signInStep) withoutCard(answer tools.SignInAnswer) *tools.ToolResult {
	var text string
	switch answer.End {
	case tools.SignInCancelled, tools.SignInExpired:
		why := "the person closed the card"
		if answer.End == tools.SignInExpired {
			why = fmt.Sprintf("nobody answered the card within %.0f minutes", math.Ceil(answer.TimeToAnswer.Minutes()))
		}
		text = why + ", so nothing was entered. Say in your answer what the website still needs and that you can show the card " +
			"again, and end your turn. Never ask for the code in the chat. Ask again only after the person has written."
	case tools.SignInPersonWrote:
		text = "the person wrote a message instead of answering the card, so I closed it. Nothing was entered. " +
			"Their message follows."
	case tools.SignInStopped:
		text = "the turn was stopped, so nothing was entered."
	case tools.SignInPageChanged:
		text = fmt.Sprintf("the page has changed since the card was shown (now: %s), so nothing was entered. Look at the page.",
			s.address())
	case tools.SignInTabClosed:
		if isTurnTabSet(s.scope.sid) {
			return tools.ErrorResult(ownTabGoneMessage(s.tool, ""))
		}
		text = tabClosedMessage
	case tools.SignInPersonDrives:
		if held := controlledResult(s.ctx, s.scope.mgr, s.scope.key, s.scope.owner, s.tool, s.audit); held != nil {
			return held
		}
		text = personDrivingReason // they have given it back in the meantime
	case tools.SignInNobodyInRun, tools.SignInNobodyFromChannel:
		where := "in this run"
		if answer.End == tools.SignInNobodyFromChannel {
			where = "from this channel"
		}
		text = fmt.Sprintf("%s asks for a second step, and nobody can be asked %s. A person has to sign in once in a chat "+
			"with you in the web app. Do not try again; report this.", s.site, where)
	case tools.SignInAlreadyOpen:
		text = "a secure card of yours is still open in this chat, so there is no second one. Go on when it has been answered."
	default:
		text = fmt.Sprintf("the card in the chat ended without an answer (%s), so nothing was entered.", answer.End)
	}
	result := tools.ErrorResult(s.tool + ": " + text)
	result.DisplayCancelled = answer.StoppedByTurn()
	return result
}

// ---------------------------------------------------------------------------
// A code
// ---------------------------------------------------------------------------

// askedField is the field that a card belongs to: this one element, on this
// website.
type askedField struct {
	// ctx reaches the page of the field for as long as the page is there.
	ctx   context.Context
	tab   context.Context
	id    runtime.RemoteObjectID
	group string
	site  string
}

// keepField takes a handle on the element that outlives the call that found it.
func keepField(tab context.Context, el *foundElement) (*askedField, error) {
	a := &askedField{ctx: tab, tab: tab, group: fmt.Sprintf("omnipus-asked-%d", lookNumber.Add(1))}
	for page := el.page; page != nil; page = page.parent {
		if page.session != nil {
			a.ctx = page.session.ctx //nolint:fatcontext // The context of another page, not one built on the last.
			break
		}
	}
	if err := el.call(pageSiteJS, &a.site); err != nil {
		return nil, err
	}
	r, err := ask(el.ctx, runtime.CallFunctionOn, runtime.CallFunctionOnParams{
		FunctionDeclaration: `function() { return this; }`, ObjectID: el.id, ObjectGroup: a.group,
	})
	if err != nil {
		return nil, err
	}
	a.id, err = objectID(r.Result, r.ExceptionDetails)
	return a, err
}

// release gives the handle back.
func (a *askedField) release() {
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, signInLookTimeout)
		defer cancel()
		_ = runTab(ctx, newTabCommand(runtime.ReleaseObjectGroup, runtime.ReleaseObjectGroupParams{ObjectGroup: a.group}))
	}()
}

const askedFieldJS = `function() { return {here: this.isConnected, at: (` + pageSiteJS + `)()}; }`

// look reports with SignInPageChanged that the field is gone or its page is on
// another website. A page that doesn't answer is no news.
func (a *askedField) look(turn context.Context) tools.SignInEnd {
	ctx, cancel := context.WithTimeout(a.ctx, signInLookTimeout)
	defer cancel()
	defer context.AfterFunc(turn, cancel)()
	var now struct {
		Here bool   `json:"here"`
		At   string `json:"at"`
	}
	err := callOn(ctx, a.id, askedFieldJS, &now)
	if a.ctx.Err() != nil || isPageGone(err) || err == nil && (!now.Here || now.At != a.site) {
		return tools.SignInPageChanged
	}
	return ""
}

// errFieldChanged means that the field for which the person entered the code is
// not there any more. Nothing was typed.
var errFieldChanged = errors.New("the page has changed since the card was shown")

var errFieldLocked = errors.New("the field can't be edited right now (it is read-only or disabled), so nothing was typed")

// fillCodeJS writes the code if the page is still the right one. Check and
// filling are one step: no page can come in between. A field that is too short for
// the code is only emptied: it gets keys, so that the page can move on to the next
// field. The answer says what happened and never holds the code.
const fillCodeJS = `function(site, code, keys) {
  this.focus();
  if ((` + pageSiteJS + `)() !== site || !this.isConnected) { return 'changed'; }
  var tag = this.localName, kind = tag === 'textarea' ? HTMLTextAreaElement : HTMLInputElement;
  if (!(this instanceof kind)) { return 'other'; }
  if (this.readOnly || this.matches(':disabled')) { return 'locked'; }
  var field = this, write = Object.getOwnPropertyDescriptor(kind.prototype, 'value').set;
  function put(value) {
    write.call(field, value);
    field.dispatchEvent(new Event('input', {bubbles: true}));
  }
  if (keys || this.maxLength > 0 && code.length > this.maxLength) {
    if (this.value !== '') { put(''); }
    return this.isConnected ? 'keys' : 'changed';
  }
  put(code);
  this.dispatchEvent(new Event('change', {bubbles: true}));
  return 'filled';
}`

// plainCodeJS leaves out how a page may write a code: with spaces or hyphens, and
// in capitals. A page that changes only that takes the code as the same.
const plainCodeJS = `function(text) { return text.replace(/[\s\u2010-\u2015-]/g, '').toLowerCase(); }`

// heldCodeJS says whether the page has the code: 'right', 'empty' or 'other'. A code
// can also be spread over this field and the ones after it. When the field is gone, the
// page went on, unless it shows a new field of the same kind without the code: 'new'.
const heldCodeJS = `function(code) {` + domHelpersJS + `
  var plain = ` + plainCodeJS + `, all = plain(code), gone = this, field = this;
  function kind(el) { return [el.localName, el.type, el.name, el.maxLength, el.autocomplete].join(); }
  if (!this.isConnected) {
    field = null;
    eachElement(this.ownerDocument, function(el) {
      if (!field && kind(el) === kind(gone) && seen(el)) { field = el; }
    });
    if (!field) { return 'right'; }
  }
  var holds = plain(field.value);
  if (holds === all) { return 'right'; }
  if (holds !== '') {
    var fields = [...field.getRootNode().querySelectorAll('input:not([type=hidden])')];
    var spread = plain(fields.slice(fields.indexOf(field)).map(field => field.value).join(''));
    if (all.startsWith(holds) && spread.startsWith(all)) { return 'right'; }
  }
  if (field !== this) { return 'new'; }
  return holds === '' ? 'empty' : 'other';
}`

// fitsJoinedJS gets how many characters the code has as it was entered, and how
// many without spaces and hyphens. It says whether only the second fits: into the
// boxes from this field on, one character each, or into this field with its limit.
const fitsJoinedJS = `function(entered, joined) {` + domHelpersJS + boxRunJS + `
  var boxes = this.localName === 'input' ? boxRun(this).length : 0, limit = this.maxLength;
  function fits(count) { return boxes > 1 && boxes === count || limit > 0 && count <= limit; }
  return !fits(entered) && fits(joined);
}`

// check makes sure that the element is still the asked field. It returns the code
// as it goes into the page: as entered, or without spaces and hyphens if it only
// fits like that.
func (a *askedField) check(el *foundElement, code string) (string, error) {
	var same bool
	err := el.call(`function(asked) { return this === asked; }`, &same, a.id)
	if isPageGone(err) || isOtherPage(err) || err == nil && !same {
		return code, errFieldChanged
	}
	if err != nil {
		return code, err
	}
	joined := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' || r >= '\u2010' && r <= '\u2015' {
			return -1
		}
		return r
	}, code)
	if joined == code || joined == "" {
		return code, nil
	}
	var fits bool
	err = el.call(fitsJoinedJS, &fits, utf8.RuneCountInString(code), utf8.RuneCountInString(joined))
	if isPageGone(err) {
		return code, errFieldChanged
	}
	if err != nil || !fits {
		return code, err
	}
	return joined, nil
}

// fill puts the code into the element, which check has looked at, and returns how
// many characters went out. No error holds the code.
func (a *askedField) fill(el *foundElement, p *pointer, code string, slowly bool) (typed int, err error) {
	total := utf8.RuneCountInString(code)
	boxes, err := el.codeBoxes(total)
	if err != nil {
		return 0, err
	}
	if len(boxes) == 0 {
		typed, err = a.put(el, p, code, slowly)
	} else {
		typed, err = a.fillBoxes(el, boxes, p, code, slowly)
	}
	if err != nil {
		return typed, err
	}
	return typed, a.holds(el, code)
}

// boxRunJS finds the boxes of a code: from the first one on, the visible text fields
// of one size without visible words between them. Signs such as a hyphen are no words.
const boxRunJS = `
  function isTextField(el) {
    return el.localName === 'input' && /^(text|tel|number|password|search|email|url)$/.test(el.type);
  }
  function boxRun(first) {
    var run = [first], size = first.getBoundingClientRect();
    var walker = first.ownerDocument.createTreeWalker(first.getRootNode(), NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    walker.currentNode = first;
    for (var node = walker.nextNode(); node; node = walker.nextNode()) {
      if (node.nodeType === Node.TEXT_NODE) {
        var around = node.parentElement;
        if (!around || !/[\p{L}\p{N}]/u.test(node.data) || !seen(around)) { continue; }
        // Words for screen readers only stand in a box of one pixel.
        var place = around.getBoundingClientRect();
        if (place.width > 1 && place.height > 1) { break; }
      } else if (isTextField(node) && seen(node)) {
        var box = node.getBoundingClientRect();
        if (Math.abs(box.width - size.width) > 1 || Math.abs(box.height - size.height) > 1) { break; }
        run.push(node);
      }
    }
    return run;
  }
`

const codeBoxesJS = `function(count) {` + domHelpersJS + boxRunJS + `
  var run = count > 1 && this.localName === 'input' ? boxRun(this) : [];
  return {boxes: run.length === count ? run : []};
}`

// codeBoxes returns the boxes that begin with the element when there are exactly
// count of them, otherwise none.
func (el *foundElement) codeBoxes(count int) ([]runtime.RemoteObjectID, error) {
	found, err := callForObject(el.ctx, el.id, codeBoxesJS, count)
	if err != nil {
		return nil, err
	}
	return objectsIn(el.ctx, found, "boxes")
}

// codeError says all that the agent has to know about a code that is not in the page.
// The result adds the name of the tool and nothing else.
type codeError string

func (e codeError) Error() string { return string(e) }

// fillBoxes puts one character into each box and doesn't wait for the page to go on
// to the next one. The website is checked again for each.
func (a *askedField) fillBoxes(el *foundElement, boxes []runtime.RemoteObjectID, p *pointer, code string, slowly bool) (typed int, err error) {
	for i, char := range []rune(code) {
		box := *el
		box.id, box.sent = boxes[i], false
		n, err := a.put(&box, p, string(char), slowly)
		el.sent = el.sent || box.sent
		var madeUp codeError
		if i > 0 && (isPageGone(err) || errors.Is(err, errFieldChanged) || errors.Is(err, errFieldLocked) || errors.As(err, &madeUp)) {
			return i, codeError(fmt.Sprintf("the page changed after %d of %d characters of the code were entered. "+
				"Look at the page before you ask again", i, len(boxes)))
		}
		if err != nil {
			return i + n, err
		}
	}
	return len(boxes), nil
}

// put writes text into one element if its page is still the asked website, and
// returns how many characters went out.
func (a *askedField) put(el *foundElement, p *pointer, text string, slowly bool) (typed int, err error) {
	if err = p.mayGoOn(el.ctx); err != nil {
		var taken *wheelTakenError
		if errors.As(err, &taken) {
			err = errPersonTookWheel
		}
		return 0, err
	}
	if why := notFullyReal(a.tab, "Nothing was entered. "); why != "" {
		return 0, codeError(why)
	}

	// Some pages put another field in this place once it has the focus.
	if err = el.call(`function() { this.focus(); }`, nil); err != nil {
		if isPageGone(err) {
			err = errFieldChanged
		}
		return 0, err
	}
	var became string
	el.sent = true
	err = el.call(fillCodeJS, &became, a.site, text, slowly)
	total := utf8.RuneCountInString(text)
	switch {
	case errors.Is(err, context.Canceled):
		return total, err // the page opened a dialog when it had the code
	case isPageGone(err), isCDPTimeout(err):
		return 0, err
	case err != nil:
		// Not the page's own words: a page could repeat the code in them.
		return 0, errors.New("the page did not take the code. It is not known whether the field was filled")
	}
	switch became {
	case "filled":
		return total, nil
	case "keys":
		return el.typeKeys(text, p)
	}
	el.sent = false
	switch became {
	case "changed":
		return 0, errFieldChanged
	case "locked":
		return 0, errFieldLocked
	}
	return 0, errors.New("this is not a text field, so nothing was typed")
}

// holds looks at what the page made of the code. A page that is gone took it.
func (a *askedField) holds(el *foundElement, code string) error {
	var held string
	err := el.call(heldCodeJS, &held, code)
	switch {
	case isPageGone(err):
		return nil
	case errors.Is(err, context.Canceled), isCDPTimeout(err):
		return err
	case err != nil, held == "new":
		return codeError("the field could not be read afterwards. It is not known whether it holds the code")
	case held == "empty":
		return errors.New("the page emptied the field again")
	case held != "right":
		return codeError("the page changed what was entered, so the field does not hold the person's code. " +
			"Look at the page before you ask again")
	}
	return nil
}

// isOtherPage reports the browser's answer for two elements of different pages.
func isOtherPage(err error) bool {
	return err != nil && strings.Contains(err.Error(), "same JavaScript world")
}

// askForCode asks a person for a code and types it into the field.
func (t *TypeTool) askForCode(ctx context.Context, args map[string]any, words string) *tools.ToolResult {
	loc, err := parseLocatorArgs(t.Name(), args, false)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if loc.empty() {
		return tools.ErrorResult(t.Name() + ": name the field with selector, or role with name. Nothing was done.")
	}
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, key, owner, sid := scope.mgr, scope.key, scope.owner, scope.sid
	defer mgr.EnterCall()()
	if held := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); held != nil {
		return held
	}
	tab, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	field, refused := t.findAskedField(ctx, scope, tab, loc)
	if refused != nil {
		return refused
	}
	defer field.release()
	if why := notFullyReal(tab, "Nobody was asked. "); why != "" {
		return tools.ErrorResult(t.Name() + ": " + why)
	}

	step := &signInStep{
		tool: t.Name(), ctx: ctx, res: t.res, audit: &t.browserAudit, scope: scope, tab: tab, site: field.site,
	}
	// The person's screen waits for this, so it runs on every way out. The first
	// call of close counts.
	defer step.close(tools.SignInNotTyped)
	answer, err := step.ask(words, true, func() tools.SignInEnd { return field.look(ctx) })
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	if answer.End != tools.SignInAnswered {
		return step.withoutCard(answer)
	}
	if end := step.lookAtTab(); end != "" {
		step.close(end)
		return step.withoutCard(tools.NewSignInAnswer(end, 0, ""))
	}
	if end := field.look(ctx); end != "" {
		step.close(end)
		return step.withoutCard(tools.NewSignInAnswer(end, 0, ""))
	}

	// The lease was not held while the person was asked.
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()
	t.recordBrowserAction(ctx, key, owner, t.Name(), targetHostForTool(field.site))
	slowly, _ := args["slowly"].(bool)
	ff := &formFill{
		single: true, slowly: slowly, asked: field,
		recordRemember: t.rememberRecorder(ctx, scope, t.Name()),
		fields:         []*formField{{state: fieldNotTried, loc: loc, what: "ask_person", text: answer.Code()}},
	}
	result := t.fillIn(ctx, scope, tab, "", ff)
	f := ff.fields[0]
	result = f.remember.tell(result)
	if f.state == fieldFilled {
		step.close(tools.SignInAnswered)
		return result
	}
	var check *personCheckError
	if f.sent || errors.As(ff.stopped, &check) {
		return result // it says what is known, or that the browser was handed over
	}
	end := step.lookAtTab()
	if end == "" && errors.Is(ff.stopped, errFieldChanged) {
		end = tools.SignInPageChanged
	}
	if end == "" {
		end = field.look(ctx)
	}
	if end == "" {
		return result
	}
	step.close(end)
	return f.remember.tell(step.withoutCard(tools.NewSignInAnswer(end, 0, "")))
}

// findAskedField finds the field for the code. It has to be one that can take it
// now: nobody should be asked for nothing.
func (t *TypeTool) findAskedField(ctx context.Context, scope turnScope, tab context.Context, loc Locator) (
	field *askedField, refused *tools.ToolResult,
) {
	mgr, key, owner, sid := scope.mgr, scope.key, scope.owner, scope.sid
	c, done := startTabCall(mgr, ctx, tab, mgr.PageTimeout())
	defer done()
	err := onElement(c, t.Name(), loc, lookToAct, true, func(el *foundElement) error {
		s, err := el.state()
		if err != nil {
			return err
		}
		if err = refuseCheck(c.call, el); err != nil {
			return err
		}
		switch {
		case s.Kind != "text" || s.Rich:
			return fmt.Errorf("%s: this is not a text field, so nobody was asked", t.Name())
		case s.Locked:
			return fmt.Errorf("%s: the field can't be edited right now (it is read-only or disabled), so nobody was asked", t.Name())
		}
		field, err = keepField(tab, el)
		return err
	})
	if err == nil {
		return field, nil
	}
	if handed := handOverCheck(ctx, mgr, key, owner, sid, t.Name(), &t.browserAudit, err); handed != nil {
		return nil, handed
	}
	return nil, tools.ErrorResult(c.actionError(sid, t.Name(), loc, err))
}

// ---------------------------------------------------------------------------
// An approval on another device
// ---------------------------------------------------------------------------

// approval is the wait for a page that goes on after an approval.
type approval struct {
	tool  string
	scope turnScope
	turn  context.Context
	tab   context.Context
	loc   Locator
	gone  bool // the element has to go, not to come

	seen      bool   // the element was there
	unread    string // the embedded pages that the last look could not read
	onlyExact bool   // see stillThere
	from      string // the address at the start, without the part after #
	address   string // where the tab is now
	// result says how the page went on, nil as long as it hasn't.
	result map[string]any
	ticked rememberTick // the box that remembers this device
}

// look looks at the page once. It returns true when the page has gone on: the
// element is there, or gone, or the tab shows another page. A finalError is the
// message for a locator that can't be used.
func (a *approval) look() (bool, error) {
	c, done := startTabCall(a.scope.mgr, a.turn, a.tab, signInLookTimeout)
	defer done()
	if _, address := refreshTabMeta(c.call, signInLookTimeout); address != "" {
		a.address = address
	}
	page, _, _ := strings.Cut(a.address, "#")
	if a.from == "" {
		a.from = page
	}
	moved := page != a.from

	met, err := a.lookForElement(c)
	if met || err != nil && !moved {
		return met, err
	}
	if moved {
		a.result = map[string]any{"moved_on": true}
	}
	return moved, nil
}

func (a *approval) lookForElement(c tabCall) (bool, error) {
	kind, err := validateLocator(a.tool, a.loc)
	if err != nil {
		return false, &finalError{err}
	}
	l := &lookup{
		tool: a.tool, loc: a.loc, want: lookToWait, started: time.Now(),
		pages: newPageFrames(c), awake: map[cdp.FrameID]bool{},
	}
	defer l.pages.close()
	if kind == locatorKindCSS {
		if l.query, err = cssQuery(a.tool, a.loc); err != nil {
			return false, &finalError{err}
		}
	}
	if l.query.Selector != "" {
		if _, err = l.checkSelector(); err != nil {
			return false, err
		}
	}
	all, err := l.look(kind)
	var final *finalError
	a.unread = notLookedInto(l.pages.embedded)
	if a.gone && a.seen && a.unread == "" && errors.As(err, &final) && len(l.pages.fitting(a.loc.Frame)) == 0 {
		// The embedded page is gone, and with it the element.
		a.result = map[string]any{"gone": true}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if a.gone {
		var there bool
		there, a.onlyExact = l.stillThere(all, a.onlyExact)
		a.seen = a.seen || there
		if a.unread = notLookedInto(l.searched); there || a.unread != "" {
			return false, nil // it can be in the part that did not answer
		}
		a.result = map[string]any{"gone": true}
		return true, nil
	}
	found, err := l.pick(all)
	if found == nil || err != nil {
		return false, err
	}
	a.result = found.els[0].addPlace(map[string]any{"found": true, "matches": found.total})
	return true, nil
}

// askForApproval asks a person to approve the sign-in on another device and waits
// until the page goes on or they say that it is done.
func (t *WaitTool) askForApproval(ctx context.Context, loc Locator, state, words string) *tools.ToolResult {
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, sid := scope.mgr, scope.sid
	defer mgr.EnterCall()()
	if held := controlledResult(ctx, mgr, scope.key, scope.owner, t.Name(), &t.browserAudit); held != nil {
		return held
	}
	tab, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}

	a := &approval{tool: t.Name(), scope: scope, turn: ctx, tab: tab, loc: loc, gone: state == waitGoneFor}
	site, met, err := a.start()
	if err != nil {
		c, done := startTabCall(mgr, ctx, tab, signInLookTimeout)
		defer done()
		return tools.ErrorResult(readError(c, sid, t.Name(), loc, err, true))
	}
	if met {
		if a.gone {
			return a.done("It was not on the page when I looked first, so no card was shown. Read the page if you did not expect that.")
		}
		return a.done("It was already there, so no card was shown.")
	}
	if why := notFullyReal(tab, "Nobody was asked. "); why != "" {
		return tools.ErrorResult(t.Name() + ": " + why)
	}

	if refused := a.tickRemember(t.rememberRecorder(ctx, scope, t.Name())); refused != nil {
		return refused
	}
	result := t.waitForApproval(a, site, words)
	return a.ticked.tell(result)
}

// waitForApproval shows the card and waits until the person or the page has answered.
func (t *WaitTool) waitForApproval(a *approval, site, words string) *tools.ToolResult {
	ctx := a.turn
	step := &signInStep{
		tool: t.Name(), ctx: ctx, res: t.res, audit: &t.browserAudit, scope: a.scope, tab: a.tab, site: site,
	}
	defer step.close(tools.SignInNotTyped)
	answer, err := step.ask(words, false, func() tools.SignInEnd {
		// A look that fails is no news: the page may be loading.
		if met, lookErr := a.look(); met && lookErr == nil {
			return tools.SignInMovedOn
		}
		return ""
	})
	switch {
	case err != nil:
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	case answer.End == tools.SignInMovedOn:
		return a.done(a.movedOnNote())
	case answer.End != tools.SignInAnswered:
		return step.withoutCard(answer)
	}
	if end := step.lookAtTab(); end != "" {
		step.close(end)
		return step.withoutCard(tools.NewSignInAnswer(end, 0, ""))
	}
	movedOn, err := a.look()
	switch {
	case err != nil:
		a.result = map[string]any{}
		return a.done(notSeenNote)
	case movedOn:
		return a.done(a.movedOnNote())
	}
	what := "found"
	if a.gone {
		what = "gone"
	}
	a.result = map[string]any{what: false}
	if a.unread != "" {
		return a.done(notChangedNote + " " + a.unread + ".")
	}
	return a.done(notChangedNote)
}

// start is the first look, before anybody is asked. site is the page that asks.
func (a *approval) start() (site string, met bool, err error) {
	if met, err = a.look(); err != nil || met {
		var final *finalError
		if errors.As(err, &final) {
			err = final.err
		}
		return "", met, err
	}
	ctx, cancel := context.WithTimeout(a.tab, signInLookTimeout)
	defer cancel()
	defer context.AfterFunc(a.turn, cancel)()
	site, _, err = siteOf(ctx)
	return site, false, err
}

// movedOnNote never says that the sign-in was approved: a page also goes on when
// it was refused or took too long.
func (a *approval) movedOnNote() string {
	return fmt.Sprintf("The page has moved on (now: %s). That does not say whether the approval was given or denied. "+
		"Read the page.", pageResultAddress(a.tab, a.address))
}

// done is the result of a wait that is over.
func (a *approval) done(note string) *tools.ToolResult {
	a.result["note"] = note
	a.ticked.addTo(a.result)
	a.ticked = rememberTick{} // told
	return jsonResult(a.result)
}
