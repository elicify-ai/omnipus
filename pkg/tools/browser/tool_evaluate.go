package browser

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// EvaluateTool executes JavaScript in the page context. Registration is
// unconditional; executeEnabled separately controls whether execution is
// enabled on this installation, in addition to the agent's tool permission.
type EvaluateTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res            ManagerResolver
	executeEnabled bool
}

func (t *EvaluateTool) Name() string                 { return "browser_evaluate" }
func (t *EvaluateTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *EvaluateTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *EvaluateTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"js": map[string]any{"type": "string", "description": "JavaScript expression to evaluate."},
			"frame": map[string]any{
				"type":        "string",
				"description": "Part of an embedded page's title, name or url; \"top\" = main page.",
			},
		},
		"required": []string{"js"},
	}
}

func (t *EvaluateTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	// Check the installation setting before executing any page script.
	if !t.executeEnabled {
		return tools.ErrorResult(
			"browser_evaluate: disabled — set sandbox.browser_evaluate_enabled=true in config to enable",
		)
	}

	js, _ := args["js"].(string)
	if js == "" {
		return tools.ErrorResult("browser_evaluate: 'js' parameter is required")
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	// Resolve ownership and human control before taking the write lease.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// Log the attempt after admission but before page work, including failures.
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))

	tabCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_evaluate: %s", err))
	}

	forgetConfirmedSignIn(tabCtx)
	c, timeoutCancel := startTabCall(mgr, ctx, tabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	var value scriptValue
	if frame, _ := args["frame"].(string); frame == "" {
		c.change.act()
		value, err = runScript(c.call, js, "")
	} else {
		var pages *pageFrames
		var page *pageFrame
		var done func()
		if pages, page, done, err = openPage(c, "browser_evaluate", frame); err == nil {
			defer done()
			world := ""
			if page.parent != nil && page.session == nil {
				world, err = pages.worldOf(page)
			}
			if err == nil {
				c.change.act()
				value, err = runScript(page.ctx, js, world)
			}
		}
	}
	// What the page shows by now may be what the person types.
	if personTookWheel(ctx, mgr, key, owner) {
		return tools.ErrorResult(t.Name() + ": a person took the browser while the script ran. What it returned was " +
			"thrown away; what it did to the page stays.")
	}
	if err != nil {
		return tools.ErrorResult(c.pageError(sid, t.Name(), err))
	}

	return scriptResult(ctx, t.Name(), value)
}

// scriptValue is what a script of the agent returned.
type scriptValue struct {
	// data is the value as JSON, nil when it can't be passed on.
	data []byte
	// kind names a value that can't be passed on: "a function".
	kind string
}

// scriptObjects is the group of the handles that scripts of the agent leave.
const scriptObjects = "omnipus-script-result"

// asDataJS runs on an object that a script returned. It returns the object as
// JSON, or names what in it is not plain data. JSON alone would turn an element
// or a Map into {}.
const asDataJS = `function() {
  var kind = '';
  function unlike(v) {
    if (typeof v === 'bigint') { return 'the number ' + v + 'n'; }
    if (typeof v !== 'object' || v === null || Array.isArray(v)) { return ''; }
    if (typeof v.nodeType === 'number' && typeof v.nodeName === 'string') {
      return v.nodeType === 1 ? 'an element <' + v.localName + '>' : 'a part of the page (' + v.nodeName + ')';
    }
    if (v.window === v) { return 'the window of the page'; }
    var proto = Object.getPrototypeOf(v);
    if (proto === null || Object.getPrototypeOf(proto) === null || Object.keys(v).length > 0) { return ''; }
    var name = v.constructor && v.constructor.name;
    return name ? 'an object of the kind ' + name : 'an object without readable values';
  }
  try {
    var text = JSON.stringify(this, function(key, v) {
      if (kind === '') { kind = unlike(v); }
      return kind === '' ? v : undefined;
    });
    if (kind === '' && text === undefined) { kind = 'nothing'; }
    if (kind === '' && text === '{}' && Object.keys(this).length > 0) { kind = 'an object without readable values'; }
    return kind === '' ? {text: text} : {kind: kind};
  } catch (e) {
    if (kind !== '') { return {kind: kind}; }
    if (e instanceof TypeError && /circular|cyclic/i.test(e.message)) { return {kind: 'an object that refers to itself'}; }
    return {kind: 'an object that cannot be read (' + e + ')'};
  }
}`

