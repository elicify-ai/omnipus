package browser

// pointer.go: the mouse and the held keys of one action. Whatever an action
// presses goes through a pointer, and the pointer lets go of it again, however
// the action ends: done, failed, stopped, or because a person acted in the tab.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// letGoTimeout is how long letting go may take. It has a time of its own,
	// because the time of the action may be over.
	letGoTimeout = 2 * time.Second
	// dragSteps is the number of mouse moves of a drag.
	dragSteps = 10
	// dragReportWait is how long a drag waits after the last move for the browser's
	// report that the page started a drag of its own.
	dragReportWait = 100 * time.Millisecond
	// draggableReportWait is the same for an element that can start one, such as
	// a card with draggable="true". The wait ends with the report.
	draggableReportWait = 2 * time.Second
)

// ---------------------------------------------------------------------------
// Points
// ---------------------------------------------------------------------------

// position is a point in page pixels, from the top left of a visible part.
type position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (a position) towards(b position, part float64) position {
	return position{X: a.X + (b.X-a.X)*part, Y: a.Y + (b.Y-a.Y)*part}
}

// spot is one point as the input needs it.
type spot struct {
	// own is the point for the mouse events of the page it is in.
	own position
	// tab is the point in the tab. The browser takes the events of a page's own drag
	// only there.
	tab position
}

func (a spot) towards(b spot, part float64) spot {
	return spot{own: a.own.towards(b.own, part), tab: a.tab.towards(b.tab, part)}
}

const viewSizeJS = `function() {
  var w = this.defaultView;
  return {x: w.innerWidth, y: w.innerHeight};
}`

// outwardJS runs on an <iframe> and turns a point of the page in it into a
// point of the page around it. inwardJS is the way back.
const outwardJS = `function(x, y) {
  var r = this.getBoundingClientRect();
  return {x: r.left + (this.clientLeft + x) * (r.width / (this.offsetWidth || 1)),
          y: r.top + (this.clientTop + y) * (r.height / (this.offsetHeight || 1))};
}`

const inwardJS = `function(x, y) {
  var r = this.getBoundingClientRect();
  return {x: (x - r.left) / (r.width / (this.offsetWidth || 1)) - this.clientLeft,
          y: (y - r.top) / (r.height / (this.offsetHeight || 1)) - this.clientTop};
}`

// spotIn finds a point of a page for the input. view is the size of the visible
// part of the tab. visible is false when the point is outside of it, or cut off
// by a page around it.
func spotIn(page *pageFrame, at position) (s spot, view position, visible bool, err error) {
	visible = true
	ownPage := false
	for f := page; ; f = f.parent {
		if err := callOn(f.ctx, f.doc, viewSizeJS, &view); err != nil {
			return spot{}, position{}, false, err
		}
		if at.X < 0 || at.Y < 0 || at.X >= view.X || at.Y >= view.Y {
			visible = false
		}
		if !ownPage && (f.session != nil || f.parent == nil) {
			s.own, ownPage = at, true
		}
		if f.parent == nil {
			s.tab = at
			return s, view, visible, nil
		}
		var around position
		if err := callOn(f.parent.ctx, f.owner, outwardJS, &around, at.X, at.Y); err != nil {
			return spot{}, position{}, false, err
		}
		at = around
	}
}

// inPage turns a point of the tab into a point of a page in it.
func inPage(page *pageFrame, at position) (position, error) {
	if page.parent == nil {
		return at, nil
	}
	around, err := inPage(page.parent, at)
	if err != nil {
		return position{}, err
	}
	var in position
	err = callOn(page.parent.ctx, page.owner, inwardJS, &in, around.X, around.Y)
	return in, err
}

// pointOutsideErr refuses a point that is not in the visible part.
func pointOutsideErr(tool string, at, view position) error {
	return fmt.Errorf("%s: the point (%.0f, %.0f) is outside the visible part, which is %.0f by %.0f. "+
		"Scroll first or name the element.", tool, at.X, at.Y, view.X, view.Y)
}

