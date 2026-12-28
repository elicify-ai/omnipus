package browser

// type_clear_e2e_test.go — issue #2306's contract, against real Chrome.
//
// THE FAULT: browser_type{clear:true} errored AND wrote the literal string
// "undefined" into the field. Cause, verified at the wire level against the
// pinned module versions: chromedp v0.15.1 marshals every CallFunctionOn
// argument with the experimental go-json-experiment library, and
// runtime.CallArgument's `value` field carries `omitempty,omitzero` — so an
// empty-string argument is DROPPED on the wire (the CallArgument arrives as
// {}). Chrome then passes undefined into its setAttribute page function,
// `this.value = undefined` coerces to the string "undefined", and chromedp's
// own read-back check fails with "could not set value on node N".
//
// THE FIX UNDER TEST: clearTargetValue (tools.go) — an argument-free script
// with the selector embedded via json.Marshal that clears the field the way a
// person would (.value for INPUT/TEXTAREA/SELECT, textContent for
// contenteditable), dispatches the same bubbled input and change events
// chromedp's own SetValue dispatches, and read-backs the result. With
// clear:true and an EMPTY text the call is clear-only; SendKeys is skipped.
//
// Every test here FAILS on the pre-fix code (the tool errors and the field
// reads "undefined...") and PASSES after. Each asserts BOTH halves of the
// requirement: the field's final value, and that the page's own input/change
// listeners saw the cleared state — a framework like React must observe the
// clear, not only the DOM mutation.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// jsString renders a Go string as a JavaScript literal safe to embed in an
// evaluated script. Never fmt.Sprintf("%q") — Go's quoting is not JavaScript's
// and differs on exactly the inputs (lone surrogates, \x escapes) an attacker
// would reach for. Test-local since the product helper is gone from this
// package; the tests keep their own small copy.
func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// typeClearFixtureHTML — one input, one textarea and one contenteditable div,
// all pre-filled with "stale" text, each with input AND change listeners that
// record {id, type, value} into window.__events. The listeners are the React
// proxy: if the clear reaches only the DOM value and not the events, the
// recorded stream exposes it.
const typeClearFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Type Clear Fixture</title></head>
<body>
  <input id="f" value="stale">
  <textarea id="ta">stale-ta</textarea>
  <div id="ce" contenteditable="true">stale-ce</div>
  <script>
    window.__events = [];
    ["f", "ta", "ce"].forEach(function (id) {
      var el = document.getElementById(id);
      ["input", "change"].forEach(function (t) {
        el.addEventListener(t, function () {
          var v = el.isContentEditable ? el.textContent : el.value;
          window.__events.push({id: id, type: t, value: v});
        });
      });
    });
  </script>
