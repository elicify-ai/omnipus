package browser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_click (US-5) ---

type ClickTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res ManagerResolver
}

func (t *ClickTool) Name() string                 { return "browser_click" }
func (t *ClickTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *ClickTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *ClickTool) Parameters() map[string]any {
	kind := func(name string) map[string]any { return map[string]any{"type": name} }
	props := elementParams()
	props["x"] = kind("integer")
	props["y"] = kind("integer")
	props["button"] = map[string]any{"type": "string", "enum": []string{"right"}}
	props["count"] = kind("integer")
	props["modifiers"] = map[string]any{
		"type": "array", "description": "Held keys during the click.",
		"items": map[string]any{"type": "string", "enum": clickModifiers},
	}
	props["drag_to"] = map[string]any{
		"type": "object", "description": "Press here, move, release over it: a locator or a point.",
		"properties": map[string]any{
			"selector": kind("string"), "text": kind("string"), "role": kind("string"), "name": kind("string"),
			"index": kind("integer"), "frame": kind("string"), "x": kind("integer"), "y": kind("integer"),
		},
	}
	return map[string]any{"type": "object", "properties": props}
}

func (t *ClickTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	call, refused := parseClickCall(t.Name(), args)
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

	// Log the attempt after admission but before page work, including failures.
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfChatTab(ctx, mgr, sid))

	tabCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_click: %s", err))
	}

	c, cancel := startTabCall(mgr, ctx, tabCtx, mgr.PageTimeout())
	defer cancel()
	result := map[string]any{"success": true}
	var beforeClick *clickTabSnapshot
	taken := never // one click ends as a whole
	if call.count > 1 || call.drag {
		taken = mgr.personActsAfter(sid)
	}
	run := clickRun{
		clickCall: call, tool: t.Name(), tab: c, result: result,
		taken: taken, mouse: c.mouse(sid),
		before: func(el *foundElement) error {
			if err := refuseCheck(c.call, el); err != nil {
				return err
			}
			var err error
			if beforeClick, err = mgr.snapshotClickTabs(sid, tabCtx); err != nil {
				return fmt.Errorf("%s: %w", t.Name(), err)
			}
			beforeClick.call = ctx
			return nil
		},
	}
	if err := run.run(); err != nil {
		if stopped := stoppedByPerson(t.Name(), err); stopped != nil {
			return stopped
		}
		if handedOver := handOverCheck(ctx, mgr, key, owner, sid, t.Name(), &t.browserAudit, err); handedOver != nil {
			return handedOver
		}
		text := c.inputError(sid, t.Name(), run.action(), call.loc, run.sent, err)
		if run.done != "" {
			text = strings.TrimRight(text, ".") + ". " + run.done
		}
		return tools.ErrorResult(pageResultError(tabCtx, text))
	}

	// What the caller passed, never a name of our own.
	switch {
	case call.loc.Selector != "":
		result["selector"] = call.loc.Selector
	case call.loc.Text != "":
		result["selector"] = call.loc.Text
	case !call.loc.empty():
		result["selector"] = displayLocator(call.loc)
	}
	// Advisory only: a later timeout on this tab can then say
	// "stopped answering after a click", which is strictly more useful than
	// "stopped answering". Nothing branches on it.
	mgr.noteActivationIn(sid, tabCtx, "a click")
	if result["dialog"] != nil {
		if err := nameNewTab(mgr, sid, beforeClick, run.newTab, result); err != nil {
			noteNewTabUnknown(result, err)
		}
		return endedByDialog(result)
	}

	// Reconcile tabs opened by the click and report the new active tab so the
	// agent knows to continue there instead of acting on the opener.
	if outcome, rerr := mgr.reconcileClickTabs(sid, beforeClick); rerr != nil {
		noteNewTabUnknown(result, rerr)
	} else {
		applyReconcileOutcome(result, beforeClick.named(outcome))
	}

	return endedByDialog(result)
}

// noteNewTabUnknown says in the result of a click that looking for a new tab
// failed, or that a Stop ended it. Without it the agent would take the click for
// one that opened nothing and repeat it.
func noteNewTabUnknown(result map[string]any, err error) {
	logger.WarnCF("browser", "browser_click: looking for a new tab failed", map[string]any{"error": err.Error()})
	note := "It isn't known whether this click opened a new tab: looking for it failed. " +
		"Call browser_list_tabs before you repeat the click."
	if before, _ := result["note"].(string); before != "" {
		note = before + " " + note
	}
	result["note"] = note
}