// elementPointOutsideErr refuses a point of an element that is not in the visible
// part.
func elementPointOutsideErr(tool string, el *foundElement, at position) error {
	return fmt.Errorf("%s: the point (%.0f, %.0f), counted from the top left of element %q, is outside the visible "+
		"part of the page. Nothing was done to it. Choose a point of the element that is visible.",
		tool, at.X, at.Y, displayLocator(el.loc))
}

// pointOfJS runs on an element. With x and y it returns the point that far from
// its top left, otherwise the middle of the part of it that is visible.
const pointOfJS = `function(x, y) {
  var r = this.getBoundingClientRect(), w = this.ownerDocument.defaultView;
  if (x !== null) { return {x: r.left + x, y: r.top + y}; }
  var left = Math.max(r.left, 0), right = Math.min(r.right, w.innerWidth);
  var top = Math.max(r.top, 0), bottom = Math.min(r.bottom, w.innerHeight);
  if (left >= right || top >= bottom) { return {x: r.left + r.width / 2, y: r.top + r.height / 2}; }
  return {x: (left + right) / 2, y: (top + bottom) / 2};
}`

// pointIn returns a point of the element in its page, once it rests. from is
// the distance from the top left of the element, nil for its visible middle.
func (el *foundElement) pointIn(from *position) (position, error) {
	var x, y any
	if from != nil {
		x, y = from.X, from.Y
	}
	var last position
	equal := 0
	for {
		var now position
		if err := el.call(pointOfJS, &now, x, y); err != nil {
			return position{}, err
		}
		if equal > 0 && now == last {
			equal++
		} else {
			equal = 1
		}
		if last = now; equal == restingReadings {
			return last, nil
		}
		select {
		case <-el.ctx.Done():
			return position{}, el.ctx.Err()
		case <-time.After(restingPollInterval):
		}
	}
}

// show scrolls the element into view, with from that point of it.
func (el *foundElement) show(from *position) error {
	params := dom.ScrollIntoViewIfNeededParams{ObjectID: el.id}
	if from != nil {
		params.Rect = &dom.Rect{X: from.X, Y: from.Y, Width: 1, Height: 1}
	}
	_, err := ask(el.ctx, dom.ScrollIntoViewIfNeeded, params)
	return err
}

// middle returns the point in the middle of an element that waitElementActionable
// has let pass. In an embedded page it waits until the point rests.
func (el *foundElement) middle() (position, error) {
	if el.page.parent != nil {
		x, y, err := el.restingPoint()
		return position{X: x, Y: y}, err
	}
	if currentActionabilityGate() == ActionabilityGateVisibleOnly {
		// The full check has scrolled already and has seen the middle in view.
		if err := el.show(nil); err != nil {
			return position{}, err
		}
	}
	r, err := ask(el.ctx, dom.GetContentQuads, dom.GetContentQuadsParams{ObjectID: el.id})
	if err != nil {
		return position{}, err
	}
	x, y, ok := middleOf(r.Quads)
	if !ok {
		return position{}, chromedp.ErrNotVisible
	}
	return position{X: x, Y: y}, nil
}

// ---------------------------------------------------------------------------
// The element at a point
// ---------------------------------------------------------------------------

const elementAtJS = `function(x, y) {
  var node = this.elementFromPoint(x, y);
  while (node && node.shadowRoot) {
    var inner = node.shadowRoot.elementFromPoint(x, y);
    if (!inner || inner === node) { break; }
    node = inner;
  }
  return node || this.documentElement;
}`

// elementAt returns the element at a point of a page. It looks into the pages
// that are embedded there.
func elementAt(page *pageFrame, at position) (*foundElement, error) {
	id, err := callForObject(page.ctx, page.doc, elementAtJS, at.X, at.Y)
	if err != nil {
		return nil, err
	}
	for _, child := range page.children {
		if child.notLookedInto != "" || child.owner == "" {
			continue
		}
		var same bool
		if err := callOn(page.ctx, child.owner, `function(el) { return this === el; }`, &same, id); err != nil {
			return nil, err
		}
		if !same {
			continue
		}
		var in position
		if err := callOn(page.ctx, child.owner, inwardJS, &in, at.X, at.Y); err != nil {
			return nil, err
		}
		return elementAt(child, in)
	}
	return &foundElement{ctx: page.ctx, id: id, page: page}, nil
}

