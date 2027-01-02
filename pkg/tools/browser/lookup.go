package browser

// lookup.go: the search for the element that the agent names. Every tool that
// names an element goes through findElements or onElement.
//
// The main page, open web components and all visible embedded pages are
// searched together. A tool that acts needs exactly one visible match; with
// several it does nothing and lists them.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	// elementAbsentTimeout is how long a tool looks for an element that isn't
	// there. Content often comes late.
	elementAbsentTimeout = 8 * time.Second
	// refusalMargin is how much earlier the search for an action ends, so that the
	// whole refusal comes within elementAbsentTimeout.
	refusalMargin = 500 * time.Millisecond
	// maxListedMatches is how many matches a refusal describes.
	maxListedMatches = 10
	// maxCheckedMatches is how many matches a refusal checks for being in view, and
	// matchCheckTime how long that may take.
	maxCheckedMatches = 50
	matchCheckTime    = 2 * time.Second
)

// ---------------------------------------------------------------------------
// The element that was found
// ---------------------------------------------------------------------------

// foundElement is one element of a page.
type foundElement struct {
	// ctx reaches the page that the element is in and ends with the tool call.
	// The commands for the element go there, never to the tab.
	ctx  context.Context
	id   runtime.RemoteObjectID
	page *pageFrame
	// place says where the element is, "" in the main page.
	place string

	loc Locator
	// hitTest is what the check before the action found at the element's middle.
	hitTest string
	// sent is set before the first input goes out. From then on nobody may look
	// for the element again and repeat the action.
	sent bool
}

// addPlace puts the place of the element into the result of a tool.
func (el *foundElement) addPlace(result map[string]any) map[string]any {
	if el.place != "" {
		result["in"] = el.place
	}
	return result
}

// call runs a function with the element as its "this".
func (el *foundElement) call(function string, res any, args ...any) error {
	return callOn(el.ctx, el.id, function, res, args...)
}

// name is the element in the messages of chromedp. byObject does the search:
// chromedp.Click(el.name(), el.byObject()).
func (el *foundElement) name() chromedp.CSS { return chromedp.CSS(el.loc.String()) }

// byObject makes a chromedp query use this element instead of searching for it.
func (el *foundElement) byObject() chromedp.QueryOption {
	return chromedp.ByFunc(func(ctx context.Context, t *chromedp.Target, _ *chromedp.Node) ([]cdp.NodeID, error) {
		r, err := cdp.Call(ctx, t, dom.RequestNode, dom.RequestNodeParams{ObjectID: el.id})
		if err != nil {
			if isPageGone(err) {
				return nil, &elementGoneError{}
			}
			return nil, err
		}
		if r.NodeID == 0 {
			return nil, &elementGoneError{}
		}
		return []cdp.NodeID{r.NodeID}, nil
	})
}

// elementGoneError means that the page removed the element after it was found.
type elementGoneError struct{}

func (*elementGoneError) Error() string { return "the element is no longer on the page" }

// As makes chromedp stop at once. It repeats a query on every other error until
// its context ends.
func (*elementGoneError) As(target any) bool {
	e, ok := target.(**cdproto.Error)
	if ok {
		*e = &cdproto.Error{Message: "DOM Error while querying"}
	}
	return ok
}

// ---------------------------------------------------------------------------
// Looking for an element
// ---------------------------------------------------------------------------

// lookFor says what a tool needs from a search.
type lookFor int

const (
	// lookToAct: exactly one visible element.
	lookToAct lookFor = iota
	// lookToRead: all visible matches, or the hidden ones when no other is
	// there.
	lookToRead
	// lookToWait: any number of visible elements.
	lookToWait
	// lookForField: exactly one, and it may be hidden. Sites often hide their
	// file fields.
	lookForField
)

// foundElements is the result of a search.
type foundElements struct {
	// els holds the elements, at most maxFoundElements of them.
	els []*foundElement
	// total is how many elements match.
	total int
	// all holds the matches in the order that index counts.
	all []match
}

// maxFoundElements is how many matches a tool gets to read.
const maxFoundElements = 1000

// lookup is the search of one tool call.
type lookup struct {
	tool string
	loc  Locator
	want lookFor
	// limit is how long an absent element is looked for.
	limit time.Duration

	started time.Time
	query   findQuery
	pages   *pageFrames
	// searched holds the pages of the last look that finished.
	searched []*pageFrame
	// awake holds the embedded pages that have answered a search by role.
	awake map[cdp.FrameID]bool
	// matching is how many elements fit, unseen how many more are there but not
	// visible, hidden how many are hidden from assistive technology.
	matching, unseen, hidden int
}