// nameNewTab puts a tab that the click has opened besides a dialog into the
// result. It doesn't wait until the tab is taken in: the blocked page can hold
// that up, and the listener for new tabs does it. address is where the page sent
// it: until it has loaded, the tab itself has none.
func nameNewTab(mgr *BrowserManager, sid string, before *clickTabSnapshot, address string, result map[string]any) error {
	infos, _, _, err := mgr.listTargetsFor(before.call, sid)
	if err != nil {
		return err
	}
	for _, info := range infos {
		if info == nil || info.Type != "page" || !before.reports(info) {
			continue
		}
		tab, err := mgr.completedClickAdoption(sid, before, info.TargetID)
		if err != nil {
			return err
		}
		if tab.Adopted != nil {
			applyReconcileOutcome(result, before.named(ReconcileOutcome{Adopted: true, NewActive: tab.Adopted}))
			continue
		}
		result["opened_new_tab"] = true
		if info.URL != "" {
			address = info.URL
		}
		result["new_tab_url"] = pageResultAddress(before.tab, address)
	}
	return nil
}

// named keeps the browser's tab metadata intact while naming a click's result.
func (before *clickTabSnapshot) named(outcome ReconcileOutcome) ReconcileOutcome {
	if outcome.NewActive != nil {
		tab := *outcome.NewActive
		tab.URL = pageResultAddress(before.tab, tab.URL)
		outcome.NewActive = &tab
	}
	return outcome
}

// applyReconcileOutcome reports adopted and refused new tabs in a click result.
// The outcomes are independent: one click can open a usable tab and another
// that could not be adopted, and both must remain visible to the caller.
func applyReconcileOutcome(result map[string]any, outcome ReconcileOutcome) {
	var notes []string

	if outcome.Adopted && outcome.NewActive != nil {
		result["opened_new_tab"] = true
		result["new_tab_id"] = outcome.NewActive.ID
		result["new_tab_url"] = outcome.NewActive.URL
		done := "opened and switched to"
		if outcome.NewActive.nobodyMoved {
			done = "opened a"
		}
		notes = append(notes, fmt.Sprintf("%s new tab %s: %s", done, outcome.NewActive.ID, outcome.NewActive.URL))
	}

	if outcome.Unadopted {
		result["tab_opened_but_not_adopted"] = true
		result["reason"] = string(outcome.Reason)
		if outcome.UnadoptedCount > 1 {
			result["unadopted_count"] = outcome.UnadoptedCount
		}
		// "another" phrasing when an adoption note was already appended above
		// — the click both switched to a new tab AND stranded a second one.
		lead := "the click opened a new tab, but"
		if len(notes) > 0 {
			lead = "the click also opened another new tab, but"
		}
		switch outcome.Reason {
		case tabAdoptReasonMemoryPressure:
			// Name memory pressure and a usable remedy, not a nonexistent limit setting.
			notes = append(notes, lead+" this machine is low on memory, so it could not be adopted. "+
				"Close a tab with browser_close_tab and retry, or tell the user a tab could "+
				"not be opened.")
		case tabAdoptReasonAttachFailed:
			notes = append(notes, lead+" attaching to it failed — it may not be usable. Call "+
				"browser_list_tabs to check what's open.")
		default:
			notes = append(notes, lead+" it could not be adopted.")
		}
	}

	if len(notes) > 0 {
		result["note"] = strings.Join(notes, " ")
	}
}

// ---------------------------------------------------------------------------
// What a click can be: right, double, with held keys, at a point, or a drag
// ---------------------------------------------------------------------------

// clickCall is what one call of browser_click asks for.
type clickCall struct {
	loc    Locator
	point  *position // x and y
	button input.MouseButton
	count  int
	mods   []chromedp.Modifier
	drag   bool
	target clickTarget // drag_to
}

// clickTarget is where a drag ends.
type clickTarget struct {
	loc   Locator
	point *position
}

// clickModifiers are the names that browser_click takes for held keys.
var clickModifiers = []string{"Shift", "Ctrl", "Alt", "Cmd"}

