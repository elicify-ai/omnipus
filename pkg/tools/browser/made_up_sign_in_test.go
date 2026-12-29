package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The card appears only on a real page.
func TestSignInStep_ImitatedPage(t *testing.T) {
	const page = `<!doctype html><input id="code">`
	rule := func(address string, more map[string]any) []any {
		more["address"] = address
		return []any{more}
	}
	open := func(t *testing.T, s *signInTest, address string, answers []any) {
		t.Helper()
		res := parityExec(t, s.registry, "browser_navigate", map[string]any{"url": address, "answers": answers})
		require.False(t, res.IsError, res.ForLLM)
	}

	t.Run("no card", func(t *testing.T) {
		s := newSignInTest(t, page)
		s.card.open = answered(tools.SignInAnswered, testCode)
		open(t, s, s.pages.url+"/step", rule(s.pages.url+"/step", map[string]any{"type": "text/html", "body": page}))
		for tool, args := range map[string]map[string]any{
			"browser_type": askCode(nil),
			"browser_wait": {"selector": "#later", "ask_person": "Tap 47"},
		} {
			res := parityExec(t, s.registry, tool, args)
			require.Empty(t, s.card.asked, tool)
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, tool+": "+madeUpPage+"Nobody was asked. "+withoutTheRule)
		}
		require.Empty(t, s.eval(t, "code.value"))
	})

	t.Run("no code, the page changed after the question", func(t *testing.T) {
		s := newSignInTest(t, page)
		open(t, s, s.pages.url+"/step", rule(s.pages.url+"/more.js", map[string]any{"body": "window.more = 'here'"}))
		s.card.open = func() *tools.SignInAnswer {
			s.eval(t, "var more = document.createElement('script'); more.src = '/more.js'; document.body.append(more); 'x'")
			require.Eventually(t, func() bool { return s.eval(t, "window.more === 'here' ? 'here' : ''") == "here" },
				10*time.Second, 50*time.Millisecond)
			return answered(tools.SignInAnswered, testCode)()
		}
		res := parityExec(t, s.registry, "browser_type", askCode(nil))
		require.Len(t, s.card.asked, 1)
		require.Empty(t, s.eval(t, "code.value"))
		require.True(t, res.IsError, res.ForLLM)
		require.Contains(t, res.ForLLM, madeUpPage+"Nothing was entered. "+withoutTheRule)
		require.NotContains(t, res.ForLLM, testCode)
		require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
	})

	// The third box loads something from the rule and waits for it, so the fourth
	// one is on an imitated page. A part of the code is in it by then.
	t.Run("part of the code, the page changed between the boxes", func(t *testing.T) {
		s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 2) {
  var more = new XMLHttpRequest(); more.open('GET', '/more.js', false); more.send(); window.more = more.responseText; } });`))
		s.card.open = answered(tools.SignInAnswered, testCode)
		open(t, s, s.pages.url+"/step", rule(s.pages.url+"/more.js", map[string]any{"body": "here"}))
		res := parityExec(t, s.registry, "browser_type", askCode(nil))
		require.Len(t, s.card.asked, 1)
		require.Equal(t, "here", s.eval(t, "window.more"), "the rule answered")
		require.Equal(t, "true", s.eval(t, `String(document.querySelector('input#remember[type="checkbox"]')?.checked)`),
			"the device checkbox is still present and checked after the code was refused")
		require.True(t, res.IsError, res.ForLLM)
		require.Equal(t, "browser_type: the page changed after 3 of 6 characters of the code were entered. "+
			"Look at the page before you ask again\nticked: \"Remember this device\"\nimitated_answers: 1", res.ForLLM)
		require.Equal(t, "4,8,1,,,", s.eval(t, "boxes.map(box => box.value).join()"))
		require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
	})

	t.Run("a rule that only blocks", func(t *testing.T) {
		s := newSignInTest(t, page)
		s.card.open = answered(tools.SignInAnswered, testCode)
		open(t, s, s.pages.url+"/step", rule(s.pages.url+"/more.js", map[string]any{"fail": true}))
		s.eval(t, "fetch('/more.js').catch(() => 0); 'x'")
		res := parityExec(t, s.registry, "browser_type", askCode(nil))
		require.False(t, res.IsError, res.ForLLM)
		require.Equal(t, testCode, s.eval(t, "code.value"))
	})
}
