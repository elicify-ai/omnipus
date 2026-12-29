package browser

// parity_s020_form_test.go — FR-020 "Whole form" acceptance tests (spec
// §FR-020, scenarios S-020.1 to S-020.8).
//
// Oracles come from the spec's scenario table:
//   S-020.1  type with all eight fields → the server receives exactly the
//            eight values after sending; one call
//   S-020.2  type phone "+48500100200" → the result shows "+48 500 100 200"
//            as the present value
//   S-020.3  field 3 fits two elements → M-32 for field 3; all fields empty
//   S-020.4  country has no "Atlantis" → 1 to 3 filled, 4 failed with M-68,
//            5 to 8 "not tried"
//   S-020.5  fields with only option:"Poland" for country → Poland chosen and
//            the page saw the change event
//   S-020.6  "I agree" already on, checked:true → stays on; no click was sent
//   S-020.7  browser_select_option denied / ask / permission granted (policy
//            rows — the gate lives in wiring, not in this package)
//   S-020.8  type text:"Anna" without selector or role → M-73
//
// M-32: "field <n> (<locator>): <reason>. No field was filled."
// M-73: "text is what gets typed. Name the field with selector, or role with
//        name. Nothing was typed."
//
// `fields` is a NEW browser_type argument; until it exists the rows die
// loudly with BLOCKED naming FR-020 — never a skip. Field-entry keys shown by
// the spec itself: `option` (S-020.5) and `checked` (S-020.6); text fields
// carry `text`. Selects are named by `option`, multi-selects by a
// comma-joined option list.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// s020PermittedCtx is the permission function the fields call asks (G, 26
// Dec): without it the refusal is the RIGHT answer, so every row that wants
// the fill carries one that permits.
func s020PermittedCtx() context.Context {
	return WithToolPermission(context.Background(),
		func(string, map[string]any) ToolPermission { return ToolPermitted })
}

// parityFormFields is the spec's eight-field call for /form (S-020.1).
// Arguments arrive as JSON, so the fields are []any of map[string]any —
// never a Go []map — and numbers are float64 (like S-004.3).
func parityFormFields() []any {
	return []any{
		map[string]any{"selector": "#f-name", "text": "Anna Kowalska"},
		map[string]any{"selector": "#f-email", "text": "anna@example.com"},
		map[string]any{"selector": "#f-phone", "text": "+48500100200"},
		map[string]any{"selector": "#f-country", "option": "Poland"},
		// A multi-select's list is an ARRAY of options (accepted fields
		// object: "option: label or value, or a list").
		map[string]any{"selector": "#f-colours", "option": []any{"red", "green"}},
		map[string]any{"selector": "#f-agree", "checked": true},
		map[string]any{"selector": "#f-date", "text": "2026-12-26"},
		map[string]any{"selector": "#f-comment", "text": "two words"},
	}
}

// TestParity_S020_1_AllEightFields_OneCall_ReceivesExactlyThose: one call
// types all eight fields; after sending, the server has recorded exactly the
// eight values (spec S-020.1).
func TestParity_S020_1_AllEightFields_OneCall_ReceivesExactlyThose(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.1")
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": parityFormFields()})
	require.NotNil(t, res)
	require.False(t, res.IsError, "typing all eight fields must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#send"})
	require.False(t, res.IsError, "sending the form must succeed; got: %s", res.ForLLM)

	forms := srv.Of("form")
	require.Len(t, forms, 1, "exactly one form submission reached the server")
	values, _ := forms[0].Det["values"].(map[string]any)
	require.Equal(t, "Anna Kowalska", values["name"], "field 1 reached the server")
	require.Equal(t, "anna@example.com", values["email"], "field 2 reached the server")
	require.Equal(t, "+48 500 100 200", values["phone"], "the phone reached the server reformatted")
	require.Equal(t, "Poland", values["country"], "the country reached the server")
	require.Equal(t, "red,green", values["colours"], "the multi-select reached the server")
	require.Equal(t, "yes", values["agree"], "the checkbox reached the server as on")
	require.Equal(t, "2026-12-26", values["date"], "the date reached the server")
	require.Equal(t, "two words", values["comment"], "the comment reached the server")
}

