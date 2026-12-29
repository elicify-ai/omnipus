package browser

import (
	"context"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Selecting options in a form field.

type SelectOptionTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *SelectOptionTool) Name() string                 { return "browser_select_option" }
func (t *SelectOptionTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *SelectOptionTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *SelectOptionTool) Parameters() map[string]any {
	props := withRoleNameParams(map[string]any{
		"selector": map[string]any{"type": "string", "description": "CSS selector (:has-text / :text-is may end it)."},
		"text":     map[string]any{"type": "string", "description": "Visible words (case-insensitive)."},
	})
	for name, description := range map[string]string{
		"label": "Visible text or list.",
		"value": "Value attribute or list.",
	} {
		props[name] = map[string]any{
			"type":        []string{"string", "array"},
			"items":       map[string]any{"type": "string"},
			"description": description,
		}
	}
	return map[string]any{"type": "object", "properties": props}
}

// stringOrStringArray reads a parameter that may be a single string or an
// array of strings. present distinguishes "absent" from "supplied empty" — the
// second is a caller error and must not be read as the first.
func stringOrStringArray(args map[string]any, key string) (vals []string, present bool, err error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, false, nil
	}
	switch v := raw.(type) {
	case string:
		return []string{v}, true, nil
	case []string:
		return v, true, nil
	case []any:
		out := make([]string, 0, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, true, fmt.Errorf("`%s[%d]` must be a string, got %T", key, i, item)
			}
			out = append(out, s)
		}
		return out, true, nil
	default:
		return nil, true, fmt.Errorf("`%s` must be a string or an array of strings, got %T", key, raw)
	}
}

// selectOutcome is what the in-page script reports back. Every failure mode is
// a NAMED code rather than a bare false, because the three of them need three
// different agent-facing messages and a boolean cannot carry that.
type selectOutcome struct {
	// Code is "", "not_a_select", "zero_options" or "unmatched".
	Code string `json:"code"`
	// Unmatched carries the requested entries that matched no option. Only
	// meaningful for Code == "unmatched".
	Unmatched []string `json:"unmatched"`
	// Selected is the visible text of every option now selected.
	Selected []string `json:"selected"`
	// Possible is what the unmatched entries could have been.
	Possible []string `json:"possible"`
	// Multiple reports whether the element is a multi-select.
	Multiple bool `json:"multiple"`
	// Tag is the element's tag name, for the not_a_select message.
	Tag string `json:"tag"`
}

// selectOptionScript resolves the requested entries and applies them
// ALL-OR-NOTHING. The all-or-nothing rule lives inside the page, in one
// evaluation, deliberately: splitting "check" and "apply" into two requests
// would leave a window in which the page mutates between them and a partial
// application becomes possible again.
//
// It dispatches `input` then `change`, both bubbling, which is the pair
// framework listeners bind to. Assigning `.selected` alone fires neither.
const selectOptionScript = `function(by, wanted) {
  const el = this;
  if (el.tagName !== "SELECT") {
    return {code: "not_a_select", tag: el.tagName.toLowerCase(), unmatched: [], selected: [], multiple: false};
  }
  const opts = Array.from(el.options);
  if (opts.length === 0) {
    return {code: "zero_options", tag: "select", unmatched: [], selected: [], multiple: el.multiple};
  }
  const norm = (s) => (s == null ? "" : String(s)).trim();
  const chosen = [];
  const unmatched = [];
  for (const w of wanted) {
    const hit = opts.find((o) => (by === "value" ? norm(o.value) === norm(w) : norm(o.textContent) === norm(w)));
    if (hit) { chosen.push(hit); } else { unmatched.push(w); }
  }
  if (unmatched.length > 0) {
    const possible = opts.map((o) => (by === "value" ? o.value : norm(o.textContent)));
    return {code: "unmatched", tag: "select", unmatched: unmatched, possible: possible, selected: [], multiple: el.multiple};
  }
  if (!el.multiple && chosen.length > 1) {
    return {code: "one_only", tag: "select", unmatched: wanted.slice(1), selected: [], multiple: false};
  }
  for (const o of opts) { o.selected = false; }
  for (const o of chosen) { o.selected = true; }
  el.dispatchEvent(new Event("input", {bubbles: true}));
  el.dispatchEvent(new Event("change", {bubbles: true}));
  return {
    code: "",
    tag: "select",
    unmatched: [],
    selected: Array.from(el.selectedOptions).map((o) => norm(o.textContent)),
    multiple: el.multiple,
  };
}`