// facts says which element this is, for the result of a click at a point.
func (el *foundElement) facts() (map[string]any, error) {
	var tag string
	if err := el.call(`function() { return this.localName; }`, &tag); err != nil {
		return nil, err
	}
	var about elementFacts
	if err := el.call(describeJS, &about); err != nil {
		return nil, err
	}
	facts := map[string]any{"tag": tag, "role": about.Role, "name": about.Name}
	if about.Role == "<"+tag+">" {
		facts["role"] = ""
	}
	if in := placeOf(el.page, about.Component); in != "" {
		facts["in"] = in
	}
	return facts, nil
}

// ---------------------------------------------------------------------------
// The pointer
// ---------------------------------------------------------------------------

// personActedError ends an action with several parts because a person clicked or
// typed in the tab. done says what the page got before that, "" when it got nothing.
type personActedError struct{ done string }

func (e *personActedError) Error() string {
	return errPersonActed.Error() + ". " + cmp.Or(e.done, "Nothing was done.")
}

// errPersonHoldsButton ends an action that needs the mouse button that a person
// holds down.
var errPersonHoldsButton = errors.New("a person is holding the mouse button down in this tab, so it could not be pressed. " +
	"Try again in a moment")

// never is the check of an action with one input: it ends as a whole.
func never() bool { return false }

// stoppedByPerson returns the result of an action that ended because a person
// acted in the tab, nil for every other error.
func stoppedByPerson(tool string, err error) *tools.ToolResult {
	var acted *personActedError
	if !errors.As(err, &acted) {
		return nil
	}
	return tools.ErrorResult(tool + ": " + acted.Error())
}

// elementParams are the options that name an element, as every tool that acts on
// one describes them.
func elementParams() map[string]any {
	return withRoleNameParams(map[string]any{
		"selector": map[string]any{"type": "string", "description": "CSS selector (:has-text / :text-is may end it)."},
		"text":     map[string]any{"type": "string", "description": "Visible words (case-insensitive)."},
	})
}

// inputError turns the error of an action into the message for the agent. sent
// says that an input went out: then nothing may claim that nothing was done.
func (c tabCall) inputError(sessionID, tool, action string, loc Locator, sent bool, err error) string {
	blocked := isCDPTimeout(err) && c.mgr.PendingDialogOnTab(sessionID, c.tab) != nil
	if !sent || blocked {
		return c.actionError(sessionID, tool, loc, err)
	}
	if text := err.Error(); strings.HasPrefix(text, tool+":") {
		return text
	}
	return notKnownErr(tool, action, err).Error()
}

// delivery sends an input and returns only when the page has seen one of the
// events (foundElement.deliver).
type delivery func(events []string, send func() error) error

// delivery watches the page of the element for the parts of an action.
func (el *foundElement) delivery(tool, action string) delivery {
	return func(events []string, send func() error) error {
		return el.deliver(tool, action, events, send)
	}
}

// dropEvents are what a page sees when a drag ends in it.
var dropEvents = []string{"drop", "dragend", "pointerup", "mouseup"}

// pointer is the mouse and the held keys of one action on one page.
type pointer struct {
	page *chromedp.Target // gets the mouse and the keys
	tab  *chromedp.Target // gets the events of a drag that the page started
	// taken reports that a person acted in the tab. It is asked before every input
	// except those that let go.
	taken func() bool
	// shared is the mouse of the tab, with what people hold down.
	shared sharedMouse

	// dialog notices a dialog that the page opens because of an input.
	dialog dialogWatch

	// sent is set with the first input: from then on something was done.
	sent bool
	// pressed counts the presses of the button, the finger or the key. Held keys
	// don't count.
	pressed int
	// clicks counts the clicks that are complete.
	clicks int
	// dropped is set when a drag ends at its target.
	dropped bool

	mods   int64
	held   []chromedp.Modifier
	key    *input.DispatchKeyEventParams // lets go of the key that is down, nil without one
	sign   *input.DispatchKeyEventParams // the sign that this key has not typed yet, nil without one
	button input.MouseButton             // "" while no button is down
	nth    int64                         // which click of a double click the button belongs to
	touch  bool                          // a click is a tap with one finger
	finger bool                          // the finger may be down
	at     spot
	drag   *input.DragData // set while the page drags something
	pulled bool            // the page may drag something that is not reported yet
}