// fieldsOf returns which fields a tool may name by their label, and whether the
// tool works on nothing else.
func fieldsOf(tool string) (selector string, only bool) {
	switch tool {
	case "browser_select_option":
		return "select", true
	case "browser_upload_file":
		return "input[type=file]", true
	case "browser_press_key":
		return "input:not([type=hidden]):not([type=submit]):not([type=button]):not([type=reset]):not([type=image])," +
			"select,textarea,[contenteditable]:not([contenteditable=false])", false
	}
	return "", false
}

// findElements looks for the elements that a locator names. done must run when
// the tool no longer needs the elements.
//
// An error is a complete message for the agent, except when the main page did
// not answer: then it is the error of the call's context.
func findElements(c tabCall, tool string, loc Locator, want lookFor, limit time.Duration) (
	found *foundElements, done func(), err error,
) {
	kind, err := validateLocator(tool, loc)
	if err != nil {
		return nil, func() {}, err
	}
	stop := func() {}
	if want == lookToAct || want == lookForField {
		limit -= refusalMargin
	} else {
		// A main page that never answers must not hold up a read until the call
		// is over. The elements that are found can be used longer than that.
		call, cancel := context.WithCancelCause(c.call)
		timer := time.AfterFunc(limit+embeddedPageTimeout, func() { cancel(context.DeadlineExceeded) })
		defer timer.Stop()
		c.call, stop = call, func() { cancel(context.Canceled) }
	}
	if end, ok := c.call.Deadline(); ok {
		// A search that is still running when the call ends can't say that the
		// element is missing.
		limit = min(limit, time.Until(end)-refusalMargin)
	}
	l := &lookup{
		tool: tool, loc: loc, want: want, limit: limit, started: time.Now(),
		pages: newPageFrames(c), awake: map[cdp.FrameID]bool{},
	}
	if kind == locatorKindCSS {
		if l.query, err = cssQuery(tool, loc); err != nil {
			stop()
			return nil, func() {}, err
		}
	}
	done = func() { l.pages.close(); stop() }
	found, err = l.run(kind)
	if err != nil {
		if errors.Is(err, context.Canceled) && c.call.Err() != nil {
			err = context.Cause(c.call) // the time of a read can be over
		}
		done()
		return nil, func() {}, err
	}
	return found, done, nil
}

// cssQuery turns a selector, a text or both into the query for a page.
func cssQuery(tool string, loc Locator) (findQuery, error) {
	scope, needle, exact, isText, err := parseTextPseudo(loc.Selector)
	if err != nil {
		return findQuery{}, fmt.Errorf("%s: %w", tool, err)
	}
	if !isText {
		scope = loc.Selector
	}
	if loc.Text != "" {
		needle, exact, isText = loc.Text, false, true
	}
	if scope == "*" {
		scope = ""
	}
	if isText && strings.TrimSpace(needle) == "" {
		return findQuery{}, fmt.Errorf("%s: empty text to match", tool)
	}
	if len(needle) > maxTextSelectorInputLen || len(scope) > maxTextSelectorInputLen {
		return findQuery{}, fmt.Errorf("%s: the locator exceeds the %d-byte limit", tool, maxTextSelectorInputLen)
	}
	q := findQuery{Selector: scope, Text: needle, Exact: exact}
	if q.Selector == "" && q.Text == "" {
		q.Selector = "*"
	}
	if isText {
		q.Fields, _ = fieldsOf(tool)
	}
	return q, nil
}

func (l *lookup) run(kind locatorKind) (*foundElements, error) {
	checked := l.query.Selector == ""
	var last error
	for {
		began := time.Now()
		var all []match
		var err error
		if !checked {
			checked, err = l.checkSelector()
		}
		if err == nil {
			all, err = l.look(kind)
		}
		var final *finalError
		switch {
		case errors.As(err, &final):
			return nil, final.err
		case l.pages.call.Err() != nil:
			return nil, context.Cause(l.pages.call)
		case err != nil:
			last = err
		default:
			last = nil
			found, err := l.pick(all)
			if isPageGone(err) {
				last = err
			} else if found != nil || err != nil {
				return found, err
			}
		}
		left := l.limit - time.Since(l.started)
		if l.want == lookToAct || l.want == lookForField {
			// A look that the limit cuts short would name pages as not looked into
			// that have answered every time.
			left -= textResolvePollInterval + time.Since(began)
		}
		if left <= 0 {
			break
		}
		select {
		case <-l.pages.call.Done():
			return nil, context.Cause(l.pages.call)
		case <-time.After(min(textResolvePollInterval, left)):
		}
	}
	if last != nil {
		return nil, fmt.Errorf("%s: element %s could not be looked for: %w", l.tool, l.loc, last)
	}
	return nil, l.notFound(kind)
}