</body>
</html>`

// fieldValue reads the field's user-visible value back through the page:
// .value for form fields, textContent for contenteditable.
func fieldValue(t *testing.T, mgr *BrowserManager, selector string) string {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var raw string
	require.NoError(t, runTab(tabCtx, evaluateScript(
		`(function(){
		  var el = document.querySelector(`+jsString(selector)+`);
		  if (!el) { return "<missing>"; }
		  return el.isContentEditable ? el.textContent : el.value;
		})()`, &raw)))
	return raw
}

// recordedEvents reads window.__events back through the page.
func recordedEvents(t *testing.T, mgr *BrowserManager) []map[string]any {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var raw string
	require.NoError(t, runTab(tabCtx, evaluateScript(`JSON.stringify(window.__events)`, &raw)))
	var events []map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &events), "events must be a JSON array; got %s", raw)
	return events
}

// assertSawClearedState asserts the listener stream contains an input event
// whose value is the EMPTY string — the page's own handlers observed the
// cleared field, which is what a framework needs to stay consistent.
func assertSawClearedState(t *testing.T, events []map[string]any, id string) {
	t.Helper()
	for _, e := range events {
		if e["id"] == id && e["type"] == "input" && e["value"] == "" {
			return
		}
	}
	t.Errorf("no input listener on %s ever observed the EMPTY value — a framework would not know the "+
		"field was cleared; events: %v", id, events)
}

func typeClearPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// TestTypeClear_E2E_InputClearsThenTypes — requirement (a) on an <input>:
// clear:true empties the field and then types the new text, the tool does not
// error, the value holds ONLY the new text, and the page's listeners saw the
// empty state (and then the keystrokes).
func TestTypeClear_E2E_InputClearsThenTypes(t *testing.T) {
	registry, mgr := typeClearPage(t)

	res := mustGetTool(t, registry, "browser_type").
		Execute(context.Background(), map[string]any{"selector": "#f", "text": "fresh", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear:true must succeed on an input; got: %s", res.ForLLM)

	assert.Equal(t, "fresh", fieldValue(t, mgr, "#f"),
		"the field must hold exactly the new text — never %q (the #2306 corruption)", fieldValue(t, mgr, "#f"))

	events := recordedEvents(t, mgr)
	assertSawClearedState(t, events, "f")
	var sawTyped bool
	for _, e := range events {
		if e["id"] == "f" && e["type"] == "input" && e["value"] == "fresh" {
			sawTyped = true
		}
	}
	assert.True(t, sawTyped, "the listeners must also see the typed text arrive; events: %v", events)
	for _, e := range events {
		if v, ok := e["value"].(string); ok && strings.Contains(v, "undefined") {
			t.Errorf("the literal string %q reached the field — the #2306 corruption; events: %v", "undefined", events)
		}
	}
}

// TestTypeClear_E2E_TextareaAndContenteditableClearThenType — requirement (a)
// across element kinds: textarea clears by .value, contenteditable clears its
// rendered text; both then hold only the new text, and their listeners saw
// the empty state.
func TestTypeClear_E2E_TextareaAndContenteditableClearThenType(t *testing.T) {
	registry, mgr := typeClearPage(t)

	typeTool := mustGetTool(t, registry, "browser_type")
	res := typeTool.Execute(context.Background(), map[string]any{"selector": "#ta", "text": "fresh-ta", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear:true must succeed on a textarea; got: %s", res.ForLLM)
	assert.Equal(t, "fresh-ta", fieldValue(t, mgr, "#ta"))

	res = typeTool.Execute(context.Background(), map[string]any{"selector": "#ce", "text": "fresh-ce", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear:true must succeed on a contenteditable; got: %s", res.ForLLM)
	assert.Equal(t, "fresh-ce", strings.TrimSpace(fieldValue(t, mgr, "#ce")),
		"the contenteditable must hold exactly the new text; got %q", fieldValue(t, mgr, "#ce"))

	events := recordedEvents(t, mgr)
	assertSawClearedState(t, events, "ta")
	assertSawClearedState(t, events, "ce")
	for _, e := range events {
		if v, ok := e["value"].(string); ok && strings.Contains(v, "undefined") {
			t.Errorf("the literal string %q reached a field — the #2306 corruption; events: %v", "undefined", events)
		}
	}
}

// TestTypeClear_E2E_ClearWithEmptyTextEmptiesOnly — requirement (b): clear:true
// with an empty text empties the field and types nothing; the call must not
// error and the listeners must still see the clear.
func TestTypeClear_E2E_ClearWithEmptyTextEmptiesOnly(t *testing.T) {
	registry, mgr := typeClearPage(t)

	typeTool := mustGetTool(t, registry, "browser_type")
	res := typeTool.Execute(context.Background(), map[string]any{"selector": "#f", "text": "", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear:true with no text must succeed and just empty the field; got: %s", res.ForLLM)
	assert.Equal(t, "", fieldValue(t, mgr, "#f"))

	res = typeTool.Execute(context.Background(), map[string]any{"selector": "#ce", "text": "", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear:true with no text must succeed on a contenteditable; got: %s", res.ForLLM)
	assert.Equal(t, "", strings.TrimSpace(fieldValue(t, mgr, "#ce")))

	events := recordedEvents(t, mgr)
	assertSawClearedState(t, events, "f")
	assertSawClearedState(t, events, "ce")
}

// ---------------------------------------------------------------------------
// The React controlled-input model — the fix-round-1 contract.
//
// A real controlled input survives the plain `el.value = ''` clear in the
// TOOL's own read-back but breaks a render later: react-dom installs an OWN
// `value` property on the element whose setter records what script writes,
// and its change-event system drops an `input` event whose value equals that
// last recorded value ("no change"). The clear event is therefore never
// delivered to the page's state, the state keeps the old text, and the NEXT
// render writes the old text back into the field — proved against the repo's
// React 19 (react-trial/result.log: as-built clear-only → state "old", field
// after re-render "old"; native setter → state "", field "").
//
// typeClearReactFixtureHTML models that machinery in a few lines instead of
// bundling React:
//
//   - trackValue() IS react-dom's inputValueTracking: an own `value`
//     property whose setter delegates to the prototype setter and records
//     the value JS wrote.
//   - the input listener IS react-dom's ChangeEventPlugin dedupe: it runs
//     the state update ONLY when the current (prototype-read) value differs
//     from the last tracked value.
//   - render() IS the controlled re-render: it writes the state back into
//     the field through the wrapped property, exactly as react-dom does.
//
// The oracle is the MODELLED STATE plus the field AFTER a forced re-render —
// not the tool's own read-back, which passes in both worlds and is what hid
// the fault.
// ---------------------------------------------------------------------------

const typeClearReactFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Type Clear React Model Fixture</title></head>
<body>
  <input id="f" value="old">
  <textarea id="ta">old-ta</textarea>
  <script>
    window.__state = {f: "old", ta: "old-ta"};

    function trackValue(el) {
      var desc = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value");
      var lastValue = desc.get.call(el);
      Object.defineProperty(el, "value", {
        configurable: true,
        get: function () { return desc.get.call(el); },
        set: function (v) { lastValue = "" + v; desc.set.call(el, v); }
      });
      el.__lastTracked = function () { return lastValue; };
      el.__current = function () { return desc.get.call(el); };
      el.__acceptCurrent = function () { lastValue = desc.get.call(el); };
    }

    function render(id) {
      var el = document.getElementById(id);
      el.value = window.__state[id];
    }
    window.__render = render;

    ["f", "ta"].forEach(function (id) {
      var el = document.getElementById(id);
      trackValue(el);
      el.addEventListener("input", function () {
        if (el.__lastTracked() !== el.__current()) {
          el.__acceptCurrent();
          window.__state[id] = el.value;
          render(id);
        }
      });
    });
  </script>
</body>
</html>`

func typeClearReactPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearReactFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// readModelState reads the modelled React state for an element id.
func readModelState(t *testing.T, mgr *BrowserManager, id string) string {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var raw string
	require.NoError(t, runTab(tabCtx, evaluateScript(`JSON.stringify(window.__state)`, &raw)))
	var state map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &state), "state must unmarshal; got %s", raw)
	v, _ := state[id].(string)
	return v
}

// forceRerender runs the page's controlled re-render for an element id — the
// "next render" that writes the state back into the field.
func forceRerender(t *testing.T, mgr *BrowserManager, id string) {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	require.NoError(t, runTab(tabCtx, evaluateScript(`window.__render(`+jsString(id)+`)`, nil)))
}

// TestTypeClear_E2E_ReactControlledModel_InputAndTextarea — fix-round-1's
// contract: a clear must behave on a controlled field the way a person's
// clear does. The clear must reach the page's state (the modelled onChange
// must run), and the field must still hold the cleared/typed value AFTER the
// next render. Clear-only and clear-plus-text, on input and textarea.
//
// On the plain el.value assignment clear the CLEAR-ONLY cases fail here: the
// tracker records the scripted write, the modelled dedupe drops the event,
// the state keeps the old text, and the forced re-render puts the old text
// back — while the tool reported success and an empty read-back.
func TestTypeClear_E2E_ReactControlledModel_InputAndTextarea(t *testing.T) {
	registry, mgr := typeClearReactPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("input clear-only reaches state and survives re-render", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#f", "text": "", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clear-only must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "", readModelState(t, mgr, "f"),
			"the cleared state must reach the modelled React state — a dedupe that drops the clear "+
				"event leaves the old state and the next render restores the old text")
		forceRerender(t, mgr, "f")
		assert.Equal(t, "", fieldValue(t, mgr, "#f"),
			"the field must still be empty after the next render — the state must not write the old text back")
	})

	t.Run("input clear-plus-text reaches state and survives re-render", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#f", "text": "fresh", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clear:true must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "fresh", readModelState(t, mgr, "f"),
			"the modelled React state must end at the typed text")
		forceRerender(t, mgr, "f")
		assert.Equal(t, "fresh", fieldValue(t, mgr, "#f"))
	})

	t.Run("textarea clear-only reaches state and survives re-render", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#ta", "text": "", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clear-only must succeed on a textarea; got: %s", res.ForLLM)
		assert.Equal(t, "", readModelState(t, mgr, "ta"))
		forceRerender(t, mgr, "ta")
		assert.Equal(t, "", fieldValue(t, mgr, "#ta"))
	})

	t.Run("textarea clear-plus-text reaches state and survives re-render", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#ta", "text": "fresh-ta", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clear:true must succeed on a textarea; got: %s", res.ForLLM)
		assert.Equal(t, "fresh-ta", readModelState(t, mgr, "ta"))
		forceRerender(t, mgr, "ta")
		assert.Equal(t, "fresh-ta", fieldValue(t, mgr, "#ta"))
	})
}

