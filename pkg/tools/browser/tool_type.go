package browser

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_type ---

// TypeTool types into one field, or fills the fields of a form. How a field gets
// its contents is in form_fill.go.
type TypeTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res ManagerResolver
}

func (t *TypeTool) Name() string                 { return "browser_type" }
func (t *TypeTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *TypeTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

// Parameters has nothing in "required": a call names either one field or fields.
func (t *TypeTool) Parameters() map[string]any {
	savedLogin := func() map[string]any {
		return map[string]any{"type": "string", "enum": []string{loginUsername, loginPassword}}
	}

	// The description of the tool says what an option without a text here does.
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type": "string", "description": "CSS selector (:has-text / :text-is may end it).",
			},
			"text": map[string]any{
				"type": "string", "description": "Value to type. For Enter use browser_press_key.",
			},
			"ask_person": map[string]any{
				"type": "string", "description": "What to ask for the code, in your words.",
			},
			"clear": map[string]any{"type": "boolean", "description": "Empty the field first."},
			"slowly": map[string]any{
				"type": "boolean", "description": "One key at a time, for a field that reacts to keys.",
			},
			"saved_login": savedLogin(),
			"login_label": map[string]any{"type": "string"},
			"fields": map[string]any{
				"type":     "array",
				"maxItems": maxFormFields,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"selector": map[string]any{"type": "string"},
						"role":     map[string]any{"type": "string"},
						"name":     map[string]any{"type": "string"},
						"index":    map[string]any{"type": "integer"},
						"frame":    map[string]any{"type": "string"},
						"text":     map[string]any{"type": "string"},
						"option": map[string]any{
							"type":  []string{"string", "array"},
							"items": map[string]any{"type": "string"},
						},
						"checked":     map[string]any{"type": "boolean"},
						"saved_login": savedLogin(),
					},
				},
			},
		}),
	}
}

// NormalizeArgs drops timeout_ms next to ask_person, where agents add it by habit:
// the card has its own time.
func (t *TypeTool) NormalizeArgs(args map[string]any) map[string]any {
	if args["ask_person"] == nil {
		return args
	}
	args = maps.Clone(args)
	delete(args, "timeout_ms")
	return args
}

// parse reads the options of a call: the fields, and whether it is the single
// one that the options themselves name.
func (t *TypeTool) parse(args map[string]any) (fields []*formField, single bool, refused *tools.ToolResult) {
	if raw, ok := args["fields"]; ok {
		for _, other := range []string{"selector", "role", "name", "index", "frame", "text", "saved_login"} {
			if refused := onlyOneOf(t.Name(), args, "fields", other); refused != nil {
				return nil, false, refused
			}
		}
		fields, err := parseFormFields(t.Name(), raw)
		if err != nil {
			return nil, false, tools.ErrorResult(err.Error())
		}
		return fields, false, nil
	}

	if refused := onlyOneOf(t.Name(), args, "text", "saved_login"); refused != nil {
		return nil, true, refused
	}
	// This also says that text is no way to name the field.
	if _, err := parseLocatorArgs(t.Name(), args, false); err != nil {
		return nil, true, tools.ErrorResult(err.Error())
	}
	entry := maps.Clone(args)
	if empty, _ := args["clear"].(bool); empty && args["text"] == nil && args["saved_login"] == nil {
		entry["text"] = "" // only empty the field
	}
	f := &formField{state: fieldNotTried}
	if reason := f.parse(t.Name(), entry); reason != "" {
		if f.what == "" && !f.loc.empty() {
			reason = "say what to type with text, saved_login or fields"
		}
		reason = strings.TrimRight(strings.TrimPrefix(reason, t.Name()+": "), ".")
		return nil, true, tools.ErrorResult(fmt.Sprintf("%s: %s. Nothing was typed.", t.Name(), reason))
	}
	return []*formField{f}, true, nil
}

