package browser

// let_go_waiting_test.go: a release still waits for Chrome's answer when its tab is
// closed, the browser starts again or a person takes the wheel. The wait ends with
// its page, and nothing of it reaches another one.
//
// Written together with the code.

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// oweTwo holds two keys in the page and lets a call wait for them in vain. first
// is on its way, and second would follow it.
func oweTwo(t *testing.T, tab context.Context) (first, second *lateAnswer) {
	t.Helper()
	p := pointerBehindDialog(t, tab)
	require.NoError(t, p.hold(tab, []chromedp.Modifier{chromedp.ModifierShift, chromedp.ModifierCtrl}))
	events := p.stillDown()
	require.Len(t, events, 2)
	first, second = &lateAnswer{answered: make(chan struct{})}, &lateAnswer{answered: make(chan struct{})}
	close(second.answered)
	oweReleases(tab, []lastEvent{unconfirmed(events[0], false, first), unconfirmed(events[1], false, second)})
	sendOwedWithin(t, tab)
	require.EqualValues(t, 1, first.waiting.Load(), "the first one waits for its answer")
	return first, second
}

// requireWaitOver checks that the wait has ended without an answer. An answer that
// comes now reaches nobody.
func requireWaitOver(t *testing.T, first, second *lateAnswer) {
	t.Helper()
	require.Eventually(t, func() bool { return first.waiting.Load() == 0 }, 5*time.Second, 20*time.Millisecond, "nothing hangs")
	close(first.answered)
	time.Sleep(300 * time.Millisecond)
	require.EqualValues(t, 1, first.sent.Load())
	require.Zero(t, second.sent.Load(), "nothing follows")
}

func requireForgotten(t *testing.T, at *chromedp.Target) {
	t.Helper()
	require.Eventually(t, func() bool { _, known := owedByTab.Load(at); return !known }, 5*time.Second, 20*time.Millisecond,
		"nothing is kept for a tab that is gone")
}

func TestLetGoBehindDialog_NotConfirmed_TheTabIsClosed(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/let-go", letGoHTML))
	sid, tab := onlyTab(t, mgr)
	at := chromedp.FromContext(tab).Target
	first, second := oweTwo(t, tab)
	res := parityExec(t, registry, "browser_open_tab", map[string]any{"url": pages.serveAt(t, "/another", letGoHTML)})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	_, _, err := mgr.CloseTab(sid, 0)
	require.NoError(t, err)

	requireWaitOver(t, first, second)
	requireForgotten(t, at)
	_, other := onlyTab(t, mgr)
	require.Empty(t, seenInPage(t, other), "the other tab gets nothing")
}

func TestLetGoBehindDialog_NotConfirmed_TheBrowserStartsAgain(t *testing.T) {
	home := t.TempDir()
	cfg := parityCfgProfile(t, filepath.Join(home, "browser", "profiles", "default"))
	coord := NewBrowserCoordinator(home, cfg)
	t.Cleanup(func() { coord.Shutdown() })
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, testKey)
	t.Cleanup(mgr.Shutdown)
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, t.TempDir(), true))
	url := a16PageServer(t).serveAt(t, "/let-go", letGoHTML)
	parityNavigate(t, registry, url)
	_, tab := onlyTab(t, mgr)
	at := chromedp.FromContext(tab).Target
	first, second := oweTwo(t, tab)

	before := coord.PID()
	coord.mu.Lock()
	chrome := coord.cmd
	coord.mu.Unlock()
	require.NotNil(t, chrome)
	require.NoError(t, chrome.Process.Kill())
	require.Eventually(t, func() bool { pid := coord.PID(); return pid != 0 && pid != before },
		30*time.Second, 100*time.Millisecond, "Chrome starts again")
	require.Eventually(t, func() bool {
		return !parityExec(t, registry, "browser_navigate", map[string]any{"url": url}).IsError
	}, 30*time.Second, 500*time.Millisecond, "the agent works again")

	requireWaitOver(t, first, second)
	requireForgotten(t, at)
	_, now := onlyTab(t, mgr)
	require.NotSame(t, at, chromedp.FromContext(now).Target)
	require.Empty(t, seenInPage(t, now), "the new browser gets nothing")
}

func TestLetGoBehindDialog_NotConfirmed_APersonTakesTheWheel(t *testing.T) {
	open := func(t *testing.T, pages *a16Pages, html string) (*parityWheel, context.Context) {
		t.Helper()
		w := newControlParityWheel(t)
		res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": pages.serveAt(t, "/let-go", html)})
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		return w, w.personTabCtx(t)
	}

	// Otherwise the person would go on with keys that the agent holds.
	t.Run("and stays on the page", func(t *testing.T) {
		w, tab := open(t, a16PageServer(t), letGoHTML)
		first, second := oweTwo(t, tab)
		w.personCaptureReady(t)
		close(first.answered)
		requireSeen(t, tab, "Control up, Shift up")
		w.personClickAt(t, 300, 300)
		requireSeen(t, tab, "Control up, Shift up, mouse up")
		require.EqualValues(t, 1, first.sent.Load())
		require.EqualValues(t, 1, second.sent.Load())
	})

	t.Run("and opens another page", func(t *testing.T) {
		pages := a16PageServer(t)
		pages.serveAt(t, "/another", letGoHTML)
		w, tab := open(t, pages, `<!doctype html><a href="/another" style="position:fixed;left:200px;top:200px;width:200px;height:200px">go</a>`+letGoScript)
		first, second := oweTwo(t, tab)
		w.personCaptureReady(t)
		w.personClickAt(t, 300, 300)
		require.Eventually(t, func() bool {
			var path string
			return runTab(tab, evaluateScript("location.pathname", &path)) == nil && path == "/another"
		}, 10*time.Second, 50*time.Millisecond, "the person has opened the other page")
		requireWaitOver(t, first, second)
		require.Empty(t, seenInPage(t, tab), "the page of the person gets nothing")
	})
}