// finalError ends a search: looking again would not change the answer.
type finalError struct{ err error }

func (e *finalError) Error() string { return e.err.Error() }

// checkSelector refuses a selector that the browser can't read, before any page is
// searched for it.
func (l *lookup) checkSelector() (bool, error) {
	ok, err := readableSelector(l.pages.call, fmt.Sprintf("omnipus-look-%d", lookNumber.Add(1)), l.query.Selector)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, &finalError{fmt.Errorf("%s: the browser can't read the selector %s. Use text, or role with name; "+
			":has-text(\"…\") works only at the end.", l.tool, l.loc.Selector)}
	}
	return true, nil
}

// look searches all pages once and returns the matches in document order.
func (l *lookup) look(kind locatorKind) ([]match, error) {
	if err := l.pages.look(); err != nil {
		return nil, err
	}
	pages, err := l.pages.choose(l.tool, l.loc.Frame)
	if err != nil {
		wait := min(embeddedPageTimeout, l.limit/2)
		if len(l.pages.fitting(l.loc.Frame)) == 0 && time.Since(l.started) < wait {
			return nil, err // it may still be on its way
		}
		return nil, &finalError{err}
	}

	until := max(l.limit, embeddedPageTimeout)
	if l.want == lookToRead || l.want == lookToWait {
		until = l.limit + embeddedPageTimeout // the last look starts at the limit
	}
	last := l.started.Add(until)
	if over, ok := l.pages.call.Deadline(); ok && over.Add(-refusalMargin/2).Before(last) {
		last = over.Add(-refusalMargin / 2) // before the call ends
	}
	end, cancel := context.WithDeadline(l.pages.call, last)
	defer cancel()
	var mu sync.Mutex // protects found, hidden and mainErr
	found := make(map[*pageFrame]*pageMatches, len(pages))
	hidden := 0
	var mainErr error
	search := func(f *pageFrame, asleep bool) {
		ctx, cancel := l.timeFor(f, end)
		defer cancel()
		var m *pageMatches
		var n int
		var err error
		if asleep {
			err = f.showInTab(ctx)
		}
		switch {
		case err != nil:
		case kind == locatorKindRoleName:
			m, n, err = f.searchRole(ctx, l.loc.Role, l.loc.Name)
		default:
			m, err = f.search(ctx, l.query)
		}
		if err != nil && f.parent != nil {
			l.pages.failed(f, err, ctx)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			mainErr = err
			return
		}
		found[f], l.awake[f.id] = m, true
		hidden += n
	}

	var ready, asleep []*pageFrame
	for _, f := range pages {
		switch {
		case f.notLookedInto != "":
		case kind == locatorKindRoleName && f.session != nil && !f.inView && !l.awake[f.id]:
			asleep = append(asleep, f)
		default:
			ready = append(ready, f)
		}
	}
	atOnce(ready, func(f *pageFrame) { search(f, false) })
	// Only one place of the tab can be in view, so these take turns.
	for _, f := range asleep {
		search(f, true)
	}
	if mainErr != nil {
		return nil, mainErr
	}
	l.searched, l.hidden = pages, hidden
	return inOrder(l.pages.main, found), nil
}

// timeFor returns the context for a search in one page. The main page has the
// time of the whole call: while a dialog is open it can't answer.
func (l *lookup) timeFor(f *pageFrame, end context.Context) (context.Context, context.CancelFunc) {
	if f.parent == nil {
		return f.ctx, func() {}
	}
	limit, cancelLimit := context.WithTimeout(end, embeddedPageTimeout)
	ctx, cancel := within(limit, f.ctx)
	return ctx, func() { cancel(); cancelLimit() }
}