// parseClickCall reads the arguments. Nothing has been done when it refuses.
func parseClickCall(tool string, args map[string]any) (clickCall, *tools.ToolResult) {
	c := clickCall{button: input.MouseButtonLeft, count: 1}
	var refused *tools.ToolResult
	if c.loc, c.point, refused = parseClickPlace(tool, args); refused != nil {
		return clickCall{}, refused
	}
	if to, ok := args["drag_to"].(map[string]any); ok {
		c.drag = true
		if c.target.loc, c.target.point, refused = parseClickPlace(tool, to); refused != nil {
			return clickCall{}, refused
		}
		for _, other := range []string{"count", "button"} {
			if args[other] != nil {
				return clickCall{}, optionsExclude(tool, "drag_to", other)
			}
		}
	} else if args["drag_to"] != nil {
		return clickCall{}, tools.ErrorResult(tool + ": drag_to must be a locator or a point.")
	}

	switch button := args["button"]; button {
	case nil, "left":
	case "right":
		c.button = input.MouseButtonRight
	default:
		return clickCall{}, noSuchOption(tool, fmt.Sprint(button), []string{"right"})
	}
	count, given, err := wholeNumber(tool, args, "count")
	switch {
	case err != nil:
		return clickCall{}, tools.ErrorResult(err.Error())
	case given && count != 1 && count != 2:
		return clickCall{}, noSuchOption(tool, strconv.Itoa(count), []string{"1", "2"})
	case given:
		c.count = count
	}

	names, err := stringListArg(tool, args, "modifiers")
	if err != nil {
		return clickCall{}, tools.ErrorResult(err.Error())
	}
	for _, name := range names {
		if !slices.Contains(clickModifiers, name) {
			return clickCall{}, noSuchOption(tool, name, clickModifiers)
		}
		c.mods = append(c.mods, namedModifiers[name])
	}
	return c, nil
}

// parseClickPlace reads a locator, a point, or a point of an element.
func parseClickPlace(tool string, args map[string]any) (Locator, *position, *tools.ToolResult) {
	fail := func(err error) (Locator, *position, *tools.ToolResult) {
		return Locator{}, nil, tools.ErrorResult(err.Error())
	}
	loc, err := parseLocatorArgs(tool, args, true)
	if err != nil {
		return fail(err)
	}
	x, hasX, err := wholeNumber(tool, args, "x")
	if err != nil {
		return fail(err)
	}
	y, hasY, err := wholeNumber(tool, args, "y")
	if err != nil {
		return fail(err)
	}
	switch {
	case hasX != hasY:
		return fail(fmt.Errorf("%s: x and y go together. Nothing was done.", tool))
	case hasX && loc.empty() && loc.Frame != "":
		return Locator{}, nil, optionsExclude(tool, "frame", "x")
	case hasX && loc.empty() && loc.Index != nil:
		return Locator{}, nil, optionsExclude(tool, "index", "x")
	case hasX:
		return loc, &position{X: float64(x), Y: float64(y)}, nil
	case loc.empty():
		return fail(fmt.Errorf("%s: name the element with selector, text, or role with name, or give a point "+
			"with x and y. Nothing was done.", tool))
	}
	return loc, nil, nil
}

// stringListArg reads a list of words.
func stringListArg(tool string, args map[string]any, name string) ([]string, error) {
	switch list := args[name].(type) {
	case nil:
		return nil, nil
	case []string:
		return list, nil
	case []any:
		words := make([]string, 0, len(list))
		for _, item := range list {
			word, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%s: %s must be a list of words. Nothing was done.", tool, name)
			}
			words = append(words, word)
		}
		return words, nil
	}
	return nil, fmt.Errorf("%s: %s must be a list of words. Nothing was done.", tool, name)
}

// clickRun is one call at work.
type clickRun struct {
	clickCall
	tool string
	tab  tabCall
	// taken reports that a person acted in the tab.
	taken func() bool
	mouse sharedMouse
	// before runs right before the first input, with the element that gets it.
	before func(el *foundElement) error
	// result collects what the agent should know.
	result map[string]any
	// sent is set with the first input: from then on something was done.
	sent bool
	// done says how much of a double click went out before an error, "" when
	// there is nothing to add.
	done string
	// newTab is the address of a tab that the page has opened, "" without one.
	newTab string
}

// action names the input in a message.
func (c *clickRun) action() string {
	switch {
	case c.drag:
		return "the drag"
	case c.count == 2:
		return "the double click"
	}
	return "the click"
}

// taps reports that the click has to arrive as a tap, a double click as two. A
// right click stays one of the mouse.
func (c *clickRun) taps() bool {
	return c.button == input.MouseButtonLeft && hasTouchView(c.tab.tab)
}

// describe puts the place of the element into the result.
func (c *clickRun) describe(el *foundElement) {
	el.addPlace(c.result)
	// Never silent: a check that could not be made is not a check that passed.
	if el.hitTest == hitTestIndeterminate {
		c.result["hit_test"] = hitTestIndeterminate
	}
}