// ---------------------------------------------------------------------------
// Fix round 2 — the clear must be HONEST about what the page did with it.
//
// Three faults the pre-round-2 script had (review of 007217355, F1/F4 and
// the test review's F1/F4):
//
//   - the read-back was captured BEFORE the input/change events were
//     dispatched, so a listener that synchronously restores the old value
//     ("validation") turned a REJECTED clear into a reported success;
//   - a target that is not an editable field at all (a button, a plain div)
//     got a JavaScript `value` property INVENTED on it, which then read back
//     empty — a fictitious clear on stale content;
//   - read-only fields were silently erased.
//
// The contract under test here: the field is re-read AFTER both events; a
// clear the page did not keep is an ERROR naming what happened; elements that
// cannot be edited are refused, never mutated; read-only and disabled fields
// are refused and preserved. The select cases double as the regression pins
// for deselection semantics (selectedIndex -1, never "select the empty
// option") and for the page receiving BOTH bubbled events — the two faults
// the review round proved could be deleted without any test failing.
// ---------------------------------------------------------------------------

const typeClearHonestFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Type Clear Honesty Fixture</title></head>
<body>
  <input id="reject" value="old">
  <select id="rejectsel"><option value="a" selected>A</option><option value="b">B</option></select>
  <input id="readonly" value="old" readonly>
  <input id="disabledel" value="old" disabled>
  <button id="btn" type="button">Click me</button>
  <div id="plain">just a div</div>
  <select id="sel1"><option value="a" selected>A</option><option value="b">B</option></select>
  <select id="selwithempty"><option value="a" selected>A</option><option value="">None</option></select>
  <select id="selmulti" multiple><option value="a" selected>A</option><option value="b" selected>B</option></select>
  <input id="refusesetter" value="old">
  <script>
    window.__events = [];
    function record(id, el) {
      ["input", "change"].forEach(function (t) {
        el.addEventListener(t, function () {
          var v = el.isContentEditable ? el.textContent : el.value;
          window.__events.push({id: id, type: t, value: v});
        });
      });
    }
    ["reject", "rejectsel", "sel1", "selwithempty", "selmulti", "refusesetter"].forEach(function (id) {
      record(id, document.getElementById(id));
    });
    // Synchronous validation rejection: the handler runs DURING the clear
    // script's dispatched events and puts the old value back.
    document.getElementById("reject").addEventListener("input", function () {
      if (this.value === "") { this.value = "old"; }
    });
    document.getElementById("rejectsel").addEventListener("change", function () {
      if (this.selectedIndex < 0) { this.selectedIndex = 0; }
    });
    // An own "value" property that refuses every write while reporting the
    // old value — a field-level guard the read-back must catch.
    var guard = document.getElementById("refusesetter");
    Object.defineProperty(guard, "value", {
      configurable: true,
      get: function () { return "old"; },
      set: function () {}
    });
  </script>
