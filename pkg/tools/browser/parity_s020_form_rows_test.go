package browser

// parity_s020_form_rows_test.go — FR-020's added scenarios S-020.9 to
// S-020.11, on the /form page. Oracles: the spec's scenario table and
// FR-020's rules (M-96's note, M-82's refusal, the call's time limit that
// grows by one second for each field after the first) — never the type
// code's own behaviour.
//
// Planted mistake per row is named above each test.

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityRegistryPageLimit is parityRegistry with the caller's page limit,
// for the rows that set the page's time limit themselves (S-020.11).
func parityRegistryPageLimit(t *testing.T, limit time.Duration) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	cfg := parityCfg(t)
	cfg.PageTimeout = limit
	mgr, err := registerToolsForTest(t, registry, cfg, ssrf, true /* evaluateEnabled */, t.TempDir(), true)
	require.NoError(t, err, "registering the tools with the row's page limit; err: %v", err)
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// formValue reads one field's value inside the page.
func formValue(t *testing.T, registry *tools.ToolRegistry, selector string) string {
	t.Helper()
	quoted, err := json.Marshal(selector)
	require.NoError(t, err, "the selector must marshal as a JS string literal; err: %v", err)
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.querySelector(" + string(quoted) + ").value"})
	require.False(t, res.IsError, "reading %s must succeed; got: %s", selector, res.ForLLM)
	value, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	return value
}

// agreeChecked reads the I-agree check box's state inside the page.
func agreeChecked(t *testing.T, registry *tools.ToolRegistry) bool {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "String(document.getElementById('f-agree').checked)"})
	require.False(t, res.IsError, "reading the check box must succeed; got: %s", res.ForLLM)
	return decodeJSON(t, res.ForLLM)["result"] == "true"
}

// TestParity_S020_9_FieldsTextAddsAndClearEmpties: the name and the comment
// hold "old"; a fields call with name "new":
//   - without clear the text is ADDED ("oldnew"), and the note says so (M-96);
//   - with clear: true the field is emptied first ("new"), and the note says
//     so (M-96).
//
// The comment is not named in the fields and stays "old" both times (spec
// S-020.9, two cases).
//
// Planted mistake: clear behaviour applied when it was not asked (or the
// other way round), a missing or wrong note, or unnamed fields emptied too.
func TestParity_S020_9_FieldsTextAddsAndClearEmpties(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.9")

	t.Run("without clear the text is added", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/form"))
		for _, sel := range []string{"#f-name", "#f-comment"} {
			res := parityExec(t, registry, "browser_type",
				map[string]any{"selector": sel, "text": "old"})
			require.False(t, res.IsError, "seeding %s must succeed; got: %s", sel, res.ForLLM)
		}

		res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
			map[string]any{"fields": []any{
				map[string]any{"selector": "#f-name", "text": "new"},
			}})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the fields call must succeed; got: %s", res.ForLLM)

		require.Equal(t, "oldnew", formValue(t, registry, "#f-name"),
			"without clear the text is added to what the field holds (spec S-020.9)")
		require.Equal(t, "old", formValue(t, registry, "#f-comment"),
			"a field that is not named stays as it is (FR-020)")
		require.Contains(t, decodeJSON(t, res.ForLLM)["note"],
			"text is added to what a field already holds",
			"M-96 names the rule that applied (FR-020); got: %s", res.ForLLM)
	})

	t.Run("with clear the field is emptied first", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/form"))
		for _, sel := range []string{"#f-name", "#f-comment"} {
			res := parityExec(t, registry, "browser_type",
				map[string]any{"selector": sel, "text": "old"})
			require.False(t, res.IsError, "seeding %s must succeed; got: %s", sel, res.ForLLM)
		}

		res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
			map[string]any{
				// clear belongs beside fields (A2), not inside a field's
				// entry — the fields are named once and emptied together.
				"fields": []any{
					map[string]any{"selector": "#f-name", "text": "new"},
				},
				"clear": true,
			})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the fields call must succeed; got: %s", res.ForLLM)

		require.Equal(t, "new", formValue(t, registry, "#f-name"),
			"with clear: true the field is emptied before its text is typed (spec S-020.9)")
		require.Equal(t, "old", formValue(t, registry, "#f-comment"),
			"a field that is not named stays as it is (FR-020)")
		require.Contains(t, decodeJSON(t, res.ForLLM)["note"],
			"a text field is emptied before its text is typed",
			"M-96 names the rule that applied (FR-020); got: %s", res.ForLLM)
	})
}

