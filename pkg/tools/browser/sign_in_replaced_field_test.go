package browser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Some sign-in pages show a field that only looks like one, and put the real one in
// its place when it gets the focus. The code goes into no field that is gone, and the
// next card is for the real one.
func TestSignInStep_Code_ThePageReplacesTheFieldOnFocus(t *testing.T) {
	const page = `<input id="code"><script>
var typed = 0, first = document.getElementById('code');
function swap() {
  var real = document.createElement('input');
  real.id = 'code';
  real.addEventListener('input', () => { typed++; });
  first.replaceWith(real);
}
first.addEventListener('input', () => { typed++; });
first.addEventListener('focus', () => { WHEN }, {once: true});</script>`
	for name, tc := range map[string]struct {
		when string
		args map[string]any
	}{
		"at once":                       {when: "swap();"},
		"at once, with keys":            {when: "swap();", args: map[string]any{"slowly": true}},
		"after the page's own handlers": {when: "queueMicrotask(swap);"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, strings.Replace(page, "WHEN", tc.when, 1))
			s.card.open = answered(tools.SignInAnswered, testCode)
			res := parityExec(t, s.registry, "browser_type", askCode(tc.args))
			require.True(t, res.IsError, res.ForLLM)
			require.Equal(t, "browser_type: the page has changed since the card was shown (now: "+s.pages.url+
				"/step), so nothing was entered. Look at the page.", res.ForLLM)
			require.Equal(t, tools.SignInPageChanged, s.card.closed[0])
			require.Equal(t, "0,", s.eval(t, "typed + ',' + document.getElementById('code').value"))

			res = parityExec(t, s.registry, "browser_type", askCode(tc.args))
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, tools.SignInAnswered, s.card.closed[0])
			require.Equal(t, testCode, s.eval(t, "document.getElementById('code').value"))
		})
	}
}

// The field that got the code is gone afterwards. That is no proof that the page took
// it: it can also show the same question again.
func TestSignInStep_Code_TheFieldIsGoneAfterTheCode(t *testing.T) {
	for name, tc := range map[string]struct {
		next  string
		known bool
	}{
		"a new empty field":           {next: `<input id="next" name="otp">`},
		"a new field with the code":   {next: `<input id="next" name="otp" value="` + testCode + `">`, known: true},
		"the next step":               {next: `<input id="next" name="device">`, known: true},
		"the next step, hidden field": {next: `<p id="next">Signed in</p><input name="otp" hidden>`, known: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, `<input id="code" name="otp"><script>
var field = document.getElementById('code');
field.addEventListener('input', () => { if (field.value.length === 6) { field.outerHTML = '`+tc.next+`'; } });</script>`)
			s.card.open = answered(tools.SignInAnswered, testCode)
			res := parityExec(t, s.registry, "browser_type", askCode(nil))
			require.Equal(t, "yes", s.eval(t, "document.getElementById('next') ? 'yes' : 'no'"))
			require.NotContains(t, res.ForLLM, testCode)
			if tc.known {
				require.False(t, res.IsError, res.ForLLM)
				require.Equal(t, tools.SignInAnswered, s.card.closed[0])
				return
			}
			require.True(t, res.IsError, res.ForLLM)
			require.Equal(t, "browser_type: the field could not be read afterwards. It is not known whether it holds the code", res.ForLLM)
			require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
		})
	}
}