func (c *clickRun) run() error {
	switch {
	case c.loc.empty():
		run := c.clickPoint
		if c.drag {
			run = c.dragFromPoint
		}
		err := run()
		if !c.sent && errors.Is(err, context.DeadlineExceeded) {
			return &TabNotAnsweringError{Tool: c.tool, Display: fmt.Sprintf("the point (%.0f, %.0f)", c.point.X, c.point.Y)}
		}
		return err
	case c.drag:
		return onElement(c.tab, c.tool, c.loc, lookToAct, c.point == nil, func(el *foundElement) error {
			err := c.dragFrom(el.page, dragEnd{el: el, from: c.point}, el)
			el.sent = c.sent
			return err
		})
	}
	return onElement(c.tab, c.tool, c.loc, lookToAct, c.point == nil, func(el *foundElement) error {
		err := c.clickElement(el)
		el.sent = c.sent
		return err
	})
}

// clickElement clicks the middle of an element, or a point of it.
func (c *clickRun) clickElement(el *foundElement) error {
	var at spot
	hit := el
	if c.point == nil {
		middle, err := el.middle()
		if err != nil {
			return err
		}
		at.own = middle
	} else {
		if err := el.show(c.point); err != nil {
			return err
		}
		in, err := el.pointIn(c.point)
		if err != nil {
			return err
		}
		var visible bool
		if at, _, visible, err = spotIn(el.page, in); err != nil {
			return err
		}
		if !visible {
			return elementPointOutsideErr(c.tool, el, *c.point)
		}
		if hit, err = c.noteElementAt(el.page, in); err != nil {
			return err
		}
	}
	c.describe(el)
	if err := c.before(hit); err != nil {
		return err
	}
	if c.point == nil {
		if err := el.checkInView(c.tool); err != nil {
			return err
		}
	}
	return c.press(el.ctx, hit, at)
}

// clickPoint clicks a point of the visible part, wherever that is. This is the
// one click that goes through the tab.
func (c *clickRun) clickPoint() error {
	_, main, done, err := openPage(c.tab, c.tool, frameTop)
	if err != nil {
		return err
	}
	defer done()
	at, view, visible, err := spotIn(main, *c.point)
	if err != nil {
		return err
	}
	if !visible {
		return pointOutsideErr(c.tool, *c.point, view)
	}
	el, err := c.noteElementAt(main, *c.point)
	if err != nil {
		return err
	}
	if err := c.before(el); err != nil {
		return err
	}
	return c.press(c.tab.call, el, at)
}

// noteElementAt puts the element at a point into the result, so that the agent
// sees a miss. It has to be read before the click changes the page.
func (c *clickRun) noteElementAt(page *pageFrame, at position) (*foundElement, error) {
	el, err := elementAt(page, at)
	if err != nil {
		return nil, err
	}
	facts, err := el.facts()
	if err != nil {
		return nil, err
	}
	c.result["element"] = facts
	return el, nil
}

// press clicks at a point. ctx gets the mouse, target is the element at the point.
func (c *clickRun) press(ctx context.Context, target *foundElement, at spot) (err error) {
	dialog, stop := watchForDialog(c.tab)
	defer stop()
	ctx, call := dialog.until(ctx), dialog.until(c.tab.call)
	el := *target
	el.ctx = dialog.until(target.ctx)
	p, err := newPointer(ctx, call, c.taken, dialog)
	if err != nil {
		return err
	}
	p.shared = c.mouse
	p.touch = c.taps()
	defer func() {
		err = errors.Join(err, p.letGo(ctx))
		c.sent = p.sent
		var taken *personActedError
		done := "Before that, " + count(p.clicks, "click") + " of " + strconv.Itoa(c.count) + " went out."
		switch {
		case p.sent && errors.As(err, &taken):
			taken.done = done
		case err != nil && p.clicks > 0 && p.clicks < c.count:
			c.done = done
		}
		missing := ""
		if p.pressed < c.count {
			missing = " Only the first of the two clicks went out."
		}
		err = dialog.conclude(c.tool, p.pressed > 0, missing, c.result, err)
		c.newTab = dialog.openedTab()
	}()
	picker, release, err := catchFilePicker(&el)
	if err != nil {
		return err
	}
	defer release()
	if err := p.hold(ctx, c.mods); err != nil {
		return err
	}
	if err := p.click(ctx, at, c.button, c.count, el.delivery(c.tool, c.action())); err != nil {
		return err
	}
	// No key stays down while the next page loads.
	if err := p.letGo(ctx); err != nil {
		return err
	}
	dialog.settle(c.tab)
	if err := lookForCheck(call, c.result); err != nil {
		return err
	}
	// Asked last: the report of the picker can come after the answer to the click.
	if picker.caught() != nil {
		return opensPickerErr(c.tool)
	}
	if c.button == input.MouseButtonRight {
		c.result["context_menu"] = "The browser's own menu is not shown. If the page has a menu of its own, read it now."
	}
	return nil
}

