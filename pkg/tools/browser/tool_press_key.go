package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Keyboard input to a located element or the focused document.

type PressKeyTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *PressKeyTool) Name() string                 { return "browser_press_key" }
func (t *PressKeyTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *PressKeyTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *PressKeyTool) Parameters() map[string]any {
	props := elementParams()
	props["key"] = map[string]any{
		"type":        "string",
		"description": "Key or combination, e.g. \"Enter\", \"F5\", \"Ctrl+Shift+K\", \"?\".",
	}
	return map[string]any{"type": "object", "properties": props, "required": []string{"key"}}
}

// focusedElementScript reports a short description of the focused element, or
// null when focus is on the body (i.e. nothing is really focused).
const focusedElementScript = `function() {
  const doc = this.ownerDocument || document;
  let el = doc.activeElement;
  while (el && el.shadowRoot && el.shadowRoot.activeElement) { el = el.shadowRoot.activeElement; }
  if (!el || el === doc.body || el === doc.documentElement) { return null; }
  const id = el.id ? "#" + el.id : "";
  const name = el.getAttribute("name") ? "[name=" + el.getAttribute("name") + "]" : "";
  return el.tagName.toLowerCase() + id + name;
}`

func (t *PressKeyTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	spec, _ := args["key"].(string)
	if strings.TrimSpace(spec) == "" {
		return tools.ErrorResult(t.Name() + ": 'key' parameter is required")
	}
	sign, mods, err := parseKeySpec(spec)
	if err != nil {
		return tools.ErrorResult(t.Name() + ": " + err.Error())
	}
	loc, err := parseLocatorArgs(t.Name(), args, true)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if loc.empty() && (loc.Frame != "" || loc.Index != nil) {
		return tools.ErrorResult(t.Name() + ": frame and index need selector, text, or role with name. Nothing was done.")
	}

	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	// The no-locator call takes the lease exactly like the located one. Only
	// the actionability check is skipped — a keystroke to the document
	// is still a page mutation and still contends with another writer.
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

	result := map[string]any{"success": true, "key": spec, "target": "the focused element"}
	taken := never // the key goes to whatever has the focus
	if !loc.empty() {
		taken = mgr.personActsAfter(sid)
	}
	run := keyRun{
		tool: t.Name(), action: "the key " + spec, key: sign, mods: mods, loc: loc, tab: c, result: result,
		taken: taken, mouse: c.mouse(sid),
	}
	if err := run.run(); err != nil {
		if stopped := stoppedByPerson(t.Name(), err); stopped != nil {
			return stopped
		}
		if handedOver := handOverCheck(ctx, mgr, key, owner, sid, t.Name(), &t.browserAudit, err); handedOver != nil {
			return handedOver
		}
		return tools.ErrorResult(c.inputError(sid, t.Name(), run.action, loc, run.sent, err))
	}
	if !loc.empty() {
		result["target"] = displayLocator(loc)
	}
	if note := browserShortcutNote(sign, mods); note != "" {
		result["note"] = note
	}
	switch {
	case result["dialog"] != nil:
		// The page can't say what has the focus while its dialog is open.
	case !run.focusRead:
		// Unknown.
	case run.focused == nil:
		// Explicit null, not an omitted field. "absent" and
		// "nothing was focused" must not look the same to the model.
		result["focused_element"] = nil
	default:
		result["focused_element"] = *run.focused
	}
	return jsonResult(result)
}

// keyRun is one call at work.
type keyRun struct {
	tool string
	// action names the key in a message.
	action string
	key    string
	mods   []chromedp.Modifier
	loc    Locator
	tab    tabCall
	// taken reports that a person acted in the tab.
	taken func() bool
	mouse sharedMouse
	// result collects what the agent should know.
	result map[string]any
	// sent is set with the first input: from then on something was done.
	sent bool
	// focused describes the element that holds the focus afterwards, nil when
	// none does. focusRead is false when it could not be found out.
	focused   *string
	focusRead bool
}

