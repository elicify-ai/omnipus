package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Hovering, dragging and scrolling elements.

type HoverTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *HoverTool) Name() string                 { return "browser_hover" }
func (t *HoverTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *HoverTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *HoverTool) Parameters() map[string]any {
	props := elementParams()
	props["scroll"] = map[string]any{"type": "string", "enum": scrollDirections}
	props["amount"] = map[string]any{"type": "integer"}
	return map[string]any{"type": "object", "properties": props}
}

func (t *HoverTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	loc, err := parseLocatorArgs(t.Name(), args, true)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	scroll, scrolls, refused := parseScrollCall(t.Name(), args, loc)
	if refused != nil {
		return refused
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfChatTab(ctx, mgr, sid))

	sessionCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	c, cancel := startTabCall(mgr, ctx, sessionCtx, mgr.PageTimeout())
	defer cancel()

	result := map[string]any{"success": true}
	if !loc.empty() {
		result["selector"] = displayLocator(loc)
	}
	taken := never // one movement ends as a whole
	if scrolls {
		taken = mgr.personActsAfter(sid)
	}
	sent, action := false, "the movement of the pointer"
	if scrolls {
		run := scrollRun{scrollCall: scroll, tool: t.Name(), loc: loc, taken: taken, result: result}
		err = run.run(c)
		sent, action = run.sent, "the scrolling"
	} else {
		err = onElement(c, t.Name(), loc, lookToAct, true, func(el *foundElement) error {
			if checkErr := refuseCheck(c.call, el); checkErr != nil {
				return checkErr
			}
			x, y, pointErr := el.restingPoint()
			if pointErr != nil {
				return pointErr
			}
			if viewErr := el.checkInView(t.Name()); viewErr != nil {
				return viewErr
			}
			el.addPlace(result)
			result["x"], result["y"] = x, y
			if goOnErr := goOn(el.ctx, taken); goOnErr != nil {
				return goOnErr
			}
			// mouseMoved ONLY. No mousePressed, no mouseReleased: a hover that
			// clicks is indistinguishable from a click the agent did not ask
			// for, and on a delete button that is unrecoverable.
			el.sent, sent = true, true
			return runTab(el.ctx, mouseCommand(input.DispatchMouseEventParams{
				Type: chromedp.MouseMoved, X: x, Y: y, Buttons: c.mouse(sid).people(),
			}))
		})
	}
	if err != nil {
		if stopped := stoppedByPerson(t.Name(), err); stopped != nil {
			return stopped
		}
		if handedOver := handOverCheck(ctx, mgr, key, owner, sid, t.Name(), &t.browserAudit, err); handedOver != nil {
			return handedOver
		}
		return tools.ErrorResult(c.inputError(sid, t.Name(), action, loc, sent, err))
	}
	return jsonResult(result)
}

// ---------------------------------------------------------------------------
// Scrolling
// ---------------------------------------------------------------------------

const (
	// scrollParts is into how many parts a long way is divided at most. The wheel
	// is asked between them.
	scrollParts = 40
	// scrollSettle is how long a page gets to load more after the last part,
	// before the result says where the end is.
	scrollSettle = 50 * time.Millisecond
)

// scrollDirections are the values of the option scroll.
var scrollDirections = []string{"up", "down", "left", "right", "top", "bottom", "into_view"}

// scrollCall is what one call of browser_hover with scroll asks for.
type scrollCall struct {
	direction string
	amount    int // 0: one visible height
}

// parseScrollCall reads the options. ok is false for a call without scroll.
func parseScrollCall(tool string, args map[string]any, loc Locator) (s scrollCall, ok bool, refused *tools.ToolResult) {
	amount, hasAmount, err := wholeNumber(tool, args, "amount")
	if err != nil {
		return s, false, tools.ErrorResult(err.Error())
	}
	if args["scroll"] == nil {
		if hasAmount {
			return s, false, tools.ErrorResult(tool + ": amount needs scroll. Nothing was done.")
		}
		return s, false, nil
	}
	direction, _ := args["scroll"].(string)
	switch {
	case !slices.Contains(scrollDirections, direction):
		return s, false, noSuchOption(tool, fmt.Sprint(args["scroll"]), scrollDirections)
	case hasAmount && slices.Contains([]string{"top", "bottom", "into_view"}, direction):
		return s, false, optionsExclude(tool, "amount", fmt.Sprintf("scroll %q", direction))
	case hasAmount && amount < 1:
		return s, false, tools.ErrorResult(tool + ": amount must be at least 1. Nothing was done.")
	case direction == "into_view" && loc.empty():
		return s, false, tools.ErrorResult(tool + `: scroll "into_view" needs a selector, text, or role with name.`)
	}
	return scrollCall{direction: direction, amount: amount}, true, nil
}