// fitting leaves out the matches that the tool doesn't want.
func (l *lookup) fitting(all []match) []match {
	with := func(fact int) []match {
		var some []match
		for _, m := range all {
			if m.is(fact) {
				some = append(some, m)
			}
		}
		return some
	}
	if _, only := fieldsOf(l.tool); only && l.query.Fields != "" {
		if fields := with(matchField); len(fields) > 0 {
			all = fields
		}
	}
	visible := with(matchVisible)
	l.unseen = len(all) - len(visible)
	if len(visible) > 0 || l.want == lookToAct || l.want == lookToWait {
		all = visible
	}
	// "Pay" means the button that says Pay, also when another says Payment.
	if exact := with(matchExact); len(exact) > 0 {
		all = exact
	}
	return all
}

// pick chooses from the matches. It returns nothing when there is no match yet.
func (l *lookup) pick(all []match) (*foundElements, error) {
	all = l.fitting(all)
	l.matching = len(all)
	if len(all) == 0 {
		return nil, nil //nolint:nilnil // No match yet is no error: the caller looks again.
	}
	if len(all) == 2 && l.loc.Index == nil {
		var err error
		if all, err = l.fieldOfLabel(all); err != nil {
			return nil, err
		}
	}
	res := &foundElements{total: len(all), all: all}
	if i := l.loc.Index; i != nil {
		if *i >= len(all) {
			if l.want == lookToWait {
				return nil, nil //nolint:nilnil // it can still come
			}
			return nil, l.noSuchIndex()
		}
		all = all[*i : *i+1]
	} else if len(all) > 1 && (l.want == lookToAct || l.want == lookForField) {
		return nil, l.severalMatches(all)
	}
	if l.want == lookToWait {
		all = all[:1]
	}
	all = all[:min(len(all), maxFoundElements)]

	res.els = make([]*foundElement, len(all))
	errs := make([]error, len(all))
	at := make([]int, len(all))
	for i := range at {
		at[i] = i
	}
	atOnce(at, func(i int) { res.els[i], errs[i] = l.element(all[i]) })
	return res, errors.Join(errs...)
}

// fieldOfLabel leaves out a label next to the field that it belongs to, for the
// tools that fill in fields: the browser finds both by the name of the field.
func (l *lookup) fieldOfLabel(two []match) ([]match, error) {
	if l.tool != "browser_type" && l.tool != "browser_select_option" ||
		l.loc.Name == "" || two[0].in != two[1].in {
		return two, nil
	}
	in, at := two[0].in, -1
	err := callOn(in.page.ctx, in.found, `function(...two) {
  var els = this.els;
  return two.findIndex(function(at, i) {
    var el = els[at], other = els[two[1 - i]];
    return el.matches('input,select,textarea') &&
      Array.prototype.some.call(el.labels || [], function(l) { return l.contains(other); });
  });
}`, &at, two[0].at, two[1].at)
	if err != nil || at < 0 {
		return two, err
	}
	return two[at : at+1], nil
}

func (l *lookup) element(m match) (*foundElement, error) {
	page := m.in.page
	id, err := m.object(page.ctx)
	if err != nil {
		return nil, err
	}
	var component string
	err = callOn(page.ctx, id, `function() {
  var host = this.getRootNode().host;
  return host ? '<' + host.localName + '>' : '';
}`, &component)
	if err != nil {
		return nil, err
	}
	return &foundElement{ctx: page.ctx, id: id, page: page, place: placeOf(page, component), loc: l.loc}, nil
}

// ---------------------------------------------------------------------------
// What the agent is told when there is no single match
// ---------------------------------------------------------------------------

// count writes a number with its noun: "1 element", "3 elements".
func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (l *lookup) severalMatches(all []match) error {
	return fmt.Errorf("%s: %d elements match %s, nothing was done: %s. Add index, or narrow the locator.",
		l.tool, len(all), l.loc, listMatches(all, indexesOf(len(all))))
}

// indexesOf returns the numbers from 0 to n-1.
func indexesOf(n int) []int {
	numbers := make([]int, n)
	for i := range numbers {
		numbers[i] = i
	}
	return numbers
}

// listMatches describes the matches at the places in at, each with its index.
func listMatches(all []match, at []int) string {
	shown := at[:min(len(at), maxListedMatches)]
	lines := make([]string, len(shown))
	atOnce(indexesOf(len(shown)), func(i int) {
		m := all[shown[i]]
		lines[i] = fmt.Sprintf("%d. %s", shown[i], m.describe(m.in.page.ctx))
	})
	list := strings.Join(lines, "; ")
	if more := len(at) - len(shown); more > 0 {
		list += fmt.Sprintf("; and %d more", more)
	}
	return list
}