// newPointer returns the pointer for the page of page in the tab of tab.
func newPointer(page, tab context.Context, taken func() bool, dialog dialogWatch) (*pointer, error) {
	p, t := chromedp.FromContext(page), chromedp.FromContext(tab)
	if p == nil || p.Target == nil || t == nil || t.Target == nil {
		return nil, errors.New("browser: the input needs an attached tab")
	}
	return &pointer{page: p.Target, tab: t.Target, taken: taken, dialog: dialog}, nil
}

// goOn is asked before every part of an action. It ends the action when its time
// is over or a person acted in the tab.
func goOn(ctx context.Context, taken func() bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if taken() {
		return &personActedError{}
	}
	return nil
}

// mayGoOn is asked before every input.
func (p *pointer) mayGoOn(ctx context.Context) error {
	if err := goOn(ctx, p.taken); err != nil {
		return err
	}
	p.sent = true
	p.dialog.change.act()
	return nil
}

// modifierKeys are the keys that hold a modifier.
var modifierKeys = map[chromedp.Modifier]string{
	chromedp.ModifierAlt:   kb.Alt,
	chromedp.ModifierCtrl:  kb.Control,
	chromedp.ModifierMeta:  kb.Meta,
	chromedp.ModifierShift: kb.Shift,
}

// modifierEvent returns the event for pressing a modifier key or letting go of
// it.
func (p *pointer) modifierEvent(m chromedp.Modifier, kind input.DispatchKeyEventType) tabAction {
	ev := *kb.Encode([]rune(modifierKeys[m])[0])[0]
	ev.Type, ev.Modifiers = kind, p.mods
	return newTabCommand(input.DispatchKeyEvent, ev)
}

// hold presses the modifier keys and keeps them down.
func (p *pointer) hold(ctx context.Context, mods []chromedp.Modifier) error {
	for _, m := range mods {
		if slices.Contains(p.held, m) {
			continue
		}
		if err := p.mayGoOn(ctx); err != nil {
			return err
		}
		p.held = append(p.held, m)
		p.mods |= int64(m)
		if err := p.modifierEvent(m, kb.KeyDown).Do(ctx, p.page); err != nil {
			return err
		}
	}
	return nil
}

// mouse returns one mouse event at the present point.
func (p *pointer) mouse(kind input.DispatchMouseEventType, button input.MouseButton) tabAction {
	params := input.DispatchMouseEventParams{
		Type: kind, X: p.at.own.X, Y: p.at.own.Y, Modifiers: p.mods, Button: button,
		Buttons: p.shared.people(),
	}
	if kind != chromedp.MouseMoved {
		params.ClickCount = p.nth
	}
	if kind != chromedp.MouseReleased {
		params.Buttons |= buttonBits(string(button))
	}
	return mouseCommand(params)
}

// press presses the button and keeps it down. nth is 2 for the second click of
// a double click.
func (p *pointer) press(ctx context.Context, at spot, button input.MouseButton, nth int) error {
	if err := goOn(ctx, p.taken); err != nil {
		return err
	}
	if bits := buttonBits(string(button)); p.shared.agentHolds(bits)&bits != 0 {
		// It is down already, and letting go of it would end what the person drags.
		return errPersonHoldsButton
	}
	p.sent = true
	p.dialog.change.act()
	// Remembered first: without an answer the button may be down all the same.
	p.at, p.button, p.nth = at, button, int64(nth)
	p.pressed++
	return p.mouse(chromedp.MousePressed, button).Do(ctx, p.page)
}

// lift lets go of the button where the mouse is. It doesn't ask about the person:
// a button that is down has to come up. Only when they have pressed the same button
// meanwhile does it stay down, until they let go of it.
func (p *pointer) lift(ctx context.Context) error {
	if p.shared.agentHolds(0)&buttonBits(string(p.button)) != 0 {
		p.button = ""
		return &personActedError{}
	}
	return p.release().Do(ctx, p.page)
}