// dragFromPoint starts a drag at a point of the visible part.
func (c *clickRun) dragFromPoint() error {
	_, main, done, err := openPage(c.tab, c.tool, frameTop)
	if err != nil {
		return err
	}
	defer done()
	_, view, visible, err := spotIn(main, *c.point)
	if err != nil {
		return err
	}
	if !visible {
		return pointOutsideErr(c.tool, *c.point, view)
	}
	el, err := c.noteElementAt(main, *c.point)
	if err != nil {
		return err
	}
	return c.dragFrom(el.page, dragEnd{from: c.point}, el)
}

// dragFrom finds the target and drags to it. Nothing is pressed before both ends
// are known. grabbed is the element that the drag starts on.
func (c *clickRun) dragFrom(page *pageFrame, start dragEnd, grabbed *foundElement) error {
	if c.target.loc.empty() {
		return c.dragBetween(page, start, dragEnd{from: c.target.point}, grabbed)
	}
	// An error of the start has to reach the search for the start, not the one
	// for the target, so it leaves the inner search in a variable.
	var atStart error
	err := onElement(c.tab, c.tool, c.target.loc, lookToAct, false, func(el *foundElement) error {
		if el.page.id != page.id {
			return errDragBetweenPages(c.tool)
		}
		if err := grabbed.call(`function() { return null; }`, nil); err != nil {
			atStart = err
			return nil //nolint:nilerr // atStart carries it, see above.
		}
		err := c.dragBetween(page, start, dragEnd{el: el, from: c.target.point}, grabbed)
		el.sent = c.sent
		if c.sent && isPageGone(err) {
			atStart = err
			return nil
		}
		return err
	})
	if atStart != nil {
		return atStart
	}
	return err
}

func (c *clickRun) dragBetween(page *pageFrame, start, target dragEnd, grabbed *foundElement) (err error) {
	if target.el == nil {
		// The point counts from the visible part of the tab. It has to be there,
		// and in the page that the drag starts in.
		main := page
		for main.parent != nil {
			main = main.parent
		}
		_, view, visible, viewErr := spotIn(main, *target.from)
		if viewErr != nil {
			return viewErr
		}
		if !visible {
			return pointOutsideErr(c.tool, *target.from, view)
		}
		if _, inside, insideErr := target.spotFor(page); insideErr != nil {
			return insideErr
		} else if !inside {
			return errDragBetweenPages(c.tool)
		}
	}
	from, to, fits, err := bothInView(page, start, target)
	if err != nil {
		return err
	}
	if !fits {
		for _, end := range []dragEnd{start, target} {
			if endErr := end.checkReachable(c.tool, page); endErr != nil {
				return endErr
			}
		}
		return fmt.Errorf("%s: start and target don't fit on the screen together. Set a larger view with "+
			"browser_navigate and view, or drag in two steps.", c.tool)
	}
	draggable, err := grabbed.canStartDrag()
	if err != nil {
		return err
	}
	if start.el != nil {
		c.describe(start.el)
	}
	if beforeErr := c.before(grabbed); beforeErr != nil {
		return beforeErr
	}

	dialog, stop := watchForDialog(c.tab)
	defer stop()
	ctx, call := dialog.until(page.ctx), dialog.until(c.tab.call)
	el := *grabbed
	el.ctx = dialog.until(grabbed.ctx)
	p, err := newPointer(ctx, call, c.taken, dialog)
	if err != nil {
		return err
	}
	p.shared = c.mouse
	defer func() {
		err = errors.Join(err, p.letGo(ctx))
		c.sent = p.sent
		var taken *personActedError
		if p.sent && errors.As(err, &taken) {
			taken.done = "The drag had begun and did not reach its target; the mouse button was let go."
		}
		missing := ""
		if !p.dropped {
			missing = " The drag stopped there and did not reach its target."
		}
		err = dialog.conclude(c.tool, p.pressed > 0, missing, c.result, err)
	}()
	if err := p.hold(ctx, c.mods); err != nil {
		return err
	}
	if err := p.dragTo(ctx, call, from, to, draggable, el.delivery(c.tool, c.action())); err != nil {
		return err
	}
	if err := p.letGo(ctx); err != nil {
		return err
	}
	dialog.settle(c.tab)
	return lookForCheck(call, c.result)
}

// errDragBetweenPages refuses a drag from one embedded page into another.
func errDragBetweenPages(tool string) error {
	return fmt.Errorf("%s: start and target are in different embedded pages; dragging between them doesn't work. "+
		"Nothing was pressed.", tool)
}