// inView lists the matches whose middle is in the visible part and not covered, ""
// when there is none. The one at the place refused is left out, and so is a match
// that can't be checked.
func (f *foundElements) inView(refused int) string {
	checked := f.all[:min(len(f.all), maxCheckedMatches)]
	fits := make([]bool, len(checked))
	limit, cancel := context.WithTimeout(context.Background(), matchCheckTime)
	defer cancel()
	atOnce(indexesOf(len(checked)), func(i int) {
		m := checked[i]
		ctx, stop := within(limit, m.in.page.ctx)
		defer stop()
		id, err := m.object(ctx)
		if err != nil {
			return
		}
		p, err := (&foundElement{ctx: ctx, id: id, page: m.in.page}).probe(true, true)
		fits[i] = err == nil && p.Visible && p.Hit != hitOutside && p.Hit != hitOccluded
	})
	var at []int
	for i, fit := range fits {
		if fit && i != refused {
			at = append(at, i)
		}
	}
	return listMatches(f.all, at)
}

func (l *lookup) noSuchIndex() error {
	if l.matching == 1 {
		return fmt.Errorf("%s: index %d does not exist: 1 element matches, only 0 is possible.", l.tool, *l.loc.Index)
	}
	return fmt.Errorf("%s: index %d does not exist: %d elements match, 0 to %d are possible.",
		l.tool, *l.loc.Index, l.matching, l.matching-1)
}

// notFound says what was looked for and where, and never claims more.
func (l *lookup) notFound(kind locatorKind) error {
	switch {
	case l.matching > 0 && l.loc.Index != nil:
		return l.noSuchIndex()
	case l.unseen > 0 && l.want == lookToWait:
		return stillHiddenErr(l.tool, displayLocator(l.loc))
	case l.unseen > 0 && currentActionabilityGate() == ActionabilityGateVisibleOnly:
		return visibleOnlyErr(l.tool, displayLocator(l.loc))
	case l.unseen > 0:
		noteGateFailure(CondVisible)
		return &ErrNotActionable{
			Tool: l.tool, Display: displayLocator(l.loc), Failed: CondVisible,
			Detail: "the element is present but has no rendered box",
		}
	}

	ctx, cancel := context.WithTimeout(l.pages.call, time.Second)
	defer cancel()
	var mu sync.Mutex
	closed, hidden, embedded := 0, l.hidden, 0
	var looked []*pageFrame
	for _, f := range l.searched {
		if f.notLookedInto == "" {
			looked = append(looked, f)
			if f.parent != nil {
				embedded++
			}
		}
	}
	atOnce(looked, func(f *pageFrame) {
		pageCtx, cancel := within(ctx, f.ctx)
		defer cancel()
		c, h := f.countClosed(pageCtx), 0
		if kind == locatorKindRoleName && l.hidden == 0 {
			h = f.countHidden(pageCtx, l.loc.Role, l.loc.Name)
		}
		mu.Lock()
		defer mu.Unlock()
		closed += c
		hidden += h
	})

	var text string
	switch {
	case closed > 0:
		text = fmt.Sprintf("%s was not found. This page has %s that can't be looked into. "+
			"Take a screenshot and click at a point (x, y).", l.loc, count(closed, "closed web component"))
	default:
		text = fmt.Sprintf("element %s not found after %s s, %s.", l.loc, seconds(time.Since(l.started)), l.where(embedded))
	}
	if hidden > 0 {
		verb := "are"
		if hidden == 1 {
			verb = "is"
		}
		text += fmt.Sprintf(" %s with this role or name %s hidden from assistive technology (aria-hidden, display:none "+
			"or a decorative container); only a selector can reach them.", count(hidden, "element"), verb)
	}
	if missed := notLookedInto(l.searched); missed != "" {
		text += " " + missed + "."
	}
	return fmt.Errorf("%s: %s", l.tool, text)
}

// where says which pages were searched.
func (l *lookup) where(embedded int) string {
	switch {
	case l.loc.Frame == "":
		return fmt.Sprintf("neither in the page nor in its %s and open web components", count(embedded, "embedded page"))
	case len(l.searched) == 1 && l.searched[0].parent == nil:
		return "neither in the main page nor in its open web components. Its embedded pages were left out (frame)"
	case embedded == 1:
		return fmt.Sprintf("neither in the %s nor in its open web components", l.searched[0].in())
	default:
		return fmt.Sprintf("because the embedded page %q could not be read", l.loc.Frame)
	}
}

