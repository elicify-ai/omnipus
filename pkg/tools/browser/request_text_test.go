package browser

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// requestText asks for the text that came back for one request.
func requestText(t *testing.T, registry *tools.ToolRegistry, number int) *tools.ToolResult {
	t.Helper()
	return parityExec(t, registry, "browser_get_text", map[string]any{"source": "network", "request": float64(number)})
}

func requestGone(number int) string {
	return fmt.Sprintf("browser_get_text: the answer to request %d is no longer available. Repeat the action and ask again.", number)
}

// answerWith lets the page server answer a path with a text.
func answerWith(pages *a16Pages, path string, times int, text string) {
	pages.mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "x-own")
		for range times {
			fmt.Fprint(w, text)
		}
	})
}

// A dialog blocks the tab, whatever request the agent asks for (S-050.20).
func TestRequestText_DialogOpen_NamesTheDialog(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	answerWith(pages, "/words", 1, "the words")
	parityNavigate(t, registry, pages.url+"/gone")
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML+
		`<script>fetch('/words'); fetch('http://127.0.0.1:1/nobody').catch(() => {})</script>`))
	list := networkListWait(t, registry, nil, func(list string) bool {
		words := networkFinished(t, list, "GET", "/words")
		return strings.Contains(words, " 200 ") && strings.Contains(words, ", 9 bytes,") &&
			strings.Contains(networkFinished(t, list, "GET", "http://127.0.0.1:1/nobody"), ", failed: ")
	}, "both requests as ended")
	held := networkRequestNumber(t, list, "GET", "/words")
	numbers := map[string]int{
		"of an earlier page": 1, "of this page": held, "failed": networkRequestNumber(t, list, "GET", "http://127.0.0.1:1/nobody"), "never made": 999,
	}
	openDialogByClick(t, registry)
	for name, number := range numbers {
		t.Run(name, func(t *testing.T) {
			requireRefusedAtOnce(t, heldRefusal, func() *tools.ToolResult { return requestText(t, registry, number) })
		})
	}

	res := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, res.ForLLM)
	res = requestText(t, registry, held)
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, "the words", decodeJSON(t, res.ForLLM)["text"])
	require.Equal(t, requestGone(1), requestText(t, registry, 1).ForLLM)
}

// "No longer available" is only said of an answer that the browser once had.
func TestRequestText_NoLongerAvailable_OnlyWhenThatIsTrue(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	other := strings.Replace(pages.url, "127.0.0.1", "localhost", 1)
	answerWith(pages, "/words", 1, "the words")
	answerWith(pages, "/large", 60, strings.Repeat("0123456789abcdef", 1<<16)) // 60 MB
	pages.serveAt(t, "/frame", "<title>Inner</title>frame")
	parityNavigate(t, registry, pages.url+"/gone")
	parityNavigate(t, registry, pages.serveAt(t, "/start", `<!doctype html><iframe id="f" src="`+other+`/frame"></iframe>`))
	do := func(args map[string]any) {
		t.Helper()
		res := parityExec(t, registry, "browser_evaluate", args)
		require.False(t, res.IsError, res.ForLLM)
	}
	do(map[string]any{"frame": "Inner", "js": "fetch('/words?inner').then(r => r.text())"})
	do(map[string]any{"js": "fetch('/large').then(r => r.text()).then(t => t.length)"})
	do(map[string]any{"js": "fetch('" + other + "/words?asked', {headers: {'x-own': '1'}}).then(r => r.text())"})
	list := networkListWait(t, registry, nil, func(list string) bool {
		return networkFinished(t, list, "OPTIONS", other+"/words?asked") != "" &&
			strings.Contains(networkFinished(t, list, "GET", other+"/words?inner"), " 200 ") &&
			strings.Contains(networkFinished(t, list, "GET", "/large"), " 200 ")
	}, "all requests as ended")
	inner := networkRequestNumber(t, list, "GET", other+"/words?inner")
	res := requestText(t, registry, inner)
	require.Equal(t, "the words", decodeJSON(t, res.ForLLM)["text"], "the embedded page has the answer")
	do(map[string]any{"js": "document.getElementById('f').remove(); 'x'"})

	large := networkRequestNumber(t, list, "GET", "/large")
	for name, row := range map[string]struct {
		number int
		says   string
	}{
		"of an earlier page":               {1, requestGone(1)},
		"thrown out by the browser":        {large, requestGone(large)},
		"of an embedded page that is gone": {inner, requestGone(inner)},
		"never made":                       {999, `browser_get_text: there is no request 999 in this tab. source "network" lists them with their numbers.`},
		"no number":                        {0, `browser_get_text: there is no request 0 in this tab. source "network" lists them with their numbers.`},
	} {
		t.Run(name, func(t *testing.T) {
			res := requestText(t, registry, row.number)
			require.True(t, res.IsError, res.ForLLM)
			require.Equal(t, row.says, res.ForLLM)
		})
	}
	t.Run("the browser asked for permission", func(t *testing.T) {
		res := requestText(t, registry, networkRequestNumber(t, list, "OPTIONS", other+"/words?asked"))
		require.False(t, res.IsError, res.ForLLM)
		require.Contains(t, decodeJSON(t, res.ForLLM)["note"], "this answer has no text")
	})
}