// release returns the event that lets go of the button.
func (p *pointer) release() tabAction {
	button := p.button
	p.button = "" // never twice, also when this fails
	return p.mouse(chromedp.MouseReleased, button)
}

// move moves the mouse, with the button as it is.
func (p *pointer) move(ctx context.Context, to spot) error {
	if err := p.mayGoOn(ctx); err != nil {
		return err
	}
	p.at = to
	p.pulled = p.button != "" // remembered first, as for a press
	return p.mouse(chromedp.MouseMoved, p.button).Do(ctx, p.page)
}

// click clicks count times at one point. A person who acts in the tab stops it
// between two clicks. Each click has to arrive: the first one of a double click
// can already change the page.
func (p *pointer) click(ctx context.Context, at spot, button input.MouseButton, count int, deliver delivery) error {
	for nth := 1; nth <= count; nth++ {
		err := deliver(pressEvents, func() error {
			if p.touch {
				return p.tap(ctx, at)
			}
			if err := p.press(ctx, at, button, nth); err != nil {
				return err
			}
			return p.lift(ctx)
		})
		if err != nil {
			return err
		}
		p.clicks++
	}
	return nil
}

// tap touches the page at a point and lets go.
func (p *pointer) tap(ctx context.Context, at spot) error {
	if err := p.mayGoOn(ctx); err != nil {
		return err
	}
	// Remembered first: without an answer the finger may be down all the same.
	p.at, p.finger = at, true
	p.pressed++
	if err := tapAt(at.own.X, at.own.Y, p.mods).Do(ctx, p.page); err != nil {
		return err
	}
	p.finger = false
	return nil
}

// lastEvent is one event that ends an input, and the session that gets it.
type lastEvent struct {
	event tabAction
	to    *chromedp.Target
}

// stillDown returns the events that let go of everything that is still down.
// Nothing counts as down after that.
func (p *pointer) stillDown() []lastEvent {
	var events []lastEvent
	add := func(event tabAction, to *chromedp.Target) { events = append(events, lastEvent{event, to}) }
	// Behind a dialog the press has happened, so it ends as it does for a person:
	// the finger lifts and the key types its sign.
	complete := p.dialog.opened() != nil
	if p.drag != nil {
		add(p.dragCommand(input.DispatchDragEventTypeDragCancel), p.tab)
		p.drag = nil
	}
	if p.button != "" && p.shared.agentHolds(0)&buttonBits(string(p.button)) == 0 {
		add(p.release(), p.page)
	}
	p.button = ""
	if p.pulled {
		// While a page drags something it gets no mouse and no keys, also not a
		// person's. The cancel comes after the release: with the answer to that, the
		// page has seen every move, and a drag has begun if there is one.
		p.drag = &input.DragData{Items: []*input.DragDataItem{}}
		add(p.dragCommand(input.DispatchDragEventTypeDragCancel), p.tab)
		p.drag, p.pulled = nil, false
	}
	if p.finger {
		kind := input.DispatchTouchEventTypeTouchCancel // lifting it could still click
		if complete {
			kind = input.DispatchTouchEventTypeTouchEnd
		}
		add(newTabCommand(input.DispatchTouchEvent, input.DispatchTouchEventParams{
			Type: kind, TouchPoints: []*input.TouchPoint{}, Modifiers: p.mods,
		}), p.page)
		p.finger = false
	}
	if p.key != nil {
		if complete && p.sign != nil {
			add(newTabCommand(input.DispatchKeyEvent, *p.sign), p.page)
		}
		add(newTabCommand(input.DispatchKeyEvent, *p.key), p.page)
		p.key, p.sign = nil, nil
	}
	for len(p.held) > 0 {
		last := len(p.held) - 1
		m := p.held[last]
		p.held = p.held[:last]
		p.mods &^= int64(m)
		add(p.modifierEvent(m, kb.KeyUp), p.page)
	}
	return events
}

