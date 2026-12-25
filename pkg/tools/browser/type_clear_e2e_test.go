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

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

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
	require.NoError(t, chromedp.Run(tabCtx, chromedp.Evaluate(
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
	require.NoError(t, chromedp.Run(tabCtx, chromedp.Evaluate(`JSON.stringify(window.__events)`, &raw)))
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
	require.NoError(t, chromedp.Run(tabCtx, chromedp.Evaluate(`JSON.stringify(window.__state)`, &raw)))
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
	require.NoError(t, chromedp.Run(tabCtx, chromedp.Evaluate(`window.__render(`+jsString(id)+`)`, nil)))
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