// TestParity_S020_2_PhoneReformatShownAsPresentValue: after typing the phone,
// the result shows "+48 500 100 200" as the field's present value (spec
// S-020.2).
func TestParity_S020_2_PhoneReformatShownAsPresentValue(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.2")
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": []any{
			map[string]any{"selector": "#f-phone", "text": "+48500100200"},
		}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "typing the phone must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "+48 500 100 200",
		"the result shows the reformatted number as the present value (spec S-020.2)")
}

// TestParity_S020_3_AmbiguousField_RefusedNothingFilled: field 3's locator
// fits two elements — the whole call is refused with M-32 for field 3 and NO
// field was filled, not even the unambiguous ones before it (spec S-020.3).
func TestParity_S020_3_AmbiguousField_RefusedNothingFilled(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.3")
	fields := parityFormFields()
	// Field 3 fits several elements: the plain selector "input" matches the
	// page's four inputs, so the locator is ambiguous. (Inside a fields
	// entry, `text` is the value to type — accepted fields object — so the
	// ambiguity must come from the locator side.)
	fields[2] = map[string]any{"selector": "input", "text": "anna2@example.com"}
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": fields})
	require.NotNil(t, res)
	require.True(t, res.IsError, "an ambiguous field refuses the whole call")
	require.True(t, strings.HasPrefix(res.ForLLM, "browser_type:"),
		"the refusal starts with the tool's name and a colon; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "field 3", "the refusal names field 3 (spec S-020.3/M-32)")
	require.Contains(t, res.ForLLM, "No field was filled", "M-32's closing sentence")

	// "No field was filled": field 1 is empty and nothing reached the server.
	require.Equal(t, "", parityFormValue(t, registry, "#f-name"), "field 1 stayed empty")
	require.Empty(t, srv.Of("form"), "nothing was submitted")
}

// TestParity_S020_4_NoSuchOption_StopsAtTheField: country has no "Atlantis" —
// fields 1 to 3 are filled, field 4 fails with M-68, fields 5 to 8 are "not
// tried" (spec S-020.4).
func TestParity_S020_4_NoSuchOption_StopsAtTheField(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.4")
	fields := parityFormFields()
	fields[3] = map[string]any{"selector": "#f-country", "option": "Atlantis"}
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": fields})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the call fails at field 4 (spec S-020.4)")
	require.Contains(t, res.ForLLM, "field 4", "the failure names field 4")
	require.Contains(t, res.ForLLM, "Atlantis", "the failure names the impossible option")
	require.Contains(t, res.ForLLM, "not tried", "fields 5 to 8 are reported as not tried")

	// 1 to 3 filled: the first three fields hold their values; 5 to 8 were
	// not tried, so the comment is empty.
	require.Equal(t, "Anna Kowalska", parityFormValue(t, registry, "#f-name"), "field 1 was filled")
	require.Equal(t, "anna@example.com", parityFormValue(t, registry, "#f-email"), "field 2 was filled")
	require.Equal(t, "+48 500 100 200", parityFormValue(t, registry, "#f-phone"), "field 3 was filled")
	require.Equal(t, "", parityFormValue(t, registry, "#f-comment"), "field 8 was not tried")
}

// TestParity_S020_5_OptionPoland_ChangeEventSeen: typing fields with only
// `option: Poland` for country chooses Poland and the page saw the change
// event (spec S-020.5).
func TestParity_S020_5_OptionPoland_ChangeEventSeen(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.5")
	res := parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": []any{
			map[string]any{"selector": "#f-country", "option": "Poland"},
		}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "choosing Poland must succeed; got: %s", res.ForLLM)

	require.Equal(t, "Poland", parityFormValue(t, registry, "#f-country"), "Poland is chosen")
	// The page sends its records with fetch, so the record arrives a moment
	// after the fill: wait for it, never sleep a fixed interval.
	require.Eventually(t, func() bool { return len(srv.Of("change")) > 0 },
		3*time.Second, 50*time.Millisecond, "the page sends its change record with fetch")
	changes := srv.Of("change")
	require.NotEmpty(t, changes, "the page saw the change event (spec S-020.5)")
	last := changes[len(changes)-1]
	require.Equal(t, "f-country", last.Str("id"), "the change event is the country's")
	require.Equal(t, "Poland", last.Str("value"), "the change event carries Poland")
}

