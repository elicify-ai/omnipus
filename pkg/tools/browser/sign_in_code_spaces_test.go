package browser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Many apps show a code in groups, and people enter it like that. It goes to the
// website without the spaces when it only fits without them.
func TestSignInStep_Code_InGroups_ReachesTheWebsite(t *testing.T) {
	for _, tc := range []struct {
		name, path, field, limit, code string
		slowly                         bool
	}{
		{name: "a space, six boxes", path: "/code?boxes", field: "#b1", code: "481 516"},
		{name: "a hyphen, six boxes", path: "/code?boxes", field: "#b1", code: "481-516"},
		{name: "a space, boxes without a mark", path: "/code?plain", field: "#p1", code: "481 516"},
		{name: "a space, one field for six", path: "/code", field: "#code", limit: "6", code: "481 516"},
		{name: "a space, one field for six, with keys", path: "/code", field: "#code", limit: "6", code: "481 516", slowly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, ``)
			site := parityPages(t)
			parityNavigate(t, s.registry, site.MainURL(tc.path))
			if tc.limit != "" {
				require.Equal(t, tc.limit, s.eval(t, "code.maxLength = "+tc.limit+"; code.getAttribute('maxlength')"))
			}
			s.card.open = answered(tools.SignInAnswered, tc.code)
			res := parityExec(t, s.registry, "browser_type", askCode(map[string]any{"selector": tc.field, "slowly": tc.slowly}))
			require.False(t, res.IsError, res.ForLLM)
			require.NotContains(t, res.ForLLM, tc.code)
			require.NotContains(t, res.ForLLM, testCode)
			require.Equal(t, tools.SignInAnswered, s.card.closed[0])

			res = parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#verify"})
			require.False(t, res.IsError, res.ForLLM)
			tries := site.Of("code")
			require.Len(t, tries, 1)
			require.Equal(t, testCode, tries[0].Str("code"))
			if tc.field != "#code" {
				require.Equal(t, "4,8,1,5,1,6", tries[0].Str("digits"))
			}
		})
	}
}

// Everything else stays as the person entered it.
func TestSignInStep_Code_InGroups_WhatThePageHolds(t *testing.T) {
	const values = `[...document.querySelectorAll('input')].map(box => box.value).join()`
	for _, tc := range []struct {
		name, page, code, holds string
		wrong                   bool
	}{
		{name: "no limit", page: `<input id="code">`, code: "481 516", holds: "481 516"},
		{name: "a hyphen that fits", page: `<input id="code" maxlength="7">`, code: "481-516", holds: "481-516"},
		{name: "a hyphen that has its box", page: `<input id="code" maxlength="1">` + strings.Repeat(`<input maxlength="1">`, 6), code: "481-516", holds: "4,8,1,-,5,1,6"},
		{name: "capitals", page: `<input id="code" maxlength="6">`, code: "Ab1 2cD", holds: "Ab12cD"},
		{name: "too long either way", page: `<input id="code" maxlength="4">`, code: "481 516", holds: "481 ", wrong: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, tc.page)
			s.card.open = answered(tools.SignInAnswered, tc.code)
			res := parityExec(t, s.registry, "browser_type", askCode(nil))
			require.Equal(t, tc.holds, s.eval(t, values))
			require.NotContains(t, res.ForLLM, tc.holds)
			require.Equal(t, tc.wrong, res.IsError, res.ForLLM)
		})
	}
}

// The page opens a dialog when it has the last character. All of the code went
// out, so the person reads that it is in the page.
func TestSignInStep_Code_InGroups_ADialogAtTheEnd(t *testing.T) {
	s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 5) { alert('Thank you'); } });`))
	s.card.open = answered(tools.SignInAnswered, "481 516")
	res := parityExec(t, s.registry, "browser_type", askCode(nil))
	require.Contains(t, res.ForLLM, "Thank you")
	require.NotContains(t, res.ForLLM, "characters were typed")
	require.NotContains(t, res.ForLLM, testCode)
	require.Equal(t, tools.SignInAnswered, s.card.closed[0])
}