// stillHiddenErr ends a wait for an element that is there but not visible.
func stillHiddenErr(tool, display string) error {
	return fmt.Errorf("%s: element %q is on the page but did not become visible within the wait "+
		"budget — the check measured it hidden right now (no rendered box, display:none, "+
		"visibility:hidden, or equivalent), so a visibility wait cannot succeed while it stays hidden; "+
		"use browser_get_text, which reads DOM presence rather than visibility, when you only need "+
		"the element's content or to confirm it exists", tool, display)
}

func seconds(d time.Duration) string {
	return strconv.FormatFloat(math.Round(d.Seconds()*10)/10, 'f', -1, 64)
}

// ---------------------------------------------------------------------------
// Acting on the element
// ---------------------------------------------------------------------------

// onElement finds the one element that a locator names, waits until it can take
// the action and runs act on it.
//
// A page can replace the element at any moment, and an embedded page can move
// away with everything in it. As long as act has not set sent, the element is
// then looked for again. After that the action may have arrived, and nothing is
// repeated.
//
// gate runs the check for an action that needs a spot on the screen
// (waitElementActionable) first. An action that doesn't need one calls
// waitElementReady in act instead. Hidden-element tools skip both.
func onElement(c tabCall, tool string, loc Locator, want lookFor, gate bool,
	act func(el *foundElement) error,
) error {
	started := time.Now()
	for {
		found, done, err := findElements(c, tool, loc, want, elementAbsentTimeout)
		if errors.Is(err, context.DeadlineExceeded) {
			return &TabNotAnsweringError{Tool: tool, Display: displayLocator(loc)}
		}
		if err != nil {
			return err
		}
		el := found.els[0]
		if gate {
			var outcome gateOutcome
			outcome, err = waitElementActionable(el, tool)
			el.hitTest = outcome.HitTest
		}
		if err == nil {
			err = act(el)
		}
		// During a drag the error can be about the other end, which has a search of
		// its own.
		var refused *ErrNotActionable
		if errors.As(err, &refused) && refused.outside == el && loc.Index != nil {
			refused.inView = found.inView(*loc.Index)
		}
		done()
		switch {
		case !isPageGone(err):
			return err
		case el.sent:
			return notKnownErr(tool, "the action", err)
		}
		if c.call.Err() != nil {
			return c.call.Err()
		}
		if time.Since(started) >= elementAbsentTimeout {
			return fmt.Errorf("%s: element %s was found, but the page kept replacing it for %s s. Nothing was done.",
				tool, loc, seconds(time.Since(started)))
		}
	}
}

// dialogBehind returns the dialog that made the call run out of time, or nil. It
// counts when it is open in the tab that the call started on. The page may have
// answered at first: a dialog can open while the tool waits for the element.
func (c tabCall) dialogBehind(sessionID string, err error) *PendingDialog {
	var silent *TabNotAnsweringError
	var waited *ErrNotActionable
	if isCDPTimeout(err) || errors.As(err, &silent) || c.call.Err() != nil && errors.As(err, &waited) {
		return c.mgr.PendingDialogOnTab(sessionID, c.tab)
	}
	return nil
}

// actionError turns the error of onElement into the message for the agent.
func (c tabCall) actionError(sessionID, tool string, loc Locator, err error) string {
	if dlg := c.dialogBehind(sessionID, err); dlg != nil {
		return dialogBlockedError(tool, dlg).Error()
	}
	var silent *TabNotAnsweringError
	if errors.As(err, &silent) {
		if missing := nextPageMissing(c.tab, tool); missing != nil {
			return missing.Error()
		}
	}
	var unclear *notKnownError
	if errors.As(err, &unclear) {
		return unclear.Error()
	}
	if translated, ok := postGateErr(err, tool, displayLocator(loc)); ok {
		return translated.Error()
	}
	if text := err.Error(); strings.HasPrefix(text, tool+":") {
		return text
	}
	return fmt.Sprintf("%s: element %s: %s", tool, loc, err)
}

