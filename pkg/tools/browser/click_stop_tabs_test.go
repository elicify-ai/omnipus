package browser

// click_stop_tabs_test.go: somebody presses Stop while a click runs (FR-049). The
// call ends within a second, and what is open stays open. A click that Chrome has
// confirmed is done, also when the Stop cuts off the waiting for what follows
// (S-050.6). Only without that answer it is not known whether it arrived.
//
// Written together with the code.

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const clickStopHTML = `<!doctype html><title>the person's page</title>
<button id="plain" onclick="window.open('/popup')">plain</button>
<button id="dialog" onclick="window.open('/popup');alert('opened')">dialog</button>
<button id="nothing">nothing</button>
<button id="held" onmouseup="var r = new XMLHttpRequest(); r.open('GET', '/held', false); r.send()">held</button>`

// clickAndStop clicks in the person's tab, presses Stop when waiting is closed, and
// returns its result.
func clickAndStop(t *testing.T, registry *tools.ToolRegistry, mgr *BrowserManager, button string, waiting <-chan struct{}) *tools.ToolResult {
	t.Helper()
	turn, stop := context.WithCancel(testsBaseAgentCtx("click-stop"))
	defer stop()
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- registry.Execute(turn, "browser_click", map[string]any{"selector": "#" + button})
	}()
	select {
	case <-waiting:
	case res := <-done:
		t.Fatalf("the click ended before the Stop: %s", res.ForLLM)
	case <-time.After(20 * time.Second):
		t.Fatal("the click never came to the place of the Stop")
	}
	time.Sleep(300 * time.Millisecond) // the click waits now
	require.Equal(t, 1, mgr.InFlight(), "the click is running")
	stop()
	var res *tools.ToolResult
	select {
	case res = <-done:
	case <-time.After(time.Second):
		t.Fatal("the click did not end within 1 s of the Stop")
	}
	require.Equal(t, 0, mgr.InFlight(), "no call is running")
	return res
}

// requireClickDone checks the result of a click that has arrived before the Stop.
func requireClickDone(t *testing.T, res *tools.ToolResult) map[string]any {
	t.Helper()
	require.False(t, res.IsError, "the click is done, so the agent must not repeat it; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "not known whether it arrived")
	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, true, got["success"], res.ForLLM)
	require.Contains(t, got["note"], "It isn't known whether this click opened a new tab", res.ForLLM)
	return got
}

// openPersonsTab opens the page in the tab of the person.
func openPersonsTab(t *testing.T) (*tools.ToolRegistry, *BrowserManager, context.Context, *a16Pages) {
	t.Helper()
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, parityCfg(t), security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newOperatorResolver(m) })
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }
	pages := a16PageServer(t)
	pages.serveAt(t, "/popup", "<!doctype html><title>popup</title>popup")
	res := mustGetTool(t, registry, "browser_navigate").Execute(testsBaseAgentCtx("click-stop"),
		map[string]any{"url": pages.serveAt(t, "/opens", clickStopHTML)})
	require.False(t, res.IsError, "test setup; got: %s", res.ForLLM)
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	for _, se := range mgr.sessions {
		if len(se.tabs) == 1 {
			return registry, mgr, se.tabs[0].ctx, pages
		}
	}
	t.Fatal("test setup: the person has no tab")
	return nil, nil, nil, nil
}

func requirePageOpen(t *testing.T, tab context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	var title string
	require.NoError(t, runTab(ctx, evaluateScript("document.title", &title)), "the person's tab still answers")
	require.Equal(t, "the person's page", title)
}