func (t *TypeTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	words, asked, refused := personAsk(t.Name(), args, "text", "saved_login", "fields")
	if refused != nil {
		return refused
	}
	if asked {
		return t.askForCode(ctx, args, words)
	}
	fields, single, refused := t.parse(args)
	if refused != nil {
		return refused
	}
	slowly, _ := args["slowly"].(bool)
	if slowly && slices.ContainsFunc(fields, func(f *formField) bool { return f.what == "saved_login" }) {
		// The site is checked in the same moment in which the whole value goes in.
		return optionsExclude(t.Name(), "slowly", "saved_login")
	}
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, key, owner := scope.mgr, scope.key, scope.owner
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	// Resolve ownership and human control before taking the write lease.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	if err := checkFormPermissions(ctx, t.Name(), fields); err != nil {
		return tools.ErrorResult(err.Error())
	}
	label, _ := args["login_label"].(string)
	clearFirst, _ := args["clear"].(bool)
	ff := &formFill{single: single, fields: fields, clear: clearFirst, slowly: slowly}
	// Each round but the first needs a person's answer; without one it ends.
	for {
		result := t.fillWithLease(ctx, scope, label, ff)
		if !t.loginApproved(ctx, scope, ff, args) {
			return result
		}
		if held := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); held != nil {
			return held
		}
		ff.tryAgain()
	}
}

// fillWithLease fills the fields of ff while no other turn can act in the tab.
func (t *TypeTool) fillWithLease(ctx context.Context, scope turnScope, label string, ff *formFill) *tools.ToolResult {
	mgr, key, owner, sid := scope.mgr, scope.key, scope.owner, scope.sid
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// Log the attempt after admission but before page work, including failures.
	if !ff.again {
		t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))
	}
	tabCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	return t.fillIn(ctx, scope, tabCtx, label, ff)
}

// fillIn fills the fields of ff in the tab. The caller holds the write lease.
func (t *TypeTool) fillIn(ctx context.Context, scope turnScope, tab context.Context, label string, ff *formFill) *tools.ToolResult {
	mgr, key, owner, sid := scope.mgr, scope.key, scope.owner, scope.sid
	// A form gets a second more for each field.
	c, cancel := startTabCall(mgr, ctx, tab, mgr.PageTimeout()+time.Duration(len(ff.fields)-1)*time.Second)
	defer cancel()
	dialog, stopWatch := watchForDialog(c)
	defer stopWatch()
	c.call = dialog.until(c.call)

	ff.tool, ff.c, ff.sid, ff.dialog = t.Name(), c, sid, dialog
	ff.login = newSavedLogin(ctx, c.tab, t.Name(), t.res, key, &t.browserAudit, label)
	ff.stop = func() bool { return personTookWheel(ctx, mgr, key, owner) }
	ff.handOver = func(err error) *tools.ToolResult {
		return handOverCheck(ctx, mgr, key, owner, sid, t.Name(), &t.browserAudit, err)
	}
	if err := ff.run(); err != nil {
		return tools.ErrorResult(err.Error())
	}
	if ff.fields[0].state == fieldFilled {
		mgr.NoteActivation(sid, "typing")
	}
	if ff.single {
		return ff.singleResult()
	}
	return ff.result()
}

// singleResult is the result for the one field that the options of the call name.
// It says what the field holds only when that is not what was typed.
func (ff *formFill) singleResult() *tools.ToolResult {
	f, stopped := ff.fields[0], ff.stopped
	if stopped == nil {
		result := map[string]any{}
		switch f.what {
		case "ask_person":
			result["state"] = string(f.state)
			if len(f.unticked) > 0 {
				result["unticked"] = f.unticked
			}
		case "saved_login":
			result["state"] = string(f.state)
		default:
			result["cleared"] = f.emptied
		}
		if f.hasShows {
			result["shows"] = f.shows
		}
		if f.place != "" {
			result["in"] = f.place
		}
		if ff.opened != nil {
			result["dialog"] = ff.dialogNote()
		}
		addCheck(result, ff.check)
		return ff.marked(result, func(result map[string]any) *tools.ToolResult {
			out := jsonResult(result)
			if f.what == "ask_person" && f.state == fieldFilled {
				out.Hint = hintStart + codeDoneHint
				if len(f.unticked) > 0 {
					out.Hint += untickedHint
				}
				out.Hint += afterCodeHint
			}
			return out
		})
	}

	if handed := ff.handOver(stopped); handed != nil {
		if f.state == fieldFilled {
			handed.ForLLM += " The field was filled before that."
		}
		return handed
	}
	var whole codeError
	if errors.As(stopped, &whole) && stopped.Error() == whole.Error() {
		return tools.ErrorResult(ff.tool + ": " + whole.Error())
	}
	return tools.ErrorResult(ff.reason(f, stopped) + ".")
}