// scrollJS runs on a document or an element. It scrolls by a distance and
// returns where the box is then. The body of a page stands for the page.
const scrollJS = `function(dx, dy) {
  var doc = this.nodeType === 9 ? this : this.ownerDocument;
  var page = this === doc || this === doc.body || this === doc.documentElement;
  var box = page ? doc.scrollingElement || doc.documentElement : this;
  var style = doc.defaultView.getComputedStyle(page ? doc.documentElement : box);
  var scrolls = /^(auto|scroll|overlay)$/;
  if (dx || dy) { box.scrollBy({left: dx, top: dy, behavior: 'instant'}); }
  // The page takes the overflow of its body when <html> has none of its own.
  if (page && doc.body && style.overflowX === 'visible' && style.overflowY === 'visible') {
    style = doc.defaultView.getComputedStyle(doc.body);
  }
  var fixed = /^(hidden|clip)$/;
  return {can: page || scrolls.test(style.overflowX) || scrolls.test(style.overflowY), rtl: style.direction === 'rtl',
    moves: (box.scrollWidth > box.clientWidth + 1 && !fixed.test(style.overflowX)) ||
      (box.scrollHeight > box.clientHeight + 1 && !fixed.test(style.overflowY)),
    x: box.scrollLeft, y: box.scrollTop, width: box.scrollWidth, height: box.scrollHeight,
    seenWidth: box.clientWidth, seenHeight: box.clientHeight};
}`

