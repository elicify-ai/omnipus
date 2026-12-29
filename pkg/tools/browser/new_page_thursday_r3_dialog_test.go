package browser

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const newPageR3ReceiptTitle = "Order receipt"

// The same-document receipt lets A's real awaited script stay in flight while
// the receipt asks its question. The server, not the tool, lets A return.
func TestNewPage_R3_DialogAnswerDuringFirstCallDoesNotNameSecondPage(t *testing.T) {
	f := newPageR3OpenOrder(t)
	first := f.send(t)
	opened := newPageR3Receive(t, f.opened, "receipt's confirmation dialog")
	require.Equal(t, f.base+"/receipt", opened.URL)
	wantNewPageFormOnce(t, f.events)

	answer := answerNewPageDialog(f.reg, f.b, true)
	requireNewPageDialogAnswer(t, answer, true, f.base+"/receipt")
	newPageR3Receive(t, f.waiting, "A's finishing request after B's navigation")
	require.Equal(t, "Confirmed order|/details|Order confirmed", newPageR3DOM(t, f.tab,
		`[document.title, location.pathname, document.querySelector('#state').textContent].join('|')`))
	require.Equal(t, []string{"GET /form", "POST /receipt order=tea", "POST /details order=tea", "GET /finish"}, f.events())
	select {
	case early := <-first:
		t.Fatalf("A returned before the site let its script finish: %s", early.ForLLM)
	default:
	}

	f.release()
	res := newPageR3Receive(t, first, "A's result")
	got := newPageR3FinishedOrder(t, res)
	newPageR1CheckUnreadableNote(t, got) // Exact M-152, with no new_page.
	require.NotContains(t, res.ForLLM, f.base+"/details", "A must not name the destination reached by B")
}

func TestNewPage_R3_RefusedDialogAnswerDoesNotHideReceipt(t *testing.T) {
	f := newPageR3OpenOrder(t)
	ended, resume := newPageR3BeforeNotes(t, f.mgr, f.a)
	first := f.send(t)
	opened := newPageR3Receive(t, f.opened, "receipt's confirmation dialog")
	require.Equal(t, f.base+"/receipt", opened.URL)

	// As a browser operator, dismiss the real dialog outside the answer tool.
	// Await Chrome's close notification and A's receipt before B can try.
	view, cancel := context.WithTimeout(f.tab, newPageFixtureWait)
	defer cancel()
	_, err := chromedp.Call(view, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: false})
	require.NoError(t, err, "Chrome dismisses the question without submitting the details")
	newPageR3Receive(t, f.closed, "Chrome's dialog-closed event")
	newPageR3Receive(t, f.waiting, "A's finishing request on its own receipt")
	f.release()
	newPageR3Receive(t, ended, "A's tool handler has finished, but its receipt has not been read")
	require.Nil(t, f.mgr.PendingDialogOnTab(testSessionID, f.tab), "the real close event cleared the manager's record")

	// Replay the genuine opening notification as stale bookkeeping at the race
	// boundary. Chrome, B's dispatch and its response are all real: the dialog
	// has already closed, so this attempt must find that there is none to answer.
	f.mgr.recordPendingDialog(testSessionID, chromedp.FromContext(f.tab).Target.TargetID, opened)
	require.NotNil(t, f.mgr.PendingDialogOnTab(testSessionID, f.tab), "B must reach the stale-dialog path, not just the empty-cache path")
	answer := answerNewPageDialog(f.reg, f.b, true)
	if answer.IsError {
		require.Contains(t, strings.ToLower(answer.ForLLM), "no dialog", "Chrome refused B because there was no dialog")
	} else {
		got := decodeFirstJSON(t, answer.ForLLM)
		require.Contains(t, got, "dialog", "a definitive no-dialog reply can be non-error")
		require.Nil(t, got["dialog"], "B did not answer a dialog")
		require.NotContains(t, got, "accepted", "B must not claim it accepted a dialog")
	}
	require.Equal(t, "Order receipt|/receipt|Order received", newPageR3DOM(t, f.tab,
		`[document.title, location.pathname, document.querySelector('#state').textContent].join('|')`))
	require.Equal(t, []string{"GET /form", "POST /receipt order=tea", "GET /finish"}, f.events(), "B sent no details request")

	resume()
	got := newPageR3FinishedOrder(t, newPageR3Receive(t, first, "A's result"))
	wantNewPage(t, got, f.base+"/receipt", newPageR3ReceiptTitle)
	require.NotContains(t, got, "page_change", "a definite no-dialog refusal does not make A's receipt uncertain")
}

type newPageR3Order struct {
	reg     *tools.ToolRegistry
	mgr     *BrowserManager
	a, b    context.Context
	tab     context.Context
	base    string
	events  func() []string
	opened  <-chan *page.EventJavascriptDialogOpening
	closed  <-chan *page.EventJavascriptDialogClosed
	waiting <-chan struct{}
	release func()
}