func TestClick_StopWhileTheTabsAreListed(t *testing.T) {
	for _, button := range []string{"nothing", "dialog"} {
		t.Run(button, func(t *testing.T) {
			registry, mgr, tab, _ := openPersonsTab(t)
			waiting, once := make(chan struct{}), sync.Once{}
			mgr.mu.Lock()
			mgr.listTargets = func(ctx context.Context) ([]*target.Info, error) { // as Chrome that doesn't answer
				once.Do(func() { close(waiting) })
				<-ctx.Done()
				return nil, ctx.Err()
			}
			mgr.mu.Unlock()

			got := requireClickDone(t, clickAndStop(t, registry, mgr, button, waiting))

			if button == "dialog" {
				require.Contains(t, got["dialog"], `saying "opened"`)
				answer, cancel := context.WithTimeout(tab, 5*time.Second)
				defer cancel()
				require.NoError(t, handleJavaScriptDialogFn(answer, true, "", false))
			}
			requirePageOpen(t, tab)
		})
	}
}

func TestClick_StopWhileANewTabIsTakenIn(t *testing.T) {
	registry, mgr, tab, _ := openPersonsTab(t)
	waiting, attaching, goOn := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var listed, attached sync.Once
	mgr.mu.Lock()
	// The click lists the tabs only when Chrome has confirmed it. The tab can be
	// there before that.
	mgr.listTargets = func(ctx context.Context) ([]*target.Info, error) {
		infos, err := chromedp.Targets(ctx)
		listed.Do(func() { close(waiting) })
		return infos, err
	}
	mgr.mu.Unlock()
	mgr.createTabFn = func(parent context.Context, id target.ID) (*tabEntry, error) { // attaching takes long
		attached.Do(func() { close(attaching) })
		select {
		case <-goOn:
		case <-parent.Done():
			return nil, parent.Err()
		}
		ctx, cancel := chromedp.NewContext(parent, chromedp.WithTargetID(id))
		if err := chromedp.Do(ctx); err != nil {
			cancel()
			return nil, err
		}
		return &tabEntry{ctx: ctx, cancel: cancel, targetID: id}, nil
	}

	requireClickDone(t, clickAndStop(t, registry, mgr, "plain", waiting))

	select {
	case <-attaching:
	default:
		t.Fatal("test setup: no new tab was being taken in at the Stop")
	}
	requirePageOpen(t, tab)
	require.Equal(t, 1, mgr.OpenTabCount(), "the new tab is still being taken in")
	close(goOn)
	require.Eventually(t, func() bool { return mgr.OpenTabCount() == 2 }, 10*time.Second, 50*time.Millisecond,
		"the Stop ended the click, not the taking in of the new tab")
	requirePageOpen(t, tab)
}

func TestClick_StopWhileTheNextPageLoads(t *testing.T) {
	registry, mgr, _, _ := openPersonsTab(t)
	s := a25NewServer(t)
	res := registry.Execute(testsBaseAgentCtx("click-stop"), "browser_navigate",
		map[string]any{"url": s.url + "/form25?to=/never25"})
	require.False(t, res.IsError, "test setup; got: %s", res.ForLLM)
	waiting := make(chan struct{})
	go func() {
		defer close(waiting)
		for end := time.Now().Add(20 * time.Second); s.arrivals("/never25") == 0 && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
	}()

	got := requireClickDone(t, clickAndStop(t, registry, mgr, "send", waiting))

	require.Equal(t, m89DoneNotThereYet, got["page_change"])
	a25ArrivedOnce(t, s, "/never25")
}

// The page holds the release until the server answers, so Chrome can't confirm it.
func TestClick_StopBeforeTheReleaseIsConfirmed(t *testing.T) {
	registry, mgr, tab, pages := openPersonsTab(t)
	waiting, answer, once := make(chan struct{}), make(chan struct{}), sync.Once{}
	goOn := sync.OnceFunc(func() { close(answer) })
	t.Cleanup(goOn)
	pages.mux.HandleFunc("/held", func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(waiting) })
		<-answer
	})

	res := clickAndStop(t, registry, mgr, "held", waiting)

	require.True(t, res.IsError, "nobody knows whether the click arrived; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_click: the click was sent, but it is not known whether it arrived")
	require.Contains(t, res.ForLLM, "Look at the page before you repeat it.")
	goOn()
	requirePageOpen(t, tab)
}
