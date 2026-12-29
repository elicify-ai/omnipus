package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// nextDoorTest is a real sign-in page in the first tab. Its page opens a second tab.
type nextDoorTest struct {
	*newTabsTest
	first string
}

func startNextDoorTest(t *testing.T) *nextDoorTest {
	t.Helper()
	n := &nextDoorTest{newTabsTest: startNewTabsTest(t)}
	n.first = n.pages.serveAt(t, "/firsttab", openedTabForm+`<button id="second" onclick="window.opened = window.open('/signinform')">Second</button>`)
	n.must(t, "browser_navigate", map[string]any{"url": n.first})
	return n
}

// openSecond opens a second tab from the page and goes there.
func (n *nextDoorTest) openSecond(t *testing.T) {
	t.Helper()
	n.must(t, "browser_click", map[string]any{"selector": "#second"})
	n.waitForTab(t)
	n.must(t, "browser_switch_tab", map[string]any{"tab_id": n.listedID(t, 1)})
	require.Equal(t, "connected", n.js(t, "window.opener ? 'connected' : 'alone'"))
}

// imitate shows an imitated page at the address in the open tab.
func (n *nextDoorTest) imitate(t *testing.T, address string) {
	t.Helper()
	n.must(t, "browser_navigate", map[string]any{"url": address, "answers": []any{
		map[string]any{"address": address, "type": "text/html", "body": openedTabForm},
	}})
}

// firstTakesLogin goes to the first tab and types the password there.
func (n *nextDoorTest) firstTakesLogin(t *testing.T) (typed bool, text string) {
	t.Helper()
	n.must(t, "browser_switch_tab", map[string]any{"tab_id": n.listedID(t, 0)})
	return n.typesPassword(t)
}

func (n *nextDoorTest) firstRefuses(t *testing.T) {
	t.Helper()
	typed, text := n.firstTakesLogin(t)
	require.False(t, typed, text)
	require.Contains(t, text, "browser_type: "+otherTabMadeUp+"The saved login was not typed. "+afterOtherTab)
}

// reloadedTakesLogin opens the page in the first tab again and types there.
func (n *nextDoorTest) reloadedTakesLogin(t *testing.T) {
	t.Helper()
	n.must(t, "browser_navigate", map[string]any{"url": n.first})
	typed, text := n.firstTakesLogin(t)
	require.True(t, typed, text)
}

// A real page that an imitated page in another tab can reach gets no login.
func TestSavedLogin_ImitatedPageNextDoor(t *testing.T) {
	t.Run("still there", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		n.imitate(t, n.form)
		require.Equal(t, "can read it", n.js(t, "window.opener.document.querySelector('#pw') ? 'can read it' : ''"))
		n.firstRefuses(t)
		n.must(t, "browser_navigate", map[string]any{"url": n.first})
		n.firstRefuses(t)
	})
	t.Run("moved on", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		n.imitate(t, n.form)
		n.must(t, "browser_navigate", map[string]any{"url": n.form, "answers": []any{}})
		n.firstRefuses(t)
		n.reloadedTakesLogin(t)
	})
	t.Run("closed", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		n.imitate(t, n.form)
		n.must(t, "browser_close_tab", map[string]any{"tab_id": n.listedID(t, 1)})
		n.firstRefuses(t)
		n.reloadedTakesLogin(t)
	})
	t.Run("closed itself", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		n.imitate(t, n.form)
		n.js(t, "setTimeout(() => window.close(), 300); 'x'")
		n.must(t, "browser_switch_tab", map[string]any{"tab_id": n.listedID(t, 0)})
		require.Eventually(t, func() bool { return n.js(t, "String(window.opened.closed)") == "true" },
			10*time.Second, 100*time.Millisecond)
		n.firstRefuses(t)
		n.reloadedTakesLogin(t)
	})
	t.Run("another website", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		n.imitate(t, a16PageServer(t).url+"/elsewhere")
		n.firstRefuses(t)
	})
}

func TestSavedLogin_OtherTabsThatDoNoHarm(t *testing.T) {
	t.Run("a real page", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.openSecond(t)
		typed, text := n.firstTakesLogin(t)
		require.True(t, typed, text)
	})
	t.Run("an imitated page that is not connected", func(t *testing.T) {
		n := startNextDoorTest(t)
		n.must(t, "browser_open_tab", map[string]any{"url": n.form})
		n.waitForTab(t)
		n.must(t, "browser_switch_tab", map[string]any{"tab_id": n.listedID(t, 1)})
		require.Equal(t, "alone", n.js(t, "window.opener ? 'connected' : 'alone'"))
		n.imitate(t, n.form)
		typed, text := n.firstTakesLogin(t)
		require.True(t, typed, text)
	})
}

// The card for a code follows the same rule.
func TestSignInStep_ImitatedPageNextDoor(t *testing.T) {
	s := newSignInTest(t, `<input id="code"><button id="second" onclick="window.open('about:blank')">Second</button>`)
	s.card.open = answered(tools.SignInAnswered, testCode)
	do := func(name string, args map[string]any) string {
		t.Helper()
		res := parityExec(t, s.registry, name, args)
		require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
		return res.ForLLM
	}
	do("browser_click", map[string]any{"selector": "#second"})
	require.Eventually(t, func() bool {
		all, _ := decodeJSON(t, do("browser_list_tabs", nil))["tabs"].([]any)
		return len(all) == 2
	}, 15*time.Second, 100*time.Millisecond)
	tabID := func(pos int) string {
		return testListedTabIDAt(t, decodeJSON(t, do("browser_list_tabs", nil)), "tabs", pos)
	}
	do("browser_switch_tab", map[string]any{"tab_id": tabID(1)})
	address := s.pages.url + "/imitated"
	do("browser_navigate", map[string]any{"url": address, "answers": []any{
		map[string]any{"address": address, "type": "text/html", "body": "<!doctype html>"},
	}})
	do("browser_switch_tab", map[string]any{"tab_id": tabID(0)})

	res := parityExec(t, s.registry, "browser_type", askCode(nil))
	require.Empty(t, s.card.asked)
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_type: "+otherTabMadeUp+"Nobody was asked. "+afterOtherTab)
	require.Empty(t, s.eval(t, "code.value"))
}