// readError is actionError for a tool that only looks at the page. When the page
// didn't answer, the tab that the call started on is asked why. visible says
// that the tool wanted the element to be visible.
func readError(c tabCall, sessionID, tool string, loc Locator, err error, visible bool) string {
	if dlg := c.dialogBehind(sessionID, err); dlg != nil {
		return dialogBlockedError(tool, dlg).Error()
	}
	if isCDPTimeout(err) {
		if missing := nextPageMissing(c.tab, tool); missing != nil {
			return missing.Error()
		}
		_, _, _, isText, _ := parseTextPseudo(loc.Selector)
		if loc.Selector != "" && loc.Text == "" && loc.Frame == "" && !isText {
			if why, ok := elementAwareTimeout(c.mgr, sessionID, tool, err, loc.Selector, displayLocator(loc), visible,
				c.tab, c.turn); ok {
				return why.Error()
			}
		}
		return stuckTabError(c.mgr, sessionID, c.tab, tool).Error()
	}
	if text := err.Error(); strings.HasPrefix(text, tool+":") {
		return text
	}
	return fmt.Sprintf("%s: element %s: %s", tool, loc, err)
}

// notKnownError means that an input went out and nobody can say whether the page
// got it.
type notKnownError struct {
	tool, action string
	cause        error
}

func (e *notKnownError) Error() string {
	return fmt.Sprintf("%s: %s was sent, but it is not known whether it arrived (%s). "+
		"Look at the page before you repeat it.", e.tool, e.action, e.cause)
}

func (e *notKnownError) Unwrap() error { return e.cause }

// notKnownErr is for an action that went out without an answer. An error that
// already says so stays as it is.
func notKnownErr(tool, action string, err error) error {
	var said *notKnownError
	if errors.As(err, &said) {
		return err
	}
	return &notKnownError{tool: tool, action: action, cause: err}
}

// pressEvents are what a page sees of a click. A page can stop some of them
// before anybody else sees them, and one is enough.
var pressEvents = []string{"pointerdown", "mousedown", "pointerup", "mouseup", "click"}

// arrival says what became of an input.
type arrival struct {
	// Seen is true when the page of the element got the input.
	Seen bool `json:"seen"`
	// Other names the element that got a press instead, "" when the element got it.
	Other string `json:"other"`
	// Replaced is true when the element was no longer in the page then. Other can
	// be its successor, so the click may have done what it should.
	Replaced bool `json:"replaced"`
}

// deliver sends an input to the element and returns nil only when the page of
// the element got it. The browser confirms an input also when the page changed a
// moment before and nothing was there to take it. Such an input is not repeated:
// the new page may have got it.
//
// A press must also reach the element itself: something can move over it between
// the check and the press.
//
// events are what the page sees of the input.
func (el *foundElement) deliver(tool, action string, events []string, send func() error) error {
	arrived, err := el.watchFor(events)
	if err != nil {
		return err
	}
	el.sent = true
	cause := errors.New("the page changed at the same moment")
	if sendErr := send(); sendErr != nil {
		if !isPageGone(sendErr) {
			return sendErr
		}
		// A page that leaves on the press is gone before the release.
		cause = sendErr
	}
	got, err := arrived()
	switch {
	case got.Other != "" && got.Replaced:
		return notKnownErr(tool, action, fmt.Errorf("the page replaced the element at the same moment, and %s got it", got.Other))
	case got.Other != "":
		noteGateFailure(CondHitTestable)
		return &ErrNotActionable{
			Failed:  CondHitTestable,
			Display: displayLocator(el.loc),
			Detail:  fmt.Sprintf("covered by %s, which got %s instead", got.Other, action),
			Tool:    tool,
		}
	case got.Seen:
		return nil
	case err != nil:
		return err
	}
	return notKnownErr(tool, action, cause)
}

// watchInputJS runs on the element and listens for the events in its page. For a
// press it also looks at who gets it. Something around the element counts as the
// element only when the press is still within it: an element can let a press
// through, but it can also have moved away.
const watchInputJS = `function(events) {
  var el = this, doc = el.ownerDocument, win = doc.defaultView, watch = {asked: false};` + belongsJS + namedJS + `
  function other(e) {
    var to = e.composedPath()[0];
    if (belongs(el, to)) { return ''; }
    for (var n = el; n; n = n.assignedSlot || n.parentNode || n.host) {
      if (n !== to) { continue; }
      var r = el.getBoundingClientRect();
      if (e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom) { return ''; }
      break;
    }
    return named(to);
  }
  watch.seen = new Promise(function(done) {
    function saw(e) {
      if (!e.isTrusted) { return; }
      stop();
      var press = e.type === 'pointerdown' || e.type === 'mousedown';
      done({seen: true, other: press ? other(e) : '', replaced: !el.isConnected});
    }
    function stop() { events.forEach(function(n) { win.removeEventListener(n, saw, true); }); }
    watch.stop = function() { stop(); return {seen: win.document === doc, other: ''}; };
    events.forEach(function(n) { win.addEventListener(n, saw, true); });
  });
  return watch;
}`