</body>
</html>`

func typeClearHonestPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearHonestFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

func selectedIndex(t *testing.T, mgr *BrowserManager, selector string) int {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var idx int
	require.NoError(t, runTab(tabCtx, evaluateScript(
		`document.querySelector(`+jsString(selector)+`).selectedIndex`, &idx)))
	return idx
}

func selectedCount(t *testing.T, mgr *BrowserManager, selector string) int {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var n int
	require.NoError(t, runTab(tabCtx, evaluateScript(
		`document.querySelector(`+jsString(selector)+`).selectedOptions.length`, &n)))
	return n
}

// countEvents counts the recorded listener events of one type whose value is
// the empty string — the page saw the cleared state through that event.
func countEvents(t *testing.T, mgr *BrowserManager, id, eventType string) int {
	t.Helper()
	var n int
	for _, e := range recordedEvents(t, mgr) {
		if e["id"] == id && e["type"] == eventType && e["value"] == "" {
			n++
		}
	}
	return n
}

// TestTypeClear_E2E_RejectedClearIsAnError — a clear the page puts back is an
// ERROR naming it, never a success; and with text to type, the tool must
// refuse BEFORE typing, so it never types behind the restored old text.
//
// RED on the pre-round-2 script: the read-back was captured before the
// events, the listener's restore was invisible, and the tool reported a
// successful clear (and typed behind the restored value).
func TestTypeClear_E2E_RejectedClearIsAnError(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("input listener restores the value, clear-only", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#reject", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a clear the page put back must be an error; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "put the old value back",
			"the error must name what happened to the clear; got: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#reject"),
			"the field must hold the value the page restored")
	})

	t.Run("input listener restores the value, with text to type", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#reject", "text": "typed", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "the clear failed, so the call must fail before typing; got success: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#reject"),
			"the tool must never type behind the restored old text — the field must hold exactly what the page restored")
	})

	t.Run("select listener restores the selection, clear-only", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#rejectsel", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a deselect the page reversed must be an error; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "put the old value back",
			"the error must name what happened to the clear; got: %s", res.ForLLM)
		assert.Equal(t, 0, selectedIndex(t, mgr, "#rejectsel"),
			"the page restored the first option; the select must show it")
	})

	t.Run("select listener restores the selection, with text to type", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#rejectsel", "text": "typed", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "the clear failed, so the call must fail before typing; got success: %s", res.ForLLM)
		assert.Equal(t, 0, selectedIndex(t, mgr, "#rejectsel"),
			"nothing may be typed into a select whose clear the page reversed")
	})
}

// TestTypeClear_E2E_RefusesNonEditable — a button and a plain div are not
// editable fields: the call must refuse with a clear message and must not
// invent a `value` property on them (which would read back empty and report a
// fictitious clear over unchanged content).
//
// RED on the pre-round-2 script: the fallback wrote el.value = ” on both,
// read back the invented empty property, and reported success.
func TestTypeClear_E2E_RefusesNonEditable(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	for _, tc := range []struct {
		name, selector, content string
		// hasNativeValue: a button carries a NATIVE value property
		// (HTMLButtonElement.value), so "no invented value" can only be
		// asserted on elements that have none (the div).
		hasNativeValue bool
	}{
		{"button", "#btn", "Click me", true},
		{"plain div", "#plain", "just a div", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := typeTool.Execute(context.Background(), map[string]any{"selector": tc.selector, "text": "", "clear": true})
			require.NotNil(t, res)
			require.True(t, res.IsError, "a %s is not an editable field; the call must refuse; got success: %s", tc.name, res.ForLLM)
			assert.Contains(t, res.ForLLM, "not an editable field",
				"the refusal must say the element is not editable; got: %s", res.ForLLM)
			tabCtx, err := mgr.Session(testSessionID)
			require.NoError(t, err)
			var text string
			require.NoError(t, runTab(tabCtx, evaluateScript(
				`document.querySelector(`+jsString(tc.selector)+`).textContent`, &text)))
			assert.Equal(t, tc.content, text, "the element's content must be untouched")
			if tc.hasNativeValue {
				var nativeValue string
				require.NoError(t, runTab(tabCtx, evaluateScript(
					`String(document.querySelector(`+jsString(tc.selector)+`).value)`, &nativeValue)))
				assert.Equal(t, "", nativeValue,
					"the button's native value must be left at its default — the refusal must not write it")
				return
			}
			var invented bool
			require.NoError(t, runTab(tabCtx, evaluateScript(
				`"value" in document.querySelector(`+jsString(tc.selector)+`)`, &invented)))
			assert.False(t, invented, "the script must not invent a value property on a %s", tc.name)
		})
	}
}

// TestTypeClear_E2E_RefusesLockedFields — read-only and disabled fields are
// refused and preserved, never silently erased. The actionability gate
// already stops a disabled field before the clear runs; a read-only field
// passes that gate, so the clear itself must refuse it.
//
// RED on the pre-round-2 script for the readonly case: the native setter
// erased a read-only field and reported success.
func TestTypeClear_E2E_RefusesLockedFields(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("readonly input is refused and preserved", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#readonly", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a read-only field must not be cleared; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "read-only",
			"the refusal must name the read-only state; got: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#readonly"),
			"the read-only field's value must be preserved")
	})

	t.Run("disabled input is refused and preserved", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#disabledel", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a disabled field must not be cleared; got success: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#disabledel"),
			"the disabled field's value must be preserved")
	})
}

// TestTypeClear_E2E_SelectDeselectsEverything — the select half of the clear
// contract, pinned end to end: clear deselects EVERYTHING (a single select
// with an empty-valued option must end at selectedIndex -1, NOT at that
// option; a multi-select ends with no selected options), and the page
// receives BOTH bubbled events — input and change — while the selection is
// empty, so framework state learns of the clear.
//
// These are regression pins for behavior that was already correct on the
// base commit: nothing was broken to make them red. Their failability is
// proven by mutation instead — with the change dispatch or the
// selectedIndex write deleted, these tests fail (see the report's mutation
// table; both faults survived every pre-round-2 test).
func TestTypeClear_E2E_SelectDeselectsEverything(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("plain single select ends with nothing selected", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#sel1", "text": "", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clearing a plain select must succeed; got: %s", res.ForLLM)
		assert.Equal(t, -1, selectedIndex(t, mgr, "#sel1"),
			"clear must deselect the select, not select any option")
		assert.Equal(t, "", fieldValue(t, mgr, "#sel1"))
		assert.Equal(t, 1, countEvents(t, mgr, "sel1", "input"),
			"the page must see the input event with the empty selection")
		assert.Equal(t, 1, countEvents(t, mgr, "sel1", "change"),
			"the page must see the change event with the empty selection")
	})

	t.Run("single select with an empty-valued option deselects, never selects it", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#selwithempty", "text": "", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clearing the select must succeed; got: %s", res.ForLLM)
		assert.Equal(t, -1, selectedIndex(t, mgr, "#selwithempty"),
			"clear must deselect everything — the empty-VALUED option must not become selected")
		assert.Equal(t, 1, countEvents(t, mgr, "selwithempty", "change"),
			"the page must see the change event while nothing is selected")
	})

	t.Run("multi-select ends with no selected options", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#selmulti", "text": "", "clear": true})
		require.NotNil(t, res)
		require.False(t, res.IsError, "clearing a multi-select must succeed; got: %s", res.ForLLM)
		assert.Equal(t, 0, selectedCount(t, mgr, "#selmulti"),
			"clear must deselect every option of a multi-select")
		assert.Equal(t, "", fieldValue(t, mgr, "#selmulti"))
		assert.Equal(t, 1, countEvents(t, mgr, "selmulti", "input"),
			"the page must see the input event with nothing selected")
		assert.Equal(t, 1, countEvents(t, mgr, "selmulti", "change"),
			"the page must see the change event with nothing selected")
	})
}

// TestTypeClear_E2E_ReadBackGuardRefusingSetter — the read-back guard itself:
// an editable field whose own `value` property refuses every write (and keeps
// reporting the old value) must surface as an ERROR naming the old value,
// never as a successful clear.
//
// On the pre-round-2 script this case already errored, but with a generic
// "the clear did not land" message; the round-2 contract is the specific,
// actionable wording asserted here, produced by the after-the-events re-read
// (the same guard that catches a page-side restore). RED for this test is the
// message assertion failing on the old wording.
func TestTypeClear_E2E_ReadBackGuardRefusingSetter(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	res := typeTool.Execute(context.Background(), map[string]any{"selector": "#refusesetter", "text": "", "clear": true})
	require.NotNil(t, res)
	require.True(t, res.IsError, "a field that refuses the setter must not report a clear; got success: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "put the old value back",
		"the error must name the value the field kept; got: %s", res.ForLLM)
	assert.Equal(t, "old", fieldValue(t, mgr, "#refusesetter"),
		"the refusing field must still hold its old value")
}

// typeClearFocusFixtureHTML — a field whose FOCUS handler restores the old
// value whenever the field is handed an empty value. The window this guards
// is different from the input/change listener window of
// TestTypeClear_E2E_RejectedClearIsAnError: the clear's own events have
// already been checked when SendKeys focuses the element, and that focus can
// run the page's own code and put the old text back AFTER the check passed.
var typeClearFocusFixtureHTML = `<!doctype html>
<html><body>
  <input id="focusrestore" value="old"
         onfocus="if (this.value === '') { this.value = 'old'; }">
  <input id="focusrestore2" value="old"
         onfocus="if (this.value === '') { this.value = 'old'; }">
  <input id="plain" value="old">