// letGo lets go of everything that is still down. It must run at the end of
// every action, and it also works when the time of ctx is over.
//
// While a dialog is open the page takes no input. The tab then owes it the events
// that have not gone out.
func (p *pointer) letGo(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), letGoTimeout)
	defer cancel()
	defer context.AfterFunc(p.dialog.ctx, func() {
		if p.dialog.opened() != nil {
			cancel()
		}
	})()
	var errs []error
	events := p.stillDown()
	for i, e := range events {
		if p.dialog.opened() != nil {
			oweReleases(p.dialog.tab, events[i:])
			break
		}
		// An event that opens a dialog gets no answer, but it has arrived.
		if err := e.event.Do(ctx, e.to); err != nil && !isPageGone(err) && p.dialog.opened() == nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("the mouse button, a finger or a key may still be down: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Dragging
// ---------------------------------------------------------------------------

// dragEvent sends one event of a drag that the page started.
func (p *pointer) dragEvent(ctx context.Context, kind input.DispatchDragEventType) error {
	return p.dragCommand(kind).Do(ctx, p.tab)
}

func (p *pointer) dragCommand(kind input.DispatchDragEventType) tabAction {
	return newTabCommand(input.DispatchDragEvent, input.DispatchDragEventParams{
		Type: kind, X: p.at.tab.X, Y: p.at.tab.Y, Data: p.drag, Modifiers: p.mods,
	})
}

// dragTo presses the left button at from, moves to to and lets go there. tab is
// the context of the tab for this call.
//
// A page that follows the mouse, such as a slider, gets the mouse events. A page
// that uses the browser's drag events starts a drag after the first moves.
// The browser then reports it instead of handing it to the operating system, and the
// rest of the way goes in as drag events with the data of the page. draggable
// says that the element at from can start such a drag. deliver watches the page of
// that element: it has to see the press and the end.
func (p *pointer) dragTo(ctx, tab context.Context, from, to spot, draggable bool, deliver delivery) (err error) {
	if stopErr := goOn(ctx, p.taken); stopErr != nil {
		return stopErr
	}
	intercept := func(ctx context.Context, on bool) error {
		return newTabCommand(input.SetInterceptDrags, input.SetInterceptDragsParams{Enabled: on}).Do(ctx, p.tab)
	}
	// The person shares this tab, so their own drags must work again afterwards.
	defer func() {
		err = errors.Join(err, p.letGo(ctx))
		off, cancel := context.WithTimeout(context.WithoutCancel(ctx), letGoTimeout)
		defer cancel()
		if offErr := intercept(off, false); offErr != nil && !isPageGone(offErr) {
			err = errors.Join(err, fmt.Errorf("switching the browser back to normal dragging: %w", offErr))
		}
	}()
	if dragErr := intercept(ctx, true); dragErr != nil {
		return dragErr
	}

	listening, stop := context.WithCancel(tab)
	defer stop()
	reports := make(chan *input.DragData, 1)
	listenTab(listening, func(ev any) {
		if e, ok := ev.(*input.EventDragIntercepted); ok && e.Data != nil {
			select {
			case reports <- e.Data:
			default: // one drag is enough
			}
		}
	})

	err = deliver(pressEvents, func() error { return p.press(ctx, from, input.MouseButtonLeft, 1) })
	if err != nil {
		return err
	}
	for step := 1; step <= dragSteps; step++ {
		if p.drag == nil {
			if err := p.move(ctx, from.towards(to, float64(step)/dragSteps)); err != nil {
				return err
			}
			if err := p.awaitDrag(ctx, reports, step == dragSteps, draggable); err != nil {
				return err
			}
			if p.drag == nil {
				continue
			}
			p.pulled = false
			if err := p.dragEvent(ctx, input.DispatchDragEventTypeDragEnter); err != nil {
				return err
			}
		}
		if err := p.dragOver(ctx, from.towards(to, float64(step)/dragSteps)); err != nil {
			return err
		}
	}
	ended := deliver(dropEvents, func() error {
		if err := p.mayGoOn(ctx); err != nil {
			return err
		}
		p.dropped = true
		if p.drag != nil {
			err := p.dragEvent(ctx, input.DispatchDragEventTypeDrop)
			p.drag = nil // dropped: there is nothing left to cancel
			if err != nil {
				return err
			}
		}
		return p.lift(ctx)
	})
	if ended == nil {
		p.pulled = false // the page saw the end, so it drags nothing
	}
	return ended
}

// awaitDrag notes the drag that the page started, if it did. After the last
// move it waits for the report, which can come after the answer to the move.
func (p *pointer) awaitDrag(ctx context.Context, reports <-chan *input.DragData, last, draggable bool) error {
	if !last {
		select {
		case p.drag = <-reports:
		default:
		}
		return nil
	}
	wait := dragReportWait
	if draggable {
		wait = draggableReportWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case p.drag = <-reports:
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (p *pointer) dragOver(ctx context.Context, to spot) error {
	if err := p.mayGoOn(ctx); err != nil {
		return err
	}
	p.at = to
	return p.dragEvent(ctx, input.DispatchDragEventTypeDragOver)
}

// dragEnd is one end of a drag: an element, a point of an element, or a point of
// the visible part.
type dragEnd struct {
	el   *foundElement // nil for a point of the visible part
	from *position     // nil for the middle of the element
}

// spotFor returns the end for a drag in page.
func (e dragEnd) spotFor(page *pageFrame) (s spot, visible bool, err error) {
	var at position
	if e.el == nil {
		at, err = inPage(page, *e.from)
	} else {
		at, err = e.el.pointIn(e.from)
	}
	if err != nil {
		return spot{}, false, err
	}
	s, _, visible, err = spotIn(page, at)
	return s, visible, err
}

// checkReachable refuses an element, or a point of it, that stays outside the
// visible part also when nothing else has to be in view.
func (e dragEnd) checkReachable(tool string, page *pageFrame) error {
	if e.el == nil {
		return nil
	}
	if err := e.el.show(e.from); err != nil {
		return err
	}
	at, err := e.el.pointIn(e.from)
	if err != nil {
		return err
	}
	_, _, visible, err := spotIn(page, at)
	switch {
	case err != nil || visible:
		return err
	case e.from != nil:
		return elementPointOutsideErr(tool, e.el, *e.from)
	}
	return outsideErr(e.el, tool)
}

// nearestJS scrolls an element into view by the shortest way, so that another
// one stays in view if there is room for both.
const nearestJS = `function() {
  this.scrollIntoView({block: 'nearest', inline: 'nearest', behavior: 'instant'});
}`

// bothInView scrolls until both ends of a drag are in the visible part and
// returns them. ok is false when they don't fit in it together.
func bothInView(page *pageFrame, start, target dragEnd) (from, to spot, ok bool, err error) {
	for _, end := range []dragEnd{start, target} {
		if end.el != nil {
			if showErr := end.el.show(end.from); showErr != nil {
				return spot{}, spot{}, false, showErr
			}
		}
	}
	for try := 0; try < 2; try++ {
		if try > 0 {
			for _, end := range []dragEnd{target, start} {
				if end.el != nil {
					if scrollErr := end.el.call(nearestJS, nil); scrollErr != nil {
						return spot{}, spot{}, false, scrollErr
					}
				}
			}
		}
		// The target first: reading takes time, and what is read last is what the
		// drag starts with.
		var toSeen, fromSeen bool
		if to, toSeen, err = target.spotFor(page); err != nil {
			return spot{}, spot{}, false, err
		}
		if from, fromSeen, err = start.spotFor(page); err != nil {
			return spot{}, spot{}, false, err
		}
		if fromSeen && toSeen {
			return from, to, true, nil
		}
	}
	return spot{}, spot{}, false, nil
}

// canStartDragJS reports whether the browser starts a drag of its own when the
// element is pulled.
const canStartDragJS = `function() {
  for (var el = this; el; el = el.parentElement || (el.getRootNode() || {}).host) {
    if (el.draggable) { return true; }
  }
  return false;
}`

// canStartDrag reports whether pulling the element starts a drag of the
// browser. It only decides how long the drag waits for the report.
func (el *foundElement) canStartDrag() (bool, error) {
	var can bool
	err := el.call(canStartDragJS, &can)
	return can, err
}