// watchFor makes the page of the element listen for the events. The returned
// function runs after the input and says what became of it.
//
// The page got it when it saw one of the events, also when it went away because
// of the input: its answer was on the way before that. It got it as well when it
// is still there, because then it was there all the time; a page can hide an
// event from everybody else.
//
// A page sends its answers in order. So when a later question has failed and the
// first answer is missing, the page went away without having seen the input.
func (el *foundElement) watchFor(events []string) (arrived func() (arrival, error), err error) {
	watch, err := callForObject(el.ctx, el.id, watchInputJS, events)
	if err != nil {
		return nil, err
	}
	answerOf := func(function string) <-chan arrival {
		answer := make(chan arrival, 1)
		go func() {
			var a arrival
			if err := callOn(el.ctx, watch, function, &a); err != nil {
				a = arrival{}
			}
			answer <- a
		}()
		return answer
	}
	seen := answerOf(`function() { this.asked = true; return this.seen; }`)
	for asked := false; !asked; {
		if err := callOn(el.ctx, watch, `function() { return this.asked; }`, &asked); err != nil {
			return nil, err
		}
	}

	return func() (arrival, error) {
		select {
		case a := <-seen:
			if a.Seen {
				return a, nil
			}
			seen = nil
		default:
		}
		there := answerOf(`function() { return this.stop(); }`)
		var last arrival
		var late <-chan time.Time
		for seen != nil {
			select {
			case a := <-seen:
				if a.Seen {
					return a, nil
				}
				seen = nil
			case last = <-there:
				// The two answers are read by different goroutines.
				there, late = nil, time.After(answerGrace)
			case <-late:
				return last, nil
			case <-el.ctx.Done():
				// An open dialog holds up every answer of the page.
				select {
				case a := <-seen:
					if a.Seen {
						return a, nil
					}
				default:
				}
				return arrival{}, el.ctx.Err()
			}
		}
		if there != nil {
			select {
			case last = <-there:
			case <-el.ctx.Done():
				return arrival{}, el.ctx.Err()
			}
		}
		return last, nil
	}, nil
}

// answerGrace is the time for an answer that the browser has sent to be read.
const answerGrace = 200 * time.Millisecond

// restingPollInterval and restingReadings define when an element rests: four
// equal readings, 40 ms apart.
const (
	restingPollInterval = 40 * time.Millisecond
	restingReadings     = 4
)

// restingPoint scrolls the element into view, waits until it no longer moves
// and returns the point in its middle. The point is in the coordinates of
// el.ctx, where the mouse events go.
func (el *foundElement) restingPoint() (x, y float64, err error) {
	if _, err := ask(el.ctx, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{ObjectID: el.id}); err != nil {
		return 0, 0, err
	}
	equal := 0
	for {
		r, err := ask(el.ctx, dom.GetContentQuads, dom.GetContentQuadsParams{ObjectID: el.id})
		if err != nil {
			return 0, 0, err
		}
		nx, ny, ok := middleOf(r.Quads)
		if !ok {
			return 0, 0, chromedp.ErrNotVisible
		}
		if equal > 0 && nx == x && ny == y {
			equal++
		} else {
			equal = 1
		}
		if x, y = nx, ny; equal == restingReadings {
			return x, y, nil
		}
		select {
		case <-el.ctx.Done():
			return 0, 0, el.ctx.Err()
		case <-time.After(restingPollInterval):
		}
	}
}

// middleOf returns the middle of the first box with an area.
func middleOf(quads []dom.Quad) (x, y float64, ok bool) {
	for _, q := range quads {
		if len(q) != 8 {
			continue
		}
		area := 0.0
		for i := 0; i < 8; i += 2 {
			j := (i + 2) % 8
			area += q[i]*q[j+1] - q[j]*q[i+1]
		}
		if math.Abs(area) < 1 {
			continue
		}
		return (q[0] + q[2] + q[4] + q[6]) / 4, (q[1] + q[3] + q[5] + q[7]) / 4, true
	}
	return 0, 0, false
}