func TestRequestText_TabClosedMeanwhile(t *testing.T) {
	for name, row := range map[string]struct {
		own  bool
		says string
	}{
		"a tab that the person sees": {false, "browser_get_text: the tab was closed meanwhile, so nothing was done. " +
			"Open a new one with browser_open_tab."},
		"the agent's own tab": {true, "browser_get_text: your own tab is gone (it was closed, or the browser started again), " +
			"so nothing was done. Open a new one with browser_open_tab"},
	} {
		t.Run(name, func(t *testing.T) {
			registry, mgr := parityRegistry(t)
			pages := a16PageServer(t)
			if row.own {
				own, err := TabOwnerTurn(parityTurnID)
				require.NoError(t, err)
				_, err = mgr.OpenTurnTab(context.Background(), sessionKey(testKey, own))
				require.NoError(t, err)
				mgr.useOwnTabs(own, true)
			}
			parityNavigate(t, registry, pages.url+"/gone")
			_, tab := onlyTab(t, mgr)

			// The call stops on its way to the list of requests while the tab is
			// closed. The list itself stays free: the browser's events write into it,
			// and while one of them waits, no call gets any further.
			pageLogs.mu.Lock()
			ended := make(chan *tools.ToolResult, 1)
			go func() { ended <- requestText(t, registry, 1) }()
			reached := false
			for limit := time.Now().Add(20 * time.Second); !reached && time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
				// The profile lists every goroutine, however many there are.
				var stacks bytes.Buffer
				_ = pprof.Lookup("goroutine").WriteTo(&stacks, 1) // a buffer takes everything
				reached = strings.Contains(stacks.String(), "browser.requestDetails+")
			}
			c := chromedp.FromContext(tab)
			_, err := cdp.Call(context.Background(), c.Browser, target.CloseTarget, target.CloseTargetParams{TargetID: c.Target.TargetID})
			closed := false
			for limit := time.Now().Add(5 * time.Second); !closed && time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
				closed = closedInChrome(context.Background(), tab)
			}
			pageLogs.mu.Unlock()
			require.True(t, reached, "the call came to the list of requests")
			require.NoError(t, err)
			require.True(t, closed, "the tab was closed during the call")

			select {
			case res := <-ended:
				require.True(t, res.IsError, res.ForLLM)
				require.Equal(t, row.says, res.ForLLM)
			case <-time.After(20 * time.Second):
				t.Fatal("the call never ended")
			}
		})
	}
}

// A page that is busy still has the answer.
func TestRequestText_PageDoesNotAnswer(t *testing.T) {
	registry, mgr := parityRegistry(t)
	mgr.cfg.PageTimeout = 2 * time.Second
	pages := a16PageServer(t)
	// The page waits for this answer and does nothing else until the test ends.
	waits, end := make(chan struct{}), make(chan struct{})
	var once sync.Once
	pages.mux.HandleFunc("/wait", func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(waits) })
		<-end
	})
	defer close(end)
	parityNavigate(t, registry, pages.url+"/gone")
	_, tab := onlyTab(t, mgr)
	go func() {
		_, _ = chromedp.Run(tab, chromedp.Evaluate[any](
			`var r = new XMLHttpRequest(); r.open("GET", "/wait", false); r.send()`))
	}()
	select {
	case <-waits:
	case <-time.After(20 * time.Second):
		t.Fatal("the page never asked")
	}
	res := requestText(t, registry, 1)
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "the tab stopped answering")
}