// TestParity_S020_10_TextIntoCheckBox_RefusedEveryWay: text typed into the
// "I agree" check box is refused with M-82 — alone and inside fields, each
// with and without clear: true (spec S-020.10, four cases) — and the check
// box stays off every time.
//
// Planted mistake: the text typed into the check box anyway, a silent
// success, or a refusal that only fires in one of the four shapes.
func TestParity_S020_10_TextIntoCheckBox_RefusedEveryWay(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	for _, shape := range []struct {
		name  string
		args  map[string]any
		viaCT string // how the call arrived, for the failure messages
	}{
		{name: "alone without clear",
			args:  map[string]any{"selector": "#f-agree", "text": "yes"},
			viaCT: "single field"},
		{name: "alone with clear",
			args:  map[string]any{"selector": "#f-agree", "text": "yes", "clear": true},
			viaCT: "single field"},
		{name: "in fields without clear",
			args: map[string]any{"fields": []any{
				map[string]any{"selector": "#f-agree", "text": "yes"}}},
			viaCT: "in fields"},
		{name: "in fields with clear",
			// clear belongs beside fields (A2), not inside a field's entry.
			args: map[string]any{"fields": []any{
				map[string]any{"selector": "#f-agree", "text": "yes"}},
				"clear": true},
			viaCT: "in fields"},
	} {
		t.Run(shape.name, func(t *testing.T) {
			parityNavigate(t, registry, srv.MainURL("/form"))

			res := parityExec(t, registry, "browser_type", shape.args)
			wantRefusal(t, res, "browser_type",
				"check box or a radio button", "not a text field",
				"browser_click", "checked in fields")

			require.False(t, agreeChecked(t, registry),
				"the check box stays off (spec S-020.10); got: %s", shape.viaCT)
		})
	}
}

// TestParity_S020_11_FiveSlowFields_AllFilledWithinGrownLimit: the page's
// time limit is set to 3 s in the test; five fields that take 1 s each; a
// fields call fills all five. FR-020: the time limit of a call with fields
// grows by one second for each field after the first — 3 + 4 seconds are
// allowed, so the call outlives the 3 s page limit and fills field five.
//
// Planted mistake: the call keeps the bare page limit and dies around field
// four, or it waits unbounded instead of the grown limit.
func TestParity_S020_11_FiveSlowFields_AllFilledWithinGrownLimit(t *testing.T) {
	registry, _ := parityRegistryPageLimit(t, 3*time.Second)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/slowfields"))

	fields := make([]any, 0, 5)
	for i := 1; i <= 5; i++ {
		fields = append(fields, map[string]any{
			"selector": fmt.Sprintf("#sf-%d", i), "text": "filled"})
	}

	began := time.Now()
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": fields})
	elapsed := time.Since(began)
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"all five fields must fill although the page limit is 3 s (FR-020: 3 + 4 seconds are allowed); "+
			"took %v; got: %s", elapsed, res.ForLLM)
	require.GreaterOrEqual(t, elapsed, 4*time.Second,
		"the five fields really take their time: the call must have outlived the 3 s page limit; took %v", elapsed)

	res = parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "JSON.stringify([1,2,3,4,5].map(function (n) { " +
			"var el = document.getElementById('sf-' + n); return el ? el.value : null; }))"})
	require.False(t, res.IsError, "reading the fields must succeed; got: %s", res.ForLLM)
	raw, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	require.Equal(t, `["filled","filled","filled","filled","filled"]`, raw,
		"all five fields are filled (spec S-020.11)")
}
