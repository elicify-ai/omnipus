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
	s := newSignInTest(t, codeBoxes(`<input type="text">`, `
	  box.addEventListener('input', () => {
	    received.push((i + 1) + ':' + box.value);
	    if (i === boxes.length - 1) {
	      received.push('dialog');
	      confirm('Thank you');
	    }
	  });`)+`<script>
	const received = [];
	const checkbox = document.querySelector('#remember');
	const nativeChecked = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'checked').get;
	let sawChecked = false;
	Object.defineProperty(checkbox, 'checked', {get() {
	  const checked = nativeChecked.call(this);
	  if (checked && !sawChecked) {
	    received.push('read-checked');
	    sawChecked = true;
	  }
	  return checked;
	}});
	</script>`)
	require.Equal(t, "false", s.eval(t, "String(nativeChecked.call(checkbox))"), "the device box starts unchecked")
	s.card.open = answered(tools.SignInAnswered, "481 516")
	res := parityExec(t, s.registry, "browser_type", askCode(nil))

	pending := s.mgr.PendingDialogOnTab(testSessionID, newPageEvidenceTab(t, s.mgr))
	require.NotNil(t, pending, "Chrome opened a real confirmation on the last character")
	require.Equal(t, "confirm", pending.Type)
	require.Equal(t, "Thank you", pending.Message)
	closed := parityExec(t, s.registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, closed.IsError, "dismiss the confirmation to inspect the original page: %s", closed.ForLLM)
	require.Equal(t, false, decodeFirstJSON(t, closed.ForLLM)["accepted"])
	require.Equal(t, "read-checked,1:4,2:8,3:1,4:5,5:1,6:6,dialog", s.eval(t, "received.join()"),
		"the tick was read before any input, and each character arrived once before the dialog")
	require.Equal(t, "4,8,1,5,1,6", s.eval(t, "boxes.map(box => box.value).join()"))
	require.Equal(t, "true", s.eval(t, "String(checkbox.isConnected && nativeChecked.call(checkbox))"),
		"the original device box is still present and checked")

	require.False(t, res.IsError, res.ForLLM)
	got := decodeFirstJSON(t, res.ForLLM)
	require.Contains(t, got["dialog"], `confirm dialog saying "Thank you"`)
	require.Equal(t, "filled", got["state"])
	require.Equal(t, true, got["success"])
	require.NotContains(t, res.ForLLM, "characters were typed")
	require.NotContains(t, res.ForLLM, testCode)
	require.NotEmpty(t, s.card.closed)
	require.Equal(t, tools.SignInAnswered, s.card.closed[0])
	require.Equal(t, "Remember this device", got["ticked"], "the confirmation must not erase an already verified tick: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "Omnipus could not check whether the page offers to remember this device.")
}

func TestSignInStep_Code_InGroups_AnAlertAtTheEnd(t *testing.T) {
	s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 5) { alert('Thank you'); } });`))
	s.card.open = answered(tools.SignInAnswered, "481 516")
	res := parityExec(t, s.registry, "browser_type", askCode(nil))
	require.Contains(t, res.ForLLM, "Thank you")
	require.NotContains(t, res.ForLLM, "characters were typed")
	require.NotContains(t, res.ForLLM, testCode)
	require.Equal(t, tools.SignInAnswered, s.card.closed[0])
}