// scrollState is what scrollJS returns.
type scrollState struct {
	Can bool `json:"can"`
	// Moves: there is more than what can be seen, and a person could scroll to it.
	Moves bool `json:"moves"`
	// RTL: the box is written from right to left, and X counts from 0 downwards.
	RTL        bool    `json:"rtl"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	SeenWidth  float64 `json:"seenWidth"`
	SeenHeight float64 `json:"seenHeight"`
}

// scrollRun is one call at work.
type scrollRun struct {
	scrollCall
	tool  string
	loc   Locator
	taken func() bool
	// sent is set when the page is scrolled for the first time.
	sent bool
	// result collects what the agent should know.
	result map[string]any
}

func (s *scrollRun) run(c tabCall) error {
	if s.loc.empty() {
		_, page, done, err := openPage(c, s.tool, s.loc.Frame)
		if err != nil {
			return err
		}
		defer done()
		if page.parent != nil {
			s.result["in"] = page.in()
		}
		return s.scrollPage(page)
	}
	return onElement(c, s.tool, s.loc, lookToAct, false, func(el *foundElement) error {
		el.addPlace(s.result)
		act := func() error { return s.scroll(el.ctx, el.id) }
		if s.direction == "into_view" {
			act = func() error { return s.intoView(el) }
		}
		err := act()
		el.sent = s.sent
		return err
	})
}

// innerScrollerJS runs on an element and returns the innermost box around it
// that can scroll in the direction, or the document when there is none.
const innerScrollerJS = `function(sideways) {
  var win = this.ownerDocument.defaultView, scrolls = /^(auto|scroll|overlay)$/;
  for (var el = this; el && el.nodeType === 1; el = el.parentElement || el.getRootNode().host) {
    if (el === el.ownerDocument.body || el === el.ownerDocument.documentElement) { break; }
    var style = win.getComputedStyle(el);
    if (sideways ? el.scrollWidth > el.clientWidth + 1 && scrolls.test(style.overflowX)
                 : el.scrollHeight > el.clientHeight + 1 && scrolls.test(style.overflowY)) { return el; }
  }
  return this.ownerDocument;
}`

// boxNameJS names a box as a selector does, "" for a document.
const boxNameJS = `function() {
  if (this.nodeType === 9) { return ''; }
  return this.localName + (this.id ? '#' + this.id : this.classList.length ? '.' + this.classList[0] : '');
}`

// scrollPage scrolls a page. Where the page itself stands still and only a box in
// it scrolls, as in many web apps, it scrolls the innermost box in the middle of
// the visible part, like the mouse wheel does there.
func (s *scrollRun) scrollPage(page *pageFrame) error {
	var now scrollState
	if err := callOn(page.ctx, page.doc, scrollJS, &now, 0, 0); err != nil {
		return err
	}
	if now.Moves {
		return s.scroll(page.ctx, page.doc)
	}
	var view position
	if err := callOn(page.ctx, page.doc, viewSizeJS, &view); err != nil {
		return err
	}
	el, err := elementAt(page, position{X: view.X / 2, Y: view.Y / 2})
	if err != nil {
		return err
	}
	at, id := el.page, el.id
	for {
		box, err := callForObject(at.ctx, id, innerScrollerJS, s.sideways())
		if err != nil {
			return err
		}
		var name string
		if err := callOn(at.ctx, box, boxNameJS, &name); err != nil {
			return err
		}
		if name == "" && at != page {
			if err := callOn(at.ctx, box, scrollJS, &now, 0, 0); err != nil {
				return err
			}
			if now.Moves {
				name = "page"
			}
		}
		if name != "" {
			s.result["box"] = name
			if in := at.in(); in != "" {
				s.result["in"] = in
			}
			return s.scroll(at.ctx, box)
		}
		if at == page {
			return s.scroll(page.ctx, page.doc) // nothing scrolls here
		}
		at, id = at.parent, at.owner
	}
}

func (s *scrollRun) sideways() bool { return s.direction == "left" || s.direction == "right" }

// axis returns the position, the full size and the visible size in the direction
// of the call.
func (s *scrollRun) axis(at scrollState) (position, full, seen float64) {
	if s.sideways() {
		return at.X, at.Width, at.SeenWidth
	}
	return at.Y, at.Height, at.SeenHeight
}

// scroll moves a box, or the page when box is its document.
func (s *scrollRun) scroll(ctx context.Context, box runtime.RemoteObjectID) error {
	var now scrollState
	if err := callOn(ctx, box, scrollJS, &now, 0, 0); err != nil {
		return err
	}
	if !now.Can {
		return fmt.Errorf("%s: %s can't be scrolled.", s.tool, s.loc)
	}
	start, full, seen := s.axis(now)
	way := now.SeenHeight
	switch {
	case s.amount > 0:
		way = float64(s.amount)
	case s.direction == "top":
		way = start
	case s.direction == "bottom":
		// The end as it is now. A page that loads more at its end has no last one.
		way = full - seen - start
	}
	sign := 1.0
	if slices.Contains([]string{"up", "left", "top"}, s.direction) {
		sign = -1
	}

	part := max(now.SeenHeight, way/scrollParts, 1)
	for left := way; left >= 1; left -= part {
		if err := goOn(ctx, s.taken); err != nil {
			return s.stopped(err, start, now)
		}
		before, _, _ := s.axis(now)
		dx, dy := 0.0, sign*min(left, part)
		if s.sideways() {
			dx, dy = dy, 0
		}
		s.sent = true
		if err := callOn(ctx, box, scrollJS, &now, dx, dy); err != nil {
			return err
		}
		if after, _, _ := s.axis(now); after == before {
			break // the end
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(scrollSettle):
	}
	if err := callOn(ctx, box, scrollJS, &now, 0, 0); err != nil {
		return err
	}
	s.report(start, now)
	return nil
}

// stopped says how far the box got before a person acted in the tab.
func (s *scrollRun) stopped(err error, start float64, now scrollState) error {
	var taken *personActedError
	if s.sent && errors.As(err, &taken) {
		at, full, _ := s.axis(now)
		taken.done = fmt.Sprintf("Before that it scrolled %.0f pixels, to position %.0f of %.0f.",
			math.Abs(at-start), at, full)
	}
	return err
}

// report puts the way and the position into the result.
func (s *scrollRun) report(start float64, now scrollState) {
	at, full, seen := s.axis(now)
	s.result["moved"] = math.Round(math.Abs(at - start))
	s.result["position"] = math.Round(at)
	s.result["height"] = math.Round(now.Height)
	first, last := 0.0, max(full-seen, 0)
	if s.sideways() {
		s.result["width"] = math.Round(now.Width)
		if now.RTL {
			first, last = -last, 0
		}
	}
	atEnd := at >= last-1
	if slices.Contains([]string{"up", "left", "top"}, s.direction) {
		atEnd = at <= first+1
	}
	s.result["end"] = "not at the end"
	if atEnd {
		s.result["end"] = "at the end"
	}
}

// intoView brings an element into the visible part.
func (s *scrollRun) intoView(el *foundElement) error {
	if err := goOn(el.ctx, s.taken); err != nil {
		return err
	}
	var before, now scrollState
	if err := callOn(el.ctx, el.page.doc, scrollJS, &before, 0, 0); err != nil {
		return err
	}
	s.sent = true
	if _, _, err := el.restingPoint(); err != nil {
		return err
	}
	in, err := el.pointIn(nil)
	if err != nil {
		return err
	}
	_, _, visible, err := spotIn(el.page, in)
	if err != nil {
		return err
	}
	if err := callOn(el.ctx, el.page.doc, scrollJS, &now, 0, 0); err != nil {
		return err
	}
	s.report(before.Y, now)
	s.result["in_view"] = visible
	return nil
}
