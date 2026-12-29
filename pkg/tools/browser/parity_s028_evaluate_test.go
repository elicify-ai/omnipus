package browser

// parity_s028_evaluate_test.go — FR-028 (#1033 fault 2) "browser_evaluate
// returns plain data", scenarios S-028.1 to S-028.3.
//
// Spec oracle (FR-028): "browser_evaluate MUST return plain data unchanged,
// MUST wait for a promise and return its value, and MUST return result: null
// with a note naming the kind for an element, a function, an object that
// refers to itself, and undefined (M-48). This is a normal result, not an
// error. Never {} for something else and never the browser's raw error."
//
// M-48: `the script returned <an element <tag> / a function / an object that
// refers to itself / nothing>, which can't be passed on. Return its text or
// single values.`
//
// RED note: today every unserializable value already returns result:null
// with ONE generic note ("value was not JSON-serializable …"). The spec
// demands the note NAME THE KIND — so S-028.3 fails today on the fixed
// wording, which is the exact gap. S-028.2 fails today if promises are not
// awaited.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// evalResult is the JSON body browser_evaluate returns.
type evalResult struct {
	Result any    `json:"result"`
	Note   string `json:"note"`
}

// TestParity_S028_1_PlainDataUnchanged: evaluate `({a:1,b:[2,3]})` returns
// exactly this data.
func TestParity_S028_1_PlainDataUnchanged(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/scripted"))

	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `({a:1,b:[2,3]})`})
	require.NotNil(t, res)
	require.False(t, res.IsError, "plain data must pass through; got: %s", res.ForLLM)

	var payload evalResult
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload), "result must be JSON: %s", res.ForLLM)
	obj, ok := payload.Result.(map[string]any)
	require.True(t, ok, "the data must arrive as an object, got %T: %s", payload.Result, res.ForLLM)
	require.InEpsilon(t, float64(1), obj["a"], 0, "a unchanged")
	arr, ok := obj["b"].([]any)
	require.True(t, ok, "b must arrive as an array, got %T", obj["b"])
	require.Len(t, arr, 2, "b unchanged")
	require.InEpsilon(t, float64(2), arr[0], 0, "b[0] unchanged")
	require.InEpsilon(t, float64(3), arr[1], 0, "b[1] unchanged")
}

// TestParity_S028_2_WaitsForAPromise: evaluating a promise that resolves to
// 7 after 200 ms returns 7 — the tool waited for it.
func TestParity_S028_2_WaitsForAPromise(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/scripted"))

	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `new Promise(function (resolve) { setTimeout(function () { resolve(7); }, 200); })`})
	require.NotNil(t, res)
	require.False(t, res.IsError, "a promise must be waited for, not refused; got: %s", res.ForLLM)

	var payload evalResult
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload), "result must be JSON: %s", res.ForLLM)
	require.InEpsilon(t, float64(7), payload.Result, 0,
		"the promise's VALUE must come back, not a description of the promise; got: %s", res.ForLLM)
}

// TestParity_S028_3_UnpassableIsNullWithKindNote: an element, a function, an
// object that refers to itself and undefined each return result: null with a
// note naming the kind (M-48) — a normal result, never {} and never the
// browser's raw error.
func TestParity_S028_3_UnpassableIsNullWithKindNote(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/scripted"))

	cases := []struct {
		name       string
		js         string
		kindPhrase string
	}{
		{"an element", `document.querySelector('#total')`, "an element"},
		{"a function", `(() => 42)`, "a function"},
		{"an object that refers to itself", `(function () { var o = {}; o.self = o; return o; })()`,
			"an object that refers to itself"},
		{"nothing (undefined)", `undefined`, "nothing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := parityExec(t, registry, "browser_evaluate",
				map[string]any{"js": tc.js})
			require.NotNil(t, res)
			// "This is a normal result, not an error."
			require.False(t, res.IsError, "M-48 is a normal result, not an error; got: %s", res.ForLLM)

			var payload evalResult
			require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload),
				"result must be JSON: %s", res.ForLLM)
			require.Nil(t, payload.Result, "result must be null; got %#v", payload.Result)

			// The note names the kind, in M-48's words. All messages start
			// with the tool's name and a colon (spec §Messages).
			require.Contains(t, res.ForLLM, "browser_evaluate:",
				"M-48 starts with the tool's name (spec §Messages); got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, tc.kindPhrase,
				"the note must name the kind %q; got: %s", tc.kindPhrase, res.ForLLM)
			require.Contains(t, res.ForLLM, "can't be passed on",
				"the note must carry M-48's fixed words; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "Return its text or single values",
				"the note must carry M-48's advice; got: %s", res.ForLLM)

			// Never {} — the exact wrong shape the spec names. The result
			// must not be an empty object, and the raw text must not claim a
			// serialised empty object as the value.
			if obj, ok := payload.Result.(map[string]any); ok {
				require.NotEmpty(t, obj, "never {} for something unpassable; got: %s", res.ForLLM)
			}
			require.False(t, strings.Contains(res.ForLLM, `"result":{}`),
				"never {} as the result; got: %s", res.ForLLM)
		})
	}
}
