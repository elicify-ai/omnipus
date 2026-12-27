package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The person reads that their code is in the page. So the page has to have it, and
// not something that it made of it.
func TestSignInStep_Code_WhatTheFieldHolds(t *testing.T) {
	const changes = `<input id="code"><script>
code.addEventListener('input', () => { var value = change(code.value); if (value !== code.value) { code.value = value; } });
function change(value) { return `
	slowly := map[string]any{"slowly": true}
	for _, tc := range []struct {
		name, page, code string
		args             map[string]any
		holds            string // "" when the page went on
		wrong            bool
	}{
		{name: "too short for the code", page: `<input id="code" maxlength="4">`, holds: "4815", wrong: true},
		{name: "too short, with keys", page: `<input id="code" maxlength="4">`, args: slowly, holds: "4815", wrong: true},
		{name: "cuts it", page: changes + `value.slice(0, 3) }</script>`, holds: "481", wrong: true},
		{name: "cuts it, with keys", page: changes + `value.slice(0, 3) }</script>`, args: slowly, holds: "481", wrong: true},
		{name: "drops the letters", page: changes + `value.replace(/[a-z]/g, '') }</script>`, code: "a1b2c3", holds: "123", wrong: true},
		{name: "cuts it and goes to a button", page: `<input id="code" maxlength="4"><button id="go">Go</button><script>
code.addEventListener('input', () => { if (code.value.length === 4) { document.getElementById('go').focus(); } });</script>`, holds: "4815", wrong: true},
		{name: "adds a hyphen", page: changes + `value.replace(/-/g, '').replace(/^(...)(.)/, '$1-$2') }</script>`, holds: "481-516"},
		{name: "adds a hyphen, with keys", page: changes + `value.replace(/-/g, '').replace(/^(...)(.)/, '$1-$2') }</script>`, args: slowly, holds: "481-516"},
		{name: "takes a hyphen out", page: changes + `value.replace(/-/g, '') }</script>`, code: "481-516", holds: "481516"},
		{name: "writes capitals", page: changes + `value.toUpperCase() }</script>`, code: "ab12cd", holds: "AB12CD"},
		{name: "boxes for two", page: `<input id="code" maxlength="2"><input maxlength="2"><input type="hidden" value="x"><input maxlength="2"><script>
var boxes = [...document.querySelectorAll('input:not([type=hidden])')];
boxes.forEach((box, i) => box.addEventListener('input', () => { if (box.value.length === 2 && boxes[i + 1]) { boxes[i + 1].focus(); } }));</script>`, holds: "48"},
		{name: "sends it at once", page: `<input id="code"><script>
code.addEventListener('input', () => { if (code.value.length === 6) { location.href = '/gone'; } });</script>`},
		{name: "sends it at once, with keys", page: `<input id="code"><script>
code.addEventListener('input', () => { if (code.value.length === 6) { location.href = '/gone'; } });</script>`, args: slowly},
		{name: "goes on without a new page", page: `<input id="code"><script>
code.addEventListener('input', () => { if (code.value.length === 6) { code.remove(); } });</script>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := tc.code
			if code == "" {
				code = testCode
			}
			s := newSignInTest(t, tc.page)
			s.card.open = answered(tools.SignInAnswered, code)
			res := parityExec(t, s.registry, "browser_type", askCode(tc.args))
			if tc.holds != "" {
				require.Equal(t, tc.holds, s.eval(t, "code.value"))
			}
			require.NotContains(t, res.ForLLM, code)
			if tc.wrong {
				require.True(t, res.IsError, res.ForLLM)
				require.Equal(t, "browser_type: the page changed what was entered, so the field does not hold the person's code. "+
					"Look at the page before you ask again", res.ForLLM)
				require.NotContains(t, res.ForLLM, tc.holds)
				require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
				return
			}
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, tools.SignInAnswered, s.card.closed[0])
		})
	}
}