// TestParity_S020_6_CheckboxAlreadyOn_NoClick: "I agree" is already on;
// typing checked:true leaves it on and sends no click (spec S-020.6).
func TestParity_S020_6_CheckboxAlreadyOn_NoClick(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	// "I agree" is already on: tick it once by hand first.
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#f-agree"})
	require.False(t, res.IsError, "ticking the box must succeed; got: %s", res.ForLLM)
	require.True(t, parityFormChecked(t, registry, "#f-agree"), "the box is on before the call")
	before := len(srv.Of("click"))

	needParam(t, registry, "browser_type", "fields", "FR-020/S-020.6")
	res = parityExecCtx(t, registry, "browser_type", s020PermittedCtx(),
		map[string]any{"fields": []any{
			map[string]any{"selector": "#f-agree", "checked": true},
		}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "setting checked:true on a ticked box must succeed; got: %s", res.ForLLM)

	require.True(t, parityFormChecked(t, registry, "#f-agree"), "the box stays on (spec S-020.6)")
	require.Equal(t, before, len(srv.Of("click")),
		"no click was sent — the box was already on (spec S-020.6)")
}

// TestParity_S020_7_SelectOptionPolicyGate is proved BY THE CALL (the earlier
// FilterToolsByPolicy-only form proved wiring membership but
// never called browser_type, so it proved nothing about this row): the fields
// call asks its permission function per call. Forbidden and needs-approval
// refuse with M-32 and leave every field empty; permitted fills.
func TestParity_S020_7_SelectOptionPolicyGate(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	fields := map[string]any{"fields": parityFormFields()}
	permit := func(p ToolPermission) context.Context {
		return WithToolPermission(context.Background(),
			func(string, map[string]any) ToolPermission { return p })
	}

	for name, p := range map[string]ToolPermission{
		"forbidden":      ToolForbidden,
		"needs_approval": ToolNeedsApproval,
	} {
		t.Run(name, func(t *testing.T) {
			parityNavigate(t, registry, srv.MainURL("/form"))
			res := parityExecCtx(t, registry, "browser_type", permit(p), fields)
			require.NotNil(t, res)
			require.True(t, res.IsError, "%s refuses the fields call (spec S-020.7); got: %s", name, res.ForLLM)
			// M-32 names the field that carries the dropdown: it is the
			// fourth field of the eight-field call (spec S-020.7, M-32's
			// "field <n> (<locator>)").
			require.Contains(t, res.ForLLM, `field 4 ("#f-country")`,
				"M-32 names the dropdown's field and locator (spec S-020.7); got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "No field was filled", "M-32's closing sentence")
			require.Equal(t, "", parityFormValue(t, registry, "#f-name"), "no field was filled")
			require.Equal(t, "", parityFormValue(t, registry, "#f-country"), "no field was filled")
			require.Empty(t, srv.Of("form"), "nothing was submitted")
		})
	}

	t.Run("permitted_fills", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/form"))
		res := parityExecCtx(t, registry, "browser_type", permit(ToolPermitted), fields)
		require.NotNil(t, res)
		require.False(t, res.IsError, "the permitted call fills: %s", res.ForLLM)
		require.Equal(t, "Anna Kowalska", parityFormValue(t, registry, "#f-name"), "field 1 was filled")
		require.Equal(t, "Poland", parityFormValue(t, registry, "#f-country"), "field 4 was filled")
	})
}

// TestParity_S020_8_TextWithoutLocator_Refused: browser_type with only text
// and no field named — refused with M-73 (spec S-020.8).
func TestParity_S020_8_TextWithoutLocator_Refused(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	res := parityExec(t, registry, "browser_type",
		map[string]any{"text": "Anna"})
	wantRefusal(t, res, "browser_type",
		"text is what gets typed", "role with name", "Nothing was typed")
	require.Empty(t, srv.Of("form"), "nothing was typed anywhere")
}

// parityFormValue reads a /form field's present value through
// browser_get_text (empty for a checkbox — read that with
// parityFormChecked).
func parityFormValue(t *testing.T, registry *tools.ToolRegistry, sel string) string {
	t.Helper()
	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": sel})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading %s must succeed; got: %s", sel, res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	return strings.TrimSpace(text)
}

// parityFormChecked reads a checkbox's state through browser_evaluate.
func parityFormChecked(t *testing.T, registry *tools.ToolRegistry, sel string) bool {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('" + strings.TrimPrefix(sel, "#") + "').checked"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading %s checked state must succeed; got: %s", sel, res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	checked, _ := m["result"].(bool)
	return checked
}