// runScript runs a script in the page that ctx reaches and waits for a promise.
// world is the id of the world to run it in, "" for the page's own.
func runScript(ctx context.Context, js, world string) (scriptValue, error) {
	yes := true
	r, err := ask(ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: js, AwaitPromise: &yes, UniqueContextID: world, ObjectGroup: scriptObjects,
	})
	if err != nil {
		return scriptValue{}, unreadableResult(err)
	}
	if r.ExceptionDetails != nil {
		return scriptValue{}, &chromedp.ExceptionError{ExceptionDetails: r.ExceptionDetails}
	}
	v := r.Result
	switch {
	case v == nil || v.Type == runtime.RemoteObjectTypeUndefined:
		return scriptValue{kind: "nothing"}, nil
	case v.Type == runtime.RemoteObjectTypeFunction:
		return scriptValue{kind: "a function"}, nil
	case v.Subtype == runtime.RemoteObjectSubtypeNull:
		return scriptValue{data: []byte("null")}, nil
	case v.UnserializableValue != "":
		return scriptValue{kind: "the number " + string(v.UnserializableValue)}, nil
	case v.ObjectID == "" && v.Value != nil:
		return scriptValue{data: v.Value}, nil
	case v.ObjectID == "":
		return scriptValue{kind: "a value of the kind " + string(v.Type)}, nil
	}
	defer func() {
		// The page frees the object when it goes away, if not now.
		_ = runTab(ctx, newTabCommand(runtime.ReleaseObjectGroup,
			runtime.ReleaseObjectGroupParams{ObjectGroup: scriptObjects}))
	}()
	var out struct{ Text, Kind string }
	if err := callOn(ctx, v.ObjectID, asDataJS, &out); err != nil {
		return scriptValue{}, unreadableResult(err)
	}
	if out.Kind != "" {
		return scriptValue{kind: out.Kind}, nil
	}
	return scriptValue{data: []byte(out.Text)}, nil
}

var errUnreadableResult = errors.New("browser_evaluate: the script ran, but its result could not be processed, " +
	"so it is not known what it returned.")

// unreadableResult returns errUnreadableResult when the browser answered and the
// answer could not be decoded, and err itself in every other case.
func unreadableResult(err error) error {
	// chromedp returns the error of its decoder for the answer to a command as it
	// is. The value that a function returned is decoded with encoding/json.
	var meaning *jsonv2.SemanticError
	var syntax *jsontext.SyntacticError
	var kind *json.UnmarshalTypeError
	undecoded := errors.As(err, &meaning) || errors.As(err, &syntax) || errors.As(err, &kind)
	// A lost connection can have such an error as its reason. chromedp wraps
	// context.Canceled with it: this command got no answer.
	if !undecoded || errors.Is(err, context.Canceled) {
		return err
	}
	logger.WarnCF("browser", "The result of a script could not be decoded", map[string]any{"error": err.Error()})
	return errUnreadableResult
}

// scriptResult is the result of the tool for a value.
func scriptResult(ctx context.Context, tool string, v scriptValue) *tools.ToolResult {
	if v.kind != "" {
		return jsonResult(map[string]any{
			"result": nil,
			"note": fmt.Sprintf("%s: the script returned %s, which can't be passed on. Return its text or single values.",
				tool, v.kind),
		})
	}
	// A text is counted and cut as text, everything else as JSON.
	text := string(v.data)
	isText := json.Unmarshal(v.data, &text) == nil
	total := utf8.RuneCountInString(text)
	result, err := fitText(ctx, func(limit int) (*tools.ToolResult, int, error) {
		if total <= limit {
			return textResult(map[string]any{"result": json.RawMessage(v.data)}), total, nil
		}
		result := map[string]any{"result": text[:byteOffset(text, limit)], "truncated": true, "total": total}
		if !isText {
			result["note"] = "result is the beginning of the data as JSON text"
		}
		return markCut(textResult(result), true), limit, nil
	})
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", tool, err))
	}
	return result
}
