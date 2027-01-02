package browser

// parity_s032_status_test.go — FR-032 (#1033 fault 7) "the answer code",
// scenarios S-032.1 and S-032.2.
//
// Spec oracle (FR-032): "browser_navigate MUST return the answer code. An
// error page without contents is reported as such (M-51); no internal
// browser address appears in a message."
//
// M-51: `the page answered with <code> and no contents.`
//
// RED note: today a 404 with an empty body renders as a successful
// navigation of a blank page — the spec demands M-51, so S-032.1 fails today
// by succeeding.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParity_S032_1_EmptyErrorPageReported: navigating to a 404 with an
// empty body — and to a 503 with an empty body — is refused with M-51
// naming the code, each time.
func TestParity_S032_1_EmptyErrorPageReported(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	for _, tc := range []struct {
		path string
		code string
	}{
		{"/err404-empty", "404"},
		{"/err503-empty", "503"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			res := parityExec(t, registry, "browser_navigate",
				map[string]any{"url": srv.MainURL(tc.path)})
			wantRefusal(t, res, "browser_navigate",
				"the page answered with "+tc.code, "and no contents")

			// "no internal browser address appears in a message": the
			// refusal carries no chrome:// or devtools:// address.
			require.NotContains(t, res.ForLLM, "chrome://", "no internal browser address; got: %s", res.ForLLM)
			require.NotContains(t, res.ForLLM, "devtools://", "no internal browser address; got: %s", res.ForLLM)
		})
	}
}

// TestParity_S032_2_CodeWithReadableText: a 404 WITH a body is navigated to;
// the result carries the answer code 404 and the page's text can be read
// ("gone").
func TestParity_S032_2_CodeWithReadableText(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/err404-gone")})
	require.NotNil(t, res)
	// FR-032: "browser_navigate MUST return the answer code" — the code is
	// part of a NORMAL result here, not a refusal.
	require.False(t, res.IsError,
		"a 404 with contents is a page like any other; got: %s", res.ForLLM)

	// The answer code appears in the result. The spec fixes the FACT, not
	// the field's spelling, so scan the JSON for the numeric code 404.
	found404 := false
	var probe any
	if err := json.Unmarshal([]byte(res.ForLLM), &probe); err == nil {
		found404 = jsonContainsNumber(probe, 404)
	}
	require.True(t, found404,
		"the result must carry the answer code 404 (FR-032); got: %s", res.ForLLM)

	// "the text can be read": browser_get_text returns the body's word.
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "body"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading the page must succeed; got: %s", res.ForLLM)
	require.True(t, strings.Contains(res.ForLLM, "gone"),
		"the page's text must be readable; got: %s", res.ForLLM)
}

// jsonContainsNumber reports whether v anywhere carries the exact number.
func jsonContainsNumber(v any, want float64) bool {
	switch x := v.(type) {
	case float64:
		return x == want
	case []any:
		for _, e := range x {
			if jsonContainsNumber(e, want) {
				return true
			}
		}
	case map[string]any:
		for _, e := range x {
			if jsonContainsNumber(e, want) {
				return true
			}
		}
	}
	return false
}