</body></html>`

func typeClearFocusPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearFocusFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// TestTypeClear_E2E_FocusRestoreIsAnError — the check must happen AFTER the
// last thing that can focus the field and BEFORE success (clear-only) or
// before any new text is typed (text case): SendKeys' focus can run the
// page's own onfocus code and put the old value back after the clear's own
// post-event check already passed.
//
// RED before the focus-window check: clear-only reports success while the
// field holds the restored "old"; with text, the tool types behind the
// restored value ("old" + typed text) and still reports success.
func TestTypeClear_E2E_FocusRestoreIsAnError(t *testing.T) {
	registry, mgr := typeClearFocusPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("clear-only", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#focusrestore", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"a clear the page put back through its focus handler must be an error; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "put the old value back",
			"the error must name what happened to the clear; got: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#focusrestore"),
			"the field must hold exactly what the page's focus handler restored")
	})

	t.Run("with text to type", func(t *testing.T) {
		// A DIFFERENT, never-focused element: the first subtest leaves the
		// focus on #focusrestore, and focusing an already-focused field
		// fires no focus event — an already-focused field is simply not the
		// focus window this test guards (and a second call against it is
		// legitimately clean). #focusrestore2 gives the subtest a fresh
		// focus, which is the scenario the check exists for.
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#focusrestore2", "text": "typed", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"the clear did not survive the focus, so the call must fail BEFORE typing; got success: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#focusrestore2"),
			"the tool must never type behind the focus-restored old text — no \"oldtyped\" may exist")
	})
}

// TestTypeClear_E2E_LockedFieldRefusesPlainTyping — clear:false must refuse a
// field the person cannot edit exactly like clear:true does (recheck of
// 88b1beb8e, G2 gap): read-only fields let the keystrokes go nowhere, and the
// call used to report success over a field nothing was typed into.
//
// RED before the mode-independent lock check: the read-only subtest reports
// success (the disabled subtest was already refused, by the actionability
// gate).
func TestTypeClear_E2E_LockedFieldRefusesPlainTyping(t *testing.T) {
	registry, mgr := typeClearHonestPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("read-only, clear:false", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#readonly", "text": "typed"})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"typing into a read-only field must be refused in the plain mode too; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "read-only or disabled",
			"the refusal must say why; got: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#readonly"),
			"the read-only field must keep its value")
	})

	t.Run("disabled, clear:false", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#disabledel", "text": "typed"})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"typing into a disabled field must be refused in the plain mode too; got success: %s", res.ForLLM)
		assert.Equal(t, "old", fieldValue(t, mgr, "#disabledel"),
			"the disabled field must keep its value")
	})
}

// typeClearFocusSelectFixtureHTML — the K1 window: a select whose FOCUS
// handler brings a selection back, and the option it brings back carries an
// EMPTY value. After the clear (nothing selected), the focus restores option
// 0, and a read-back that only checks value === "" would call that "cleared"
// — a select whose value is "" can still HAVE a selection, so the select rule
// is the one the clear itself uses: nothing selected.
var typeClearFocusSelectFixtureHTML = `<!doctype html>
<html><body>
  <select id="focusselect" onfocus="if (this.selectedIndex === -1) { this.selectedIndex = 0; }">
    <option value="">Keep</option>
    <option value="a" selected>A</option>
  </select>
  <select id="focusmulti" multiple onfocus="if (this.selectedIndex === -1) { this.selectedIndex = 0; }">
    <option value="">Keep</option>
    <option value="a" selected>A</option>
    <option value="b">B</option>
  </select>
