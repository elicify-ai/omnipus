package browser

import (
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// codeBoxes is a page with one box for each character of the code, before a
// check box and a button, as websites show it. next is the page's own script that
// goes on to the following box; boxes holds them all.
func codeBoxes(box, next string) string {
	return `<form>` + strings.Repeat(box, len(testCode)) +
		`<label><input id="remember" type="checkbox">Remember this device</label><button>Verify</button></form><script>
var boxes = [...document.querySelectorAll('input[type=text]')];
boxes[0].id = 'code';
boxes.forEach((box, i) => { var next = () => { if (box.value && boxes[i + 1]) { boxes[i + 1].focus(); } }; ` + next + ` });
</script>`
}

// The agent names the first box and nothing else: neither the page nor the call
// says that each box takes one character.
func TestSignInStep_Code_OneCharacterInEachBox(t *testing.T) {
	const box = `<input type="text">`
	for _, tc := range []struct{ name, html string }{
		{"the page goes on at each input", codeBoxes(box, `box.addEventListener('input', next);`)},
		{"the page goes on at each key", codeBoxes(box, `box.addEventListener('keyup', next);`)},
		{"the page never goes on", codeBoxes(box, ``)},
		{"something stands in the boxes", codeBoxes(`<input type="text" value="9">`, ``)},
		{"names that nobody sees", codeBoxes(`<label style="position:absolute;width:1px;height:1px;overflow:hidden">Digit</label>`+
			`<input type="text" aria-label="Digit">`, ``)},
		{"signs between them, in two rows", `<div style="width:200px">` + codeBoxes(`<input type="text" style="width:40px"> - `, ``) + `</div>`},
		{"a box opens after the one before", codeBoxes(`<input type="text" disabled>`,
			`box.disabled = i > 0; box.addEventListener('input', () => { if (boxes[i + 1]) { boxes[i + 1].disabled = false; } });`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, tc.html)
			s.card.open = answered(tools.SignInAnswered, testCode)
			res := parityExec(t, s.registry, "browser_type", askCode(nil))
			require.False(t, res.IsError, res.ForLLM)
			require.NotContains(t, res.ForLLM, testCode)
			require.Equal(t, "4,8,1,5,1,6", s.eval(t, "boxes.map(box => box.value).join()"))
			require.Equal(t, tools.SignInAnswered, s.card.closed[0])
		})
	}
}

// A field for the whole code gets the whole code, whatever stands next to it.
func TestSignInStep_Code_OneFieldForAll(t *testing.T) {
	for name, tc := range map[string]struct{ html, code, values string }{
		"among other fields": {`<input id="user" value="mia"><input id="code"><input id="device"><input id="note">`, testCode, "mia," + testCode + ",,"},
		"six fields with words at them": {
			`<label>Code<input id="code"></label>` + strings.Repeat(`<label>Other<input></label>`, 5), testCode, testCode + ",,,,,",
		},
		"six fields of two sizes": {
			`<input id="code">` + strings.Repeat(`<input>`, 2) + strings.Repeat(`<input style="width:300px">`, 3), testCode, testCode + ",,,,,",
		},
		"fewer boxes than characters":            {`<input id="code">` + strings.Repeat(`<input>`, 2), testCode, testCode + ",,"},
		"six boxes and a code with 8 characters": {`<input id="code">` + strings.Repeat(`<input>`, 5), "48151623", "48151623,,,,,"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, tc.html)
			s.card.open = answered(tools.SignInAnswered, tc.code)
			res := parityExec(t, s.registry, "browser_type", askCode(nil))
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, tc.values, s.eval(t, "[...document.querySelectorAll('input')].map(box => box.value).join()"))
		})
	}
}

// The page changes when the third box has its character. Nothing more goes out, and
// the person doesn't read that the code is in the page.
func TestSignInStep_Code_ThePageChangesBetweenTheBoxes(t *testing.T) {
	for name, change := range map[string]string{
		"new boxes": `window.rememberWasChecked = document.querySelector('#remember').checked;
			document.querySelector('form').outerHTML = '<input id="new">';`,
		"closes the rest": `boxes.slice(3).forEach(box => { box.disabled = true; });`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 2) { `+change+` } });`))
			s.card.open = answered(tools.SignInAnswered, testCode)
			res := parityExec(t, s.registry, "browser_type", askCode(nil))
			require.True(t, res.IsError, res.ForLLM)
			want := "browser_type: the page changed after 3 of 6 characters of the code were entered. " +
				"Look at the page before you ask again"
			switch name {
			case "new boxes":
				require.Equal(t, "true", s.eval(t, `String(window.rememberWasChecked)`), "the original box was checked just before the form was replaced")
				require.Equal(t, "true", s.eval(t, `String(!!document.querySelector('#new') && !document.querySelector('#remember'))`),
					"the replacement field is present and the checked box is gone")
				require.NotContains(t, res.ForLLM, "ticked:", "do not report the removed checkbox as still ticked")
			case "closes the rest":
				require.Equal(t, "true", s.eval(t, `String(document.querySelector('input#remember[type="checkbox"]')?.checked)`),
					"the checkbox is still present and checked when the later fields are disabled")
				want += "\nticked: \"Remember this device\""
			}
			require.Equal(t, want, res.ForLLM)
			require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
			require.Equal(t, "4,8,1,,,", s.eval(t, "boxes.map(box => box.value).join()"))
			require.Equal(t, "", s.eval(t, "(document.getElementById('new') || {value: ''}).value"))
		})
	}
}

// Another website that comes between two boxes gets nothing, also when its page
// looks the same.
func TestSignInStep_Code_AnotherWebsiteBetweenTheBoxes(t *testing.T) {
	page := codeBoxes(`<input type="text">`, ``)
	s := newSignInTest(t, page)
	other := strings.Replace(a16PageServer(t).serveAt(t, "/step", "<!doctype html>"+page), "127.0.0.1", "localhost", 1)
	tab, err := s.mgr.SessionContext(t.Context(), testSessionID)
	require.NoError(t, err)
	c, done := startTabCall(s.mgr, t.Context(), tab, 20*time.Second)
	defer done()
	dialog, stopWatch := watchForDialog(c)
	defer stopWatch()

	var typed int
	looks := 0
	err = onElement(c, "browser_type", Locator{Selector: "#code"}, lookToAct, true, func(el *foundElement) error {
		field, stepErr := keepField(tab, el)
		require.NoError(t, stepErr)
		defer field.release()
		// It is asked before each box, so this is the moment between two of them.
		p, stepErr := newPointer(el.ctx, c.call, func() bool {
			var filled int
			if callOn(el.ctx, el.id, `function() { return boxes.filter(box => box.value).length; }`, &filled) == nil && filled == 3 {
				looks++
				_, navErr := chromedp.Run(tab, chromedp.Navigate(other))
				require.NoError(t, navErr)
			}
			return false
		}, dialog)
		require.NoError(t, stepErr)
		typed, stepErr = field.fill(el, p, testCode, false)
		return stepErr
	})
	require.ErrorContains(t, err, "the page changed after 3 of 6 characters of the code were entered. Look at the page before you ask again")
	require.Equal(t, 3, typed)
	require.Equal(t, 1, looks)
	require.Equal(t, "localhost,,,,,,", s.eval(t, "[location.hostname].concat(boxes.map(box => box.value)).join()"))
}