func (k *keyRun) run() error {
	if k.loc.empty() {
		return k.pressAtFocus()
	}
	return onElement(k.tab, k.tool, k.loc, lookToAct, false, func(el *foundElement) error {
		if err := waitElementReady(el, k.tool); err != nil {
			return err
		}
		if err := refuseCheck(k.tab.call, el); err != nil {
			return err
		}
		if err := goOn(el.ctx, k.taken); err != nil {
			return err
		}
		// Not by a click: on a button that would be an action of its own.
		if _, err := ask(el.ctx, dom.Focus, dom.FocusParams{ObjectID: el.id}); err != nil {
			return err
		}
		el.addPlace(k.result)
		err := k.press(el.ctx, el, func(el *foundElement, call context.Context) {
			k.focusRead = el.call(focusedElementScript, &k.focused) == nil
			if !k.focusRead && el.page.parent == nil {
				k.readFocus(call) // the key opened another page
			}
		})
		el.sent = k.sent
		return err
	})
}

// focusHolderJS returns the element that gets the keys of a page. Without a focus
// the page itself gets them; its <head> stands for it, because nothing embedded
// in the page is inside that.
const focusHolderJS = `function() {
  var el = this.activeElement;
  while (el && el.shadowRoot && el.shadowRoot.activeElement) { el = el.shadowRoot.activeElement; }
  if (el && el !== this.body && el !== this.documentElement) { return el; }
  return this.head || this.documentElement;
}`

// pressAtFocus sends the key to whatever holds the focus in the tab.
func (k *keyRun) pressAtFocus() error {
	_, main, done, err := openPage(k.tab, k.tool, frameTop)
	if errors.Is(err, context.DeadlineExceeded) {
		return &TabNotAnsweringError{Tool: k.tool, Display: "the focused element"}
	}
	if err != nil {
		return err
	}
	defer done()
	id, err := callForObject(main.ctx, main.doc, focusHolderJS)
	if err != nil {
		return err
	}
	el := &foundElement{ctx: main.ctx, id: id, page: main}
	if err := refuseCheck(k.tab.call, el); err != nil {
		return err
	}
	return k.press(k.tab.call, el, func(_ *foundElement, call context.Context) { k.readFocus(call) })
}

// press sends the key and looks at the page after it. ctx gets the key, target is
// in the page that has to see it. focus reads where the focus is then.
func (k *keyRun) press(ctx context.Context, target *foundElement,
	focus func(el *foundElement, call context.Context),
) (err error) {
	dialog, stop := watchForDialog(k.tab)
	defer stop()
	ctx, call := dialog.until(ctx), dialog.until(k.tab.call)
	el := *target
	el.ctx = dialog.until(target.ctx)
	p, err := newPointer(ctx, call, k.taken, dialog)
	if err != nil {
		return err
	}
	p.shared = k.mouse
	defer func() { err = dialog.conclude(k.tool, p.pressed > 0, "", k.result, err) }()
	err = p.stroke(ctx, k.key, k.mods, el.delivery(k.tool, k.action))
	k.sent = p.sent
	var taken *personActedError
	if p.sent && errors.As(err, &taken) {
		taken.done = "The held keys were pressed and let go; the key itself did not go out."
	}
	if err != nil {
		return err
	}
	dialog.settle(k.tab)
	focus(&el, call)
	return lookForCheck(call, k.result)
}

// readFocus reads the focus of the tab AFTER the key. An agent whose Enter did
// nothing needs to know where the key went, and a Tab moves the focus. Not being
// able to read it is no failure of the call: the key was sent, and a retry would
// send it twice.
func (k *keyRun) readFocus(call context.Context) {
	limit, cancel := context.WithTimeout(call, checkTimeout)
	defer cancel()
	k.focusRead = runTab(limit, evaluateScript("("+focusedElementScript+").call(document)", &k.focused)) == nil
}