</body></html>`

func typeClearFocusSelectPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearFocusSelectFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// TestTypeClear_E2E_FocusRestoredEmptyOptionIsAnError — the post-focus
// read-back must apply the SELECT rule (nothing selected), not the value
// rule: an option whose value is empty can be selected, and focus can put it
// back. RED before the select rule: both subtests report success while the
// page's focus handler has re-selected the empty-valued option.
func TestTypeClear_E2E_FocusRestoredEmptyOptionIsAnError(t *testing.T) {
	registry, mgr := typeClearFocusSelectPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("single select", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#focusselect", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"a clear whose selection the page's focus handler restored must be an error, even though the restored option's value is empty; got success: %s", res.ForLLM)
		assert.Equal(t, 1, selectedCount(t, mgr, "#focusselect"),
			"the page restored one selection; the error must not fight it")
	})

	t.Run("multiple select", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#focusmulti", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError,
			"the same restore on a multiple select must be an error; got success: %s", res.ForLLM)
		assert.Equal(t, 1, selectedCount(t, mgr, "#focusmulti"),
			"the page restored one selection; the error must not fight it")
	})
}

// typeClearSecretFixtureHTML — a password field and a plain text field, each
// with a page handler that puts the old value back: the password one during
// the clear's own input event, the text one during SendKeys' focus. Both
// paths end in "the clear did not hold" — and what the field holds must not
// appear anywhere in the answer (fix round 5, P1).
var typeClearSecretFixtureHTML = `<!doctype html>
<html><body>
  <input id="secretfield" type="password" value="s3cret-pw"
         oninput="if (this.value === '') { this.value = 's3cret-pw'; }">
  <input id="plainfield" value="plain-restored"
         onfocus="if (this.value === '') { this.value = 'plain-restored'; }">