func (t *SelectOptionTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	values, hasValue, verr := stringOrStringArray(args, "value")
	if verr != nil {
		return tools.ErrorResult(t.Name() + ": " + verr.Error())
	}
	labels, hasLabel, lerr := stringOrStringArray(args, "label")
	if lerr != nil {
		return tools.ErrorResult(t.Name() + ": " + lerr.Error())
	}
	switch {
	case hasValue && hasLabel:
		// The same contract the Locator matrix applies to locators: name the
		// offending fields, never pick a winner.
		return tools.ErrorResult((&ErrLocatorConflict{
			Fields: []string{"value", "label"},
			Tool:   t.Name(),
			Reason: "an option is named EITHER by its value attribute OR by its visible label",
		}).Error())
	case !hasValue && !hasLabel:
		return tools.ErrorResult(t.Name() + ": supply `label` (the option's visible text) or `value` (its value attribute)")
	}
	by, wanted := "label", labels
	if hasValue {
		by, wanted = "value", values
	}
	if len(wanted) == 0 {
		return tools.ErrorResult(fmt.Sprintf("%s: `%s` was supplied but empty; name at least one option", t.Name(), by))
	}

	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))

	loc, err := parseLocatorArgs(t.Name(), args, true)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	tab, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	c, cancel := startTabCall(mgr, ctx, tab, mgr.PageTimeout())
	defer cancel()
	dialog, stopWatch := watchForDialog(c)
	defer stopWatch()
	c.call = dialog.until(c.call)

	var out selectOutcome
	sent := false
	result := map[string]any{"success": true, "selector": displayLocator(loc)}
	err = onElement(c, t.Name(), loc, lookToAct, true, func(el *foundElement) error {
		el.addPlace(result)
		var chooseErr error
		c.change.act()
		out, chooseErr = chooseOptions(el, t.Name(), by, wanted)
		sent = el.sent
		return chooseErr
	})
	answered := err == nil
	if answered || !sent || behindDialog(dialog, err) {
		err = dialog.conclude(t.Name(), sent, "", result, err)
	}
	if err != nil {
		return tools.ErrorResult(c.actionError(sid, t.Name(), loc, err))
	}
	if answered { // the page can't say what is chosen while its dialog is open
		result["selected"], result["multiple"] = out.Selected, out.Multiple
	}
	return jsonResult(result)
}

// maxListedOptions is how many options of a dropdown a refusal names.
const maxListedOptions = 100

// chooseOptions chooses options of a dropdown by their "label" or their
// "value". Either all of wanted are chosen or nothing changes.
func chooseOptions(el *foundElement, tool, by string, wanted []string) (selectOutcome, error) {
	el.sent = true
	var out selectOutcome
	if err := el.call(selectOptionScript, &out, by, wanted); err != nil {
		return out, err
	}
	display := displayLocator(el.loc)
	switch out.Code {
	case "not_a_select":
		return out, fmt.Errorf("%s: %q is a <%s>, not a <select>. This tool drives dropdowns; use browser_click for a "+
			"custom listbox built from divs.", tool, display, out.Tag)
	case "zero_options":
		return out, fmt.Errorf("%s: the <select> %q has no <option> elements, so there is nothing to choose. It is "+
			"probably still being populated — wait for an option to appear (browser_wait) and retry.", tool, display)
	case "one_only":
		return out, fmt.Errorf("%s: %s takes only one option, %d were named. Nothing was changed.",
			tool, el.loc, len(wanted))
	case "unmatched":
		possible := out.Possible[:min(len(out.Possible), maxListedOptions)]
		list := quoteAll(possible)
		if more := len(out.Possible) - len(possible); more > 0 {
			list += fmt.Sprintf(" and %d more", more)
		}
		return out, fmt.Errorf("%s: %s has no value %s. Possible: %s. Nothing was changed.",
			tool, el.loc, quoteAll(out.Unmatched), list)
	}
	return out, nil
}