func newPageR3OpenOrder(t *testing.T) newPageR3Order {
	t.Helper()
	reg, mgr := parityRegistry(t)
	// The browser uses pushState to present genuine, same-origin server replies
	// without destroying A's awaited JavaScript context during the test.
	const form = `<p id="state">Not sent</p><script>
async function sendOrder() {
  await show('/receipt', 'Order receipt');
  if (confirm('Really send?')) await show('/details', 'Confirmed order');
  const finish = await fetch('/finish');
  return await finish.text();
}
async function show(path, title) {
  const response = await fetch(path, {method:'POST', body:new URLSearchParams({order:'tea'})});
  if (!response.ok) throw new Error(path + ': ' + response.status);
  document.querySelector('#state').textContent = await response.text();
  document.title = title;
  history.pushState({}, '', path);
}
</script>`
	waiting, goOn := make(chan struct{}), make(chan struct{})
	startedFinishing := sync.OnceFunc(func() { close(waiting) })
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form":    newPageHTML(newPageFormTitle, form),
		"/receipt": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("Order received")) },
		"/details": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("Order confirmed")) },
		"/finish": func(w http.ResponseWriter, r *http.Request) {
			startedFinishing()
			select {
			case <-goOn:
				_, _ = w.Write([]byte("A finished"))
			case <-r.Context().Done():
			}
		},
	})
	release := sync.OnceFunc(func() { close(goOn) })
	t.Cleanup(release)
	a, b := testsBaseAgentCtx(t.Name()+"/send"), testsBaseAgentCtx(t.Name()+"/answer")
	require.NotEqual(t, tools.ToolTurnID(a), tools.ToolTurnID(b))
	newPageOpen(t, reg, a, base+"/form")
	tab := newPageEvidenceTab(t, mgr)
	listen, cancel := context.WithCancel(tab)
	t.Cleanup(cancel)
	opened, closed := make(chan *page.EventJavascriptDialogOpening, 1), make(chan *page.EventJavascriptDialogClosed, 1)
	listenTab(listen, func(event any) {
		switch e := event.(type) {
		case *page.EventJavascriptDialogOpening:
			select {
			case opened <- e:
			default:
			}
		case *page.EventJavascriptDialogClosed:
			select {
			case closed <- e:
			default:
			}
		}
	})
	return newPageR3Order{reg, mgr, a, b, tab, base, events, opened, closed, waiting, release}
}

func (f newPageR3Order) send(t *testing.T) <-chan *tools.ToolResult {
	t.Helper()
	ctx, cancel := context.WithCancel(f.a)
	out, exited := make(chan *tools.ToolResult, 1), make(chan struct{})
	go func() {
		defer close(exited)
		out <- f.reg.Execute(ctx, "browser_evaluate", map[string]any{"js": "sendOrder()"})
	}()
	t.Cleanup(func() {
		cancel()
		newPageR3Receive(t, exited, "the sending goroutine to stop")
	})
	return out
}

// Only the no-effect control uses this checkpoint. Give B the entire interval
// after A's action but before its result reads the receipt.
func newPageR3BeforeNotes(t *testing.T, mgr *BrowserManager, a context.Context) (<-chan struct{}, func()) {
	t.Helper()
	ended, goOn := make(chan struct{}), make(chan struct{})
	original := callWatchers
	resume := sync.OnceFunc(func() { close(goOn) })
	callWatchers = append(append([]callWatcher(nil), original...), callWatcher{
		ended: func(ctx context.Context, call browserCall, _ *tools.ToolResult) {
			if call.scope.mgr == mgr && call.tool == "browser_evaluate" && tools.ToolTurnID(ctx) == tools.ToolTurnID(a) {
				close(ended)
				select {
				case <-goOn:
				case <-ctx.Done():
				}
			}
		},
	})
	t.Cleanup(func() { resume(); callWatchers = original })
	return ended, resume
}

func newPageR3Receive[T any](t *testing.T, ready <-chan T, what string) T {
	t.Helper()
	limit, cancel := context.WithTimeout(context.Background(), newPageFixtureWait)
	defer cancel()
	select {
	case value := <-ready:
		return value
	case <-limit.Done():
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func newPageR3FinishedOrder(t *testing.T, res *tools.ToolResult) map[string]any {
	t.Helper()
	require.False(t, res.IsError, "A's script completed: %s", res.ForLLM)
	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, "A finished", got["result"], "A received the site's finishing reply")
	return got
}

func newPageR3DOM(t *testing.T, tab context.Context, js string) string {
	t.Helper()
	view, cancel := context.WithTimeout(tab, newPageFixtureWait)
	defer cancel()
	var got string
	require.NoError(t, runTab(view, evaluateScript(js, &got)), "observe Chrome independently of the tool result")
	return got
}