</body></html>`

func typeClearSecretPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(typeClearSecretFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// TestTypeClear_E2E_RestoredValueNeverReappears — whatever a field holds
// after a refused clear stays out of the answer: the error, the text for the
// model and the text for the person must name the refused clear without
// repeating the field's content. RED before the round-5 trim: the error
// carried the restored content in %q — for the password field, the secret
// itself.
func TestTypeClear_E2E_RestoredValueNeverReappears(t *testing.T) {
	registry, _ := typeClearSecretPage(t)
	typeTool := mustGetTool(t, registry, "browser_type")

	t.Run("password field", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#secretfield", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a clear the page put back must be an error; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "put the old value back",
			"the error must still name what happened to the clear; got: %s", res.ForLLM)
		if res.Err != nil {
			assert.NotContains(t, res.Err.Error(), "s3cret-pw",
				"the field's content must not appear in the error")
		}
		assert.NotContains(t, res.ForLLM, "s3cret-pw",
			"the field's content must not appear in the text for the model")
		assert.NotContains(t, res.ForUser, "s3cret-pw",
			"the field's content must not appear in the text for the person")
	})

	t.Run("text field", func(t *testing.T) {
		res := typeTool.Execute(context.Background(), map[string]any{"selector": "#plainfield", "text": "", "clear": true})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a clear the page put back on focus must be an error; got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "put the old value back",
			"the error must still name what happened to the clear; got: %s", res.ForLLM)
		if res.Err != nil {
			assert.NotContains(t, res.Err.Error(), "plain-restored",
				"the field's content must not appear in the error")
		}
		assert.NotContains(t, res.ForLLM, "plain-restored",
			"the field's content must not appear in the text for the model")
		assert.NotContains(t, res.ForUser, "plain-restored",
			"the field's content must not appear in the text for the person")
	})
}
