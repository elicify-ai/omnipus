package browser

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// An alert of the page before is not the reason why the next address doesn't
// answer. The call says that the load failed, and the tab is blank.
func TestDialogOfPageBefore_IsNotWhyTheLoadFailed(t *testing.T) {
	for name, row := range map[string]struct {
		html  string
		click bool
	}{
		"open before the load": {html: dialogOpenHTML, click: true},
		"opens during the load": {html: `<!doctype html><html><body>words
<script>setTimeout(function () { alert('Held?'); }, 1000);</script></body></html>`},
	} {
		t.Run(name, func(t *testing.T) {
			registry, _ := parityRegistry(t)
			pages := a16PageServer(t)
			asked := make(chan struct{}, 1)
			pages.mux.HandleFunc("/silent", func(_ http.ResponseWriter, r *http.Request) {
				asked <- struct{}{}
				select {
				case <-r.Context().Done():
				case <-time.After(time.Minute):
				}
			})
			parityNavigate(t, registry, pages.url+"/gone")
			parityNavigate(t, registry, pages.serveAt(t, "/held", row.html))
			if row.click {
				openDialogByClick(t, registry)
			}

			res := parityExec(t, registry, "browser_navigate", map[string]any{"url": pages.url + "/silent"})
			require.Len(t, asked, 1, "the address was asked for")
			require.True(t, res.IsError, "the address never answers; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "page load failed")
			require.NotContains(t, res.ForLLM, "blocked by", "the old alert is not the reason")
			require.NotContains(t, res.ForLLM, "could NOT be steered away", "the tab was left blank")

			require.Eventually(t, func() bool {
				list := parityExec(t, registry, "browser_list_tabs", map[string]any{})
				return strings.Contains(list.ForLLM, `"`+BlankPageURL+`"`)
			}, 3*time.Second, 100*time.Millisecond, "the tab is blank")
			res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
			require.False(t, res.IsError, "asking for a dialog is not an error; got: %s", res.ForLLM)
			require.Nil(t, decodeJSON(t, res.ForLLM)["dialog"], "the alert went with its page; got: %s", res.ForLLM)
		})
	}
}

// requireOpensAtOnce navigates and fails when the call waits for the page limit.
func requireOpensAtOnce(t *testing.T, registry *tools.ToolRegistry, args map[string]any) *tools.ToolResult {
	t.Helper()
	began := time.Now()
	res := parityExec(t, registry, "browser_navigate", args)
	require.Less(t, time.Since(began), 2*time.Second, "the call ends as soon as the dialog opens; got: %s", res.ForLLM)
	return res
}

// S-050.25: a dialog of the new page holds up its load. The page asked for is
// there, so the call is done; it names the dialog, and the answer lets the page go on.
func TestDialogOfNewPage_WhileItLoads_IsNamed(t *testing.T) {
	for _, row := range []struct{ kind, script string }{
		{"alert", "alert('Welcome?')"},
		{"confirm", "confirm('Welcome?')"},
		{"prompt", "prompt('Welcome?')"},
	} {
		t.Run(row.kind, func(t *testing.T) {
			registry, _ := parityRegistry(t)
			pages := a16PageServer(t)
			parityNavigate(t, registry, pages.url+"/gone")

			address := pages.serveAt(t, "/greets", `<!doctype html><html><head><title>Greeting</title></head><body><script>`+
				row.script+`;</script>words of the page</body></html>`)
			res := requireOpensAtOnce(t, registry, map[string]any{"url": address})
			require.False(t, res.IsError, "the page asked for is there; got: %s", res.ForLLM)
			got := decodeJSON(t, res.ForLLM)
			require.Equal(t, `The page opened a `+row.kind+` dialog saying "Welcome?". The tab is blocked until you answer it `+
				`with browser_handle_dialog.`, got["dialog"])
			require.Equal(t, address, got["url"])
			require.NotContains(t, res.ForLLM, "loaded", "the page has not finished loading")
			require.NotContains(t, res.ForLLM, "retry")

			res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
			require.False(t, res.IsError, "the dialog can be answered; got: %s", res.ForLLM)
			res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "body"})
			require.False(t, res.IsError, "the page went on loading; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "words of the page")
			require.Equal(t, 1, pages.visitCount("/greets"), "the page was opened once")
		})
	}
}

// The same when the address is another place of the page that is there already.
func TestDialogOfNewPage_OtherPlaceOfTheSamePage_IsNamed(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	address := pages.serveAt(t, "/places", `<!doctype html><html><body>words
<script>addEventListener('hashchange', function () { alert('Moved?'); });</script></body></html>`)
	parityNavigate(t, registry, address)

	res := requireOpensAtOnce(t, registry, map[string]any{"url": address + "#second"})
	require.False(t, res.IsError, "the place asked for is there; got: %s", res.ForLLM)
	got := decodeJSON(t, res.ForLLM)
	require.Contains(t, got["dialog"], `saying "Moved?"`)
	require.Equal(t, address+"#second", got["url"])
}

// A refused address stays refused, also when its page opens a dialog.
func TestDialogOfNewPage_RefusedAddressAfterRedirect_StaysRefused(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	refused := strings.Replace(pages.serveAt(t, "/inside", `<!doctype html><html><body><script>alert('Inside?');</script>words</body></html>`),
		"127.0.0.1", "d.localhost", 1)
	pages.mux.HandleFunc("/leads-inside", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, refused, http.StatusFound)
	})
	parityNavigate(t, registry, pages.url+"/gone")

	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": pages.url + "/leads-inside"})
	require.Equal(t, 1, pages.visitCount("/inside"), "the page behind the redirect came")
	require.True(t, res.IsError, "the address is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "d.localhost")
	require.NotContains(t, res.ForLLM, "Inside?", "the page's dialog is not told")
	require.Eventually(t, func() bool {
		list := parityExec(t, registry, "browser_list_tabs", map[string]any{})
		return strings.Contains(list.ForLLM, `"`+BlankPageURL+`"`)
	}, 3*time.Second, 100*time.Millisecond, "the tab is blank")
}

// S-050.24: a call that raises the question whether to leave the page ends with
// it. The page asked for comes when the question is answered with yes.
func TestLeaveQuestionRaisedByNavigate_EndsTheCallAtOnce(t *testing.T) {
	for _, row := range []struct {
		name  string
		args  func(url string) map[string]any
		there string // the page asked for
	}{
		{"new address", func(url string) map[string]any { return map[string]any{"url": url + "/entered"} }, "/entered"},
		{"back", func(string) map[string]any { return map[string]any{"action": "back"} }, "/gone"},
		{"forward", func(string) map[string]any { return map[string]any{"action": "forward"} }, "/submitted"},
		{"same address again", func(url string) map[string]any { return map[string]any{"url": url + "/asks"} }, "/asks"},
	} {
		t.Run(row.name, func(t *testing.T) {
			registry, mgr := parityRegistry(t)
			pages := a16PageServer(t)
			parityNavigate(t, registry, pages.url+"/gone")
			parityNavigate(t, registry, pages.serveAt(t, "/asks", s050LeaveHTML))
			parityNavigate(t, registry, pages.url+"/submitted")
			res := parityExec(t, registry, "browser_navigate", map[string]any{"action": "back"})
			require.False(t, res.IsError, "back to the page that asks; got: %s", res.ForLLM)
			res = parityExec(t, registry, "browser_type", map[string]any{"selector": "#note", "text": "draft"})
			require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)
			before := pages.visitCount(row.there)

			res = requireOpensAtOnce(t, registry, row.args(pages.url))
			require.True(t, res.IsError, "the page asked for isn't there; got: %s", res.ForLLM)
			require.Equal(t, "browser_navigate: the page asks whether to leave it. browser_handle_dialog{accept:true} "+
				"leaves it and loses what was entered there, {accept:false} stays.", res.ForLLM)
			require.Equal(t, before, pages.visitCount(row.there), "the page was not left")
			dialog := mgr.PendingDialogOn(testSessionID)
			require.NotNil(t, dialog, "the question is still open")
			require.True(t, dialog.ByAgent, "the call raised it")

			tab, err := mgr.Session(testSessionID)
			require.NoError(t, err)
			var there atomic.Bool
			listenTab(tab, func(ev any) {
				if e, ok := ev.(*page.EventFrameNavigated); ok && strings.HasSuffix(e.Frame.URL, row.there) {
					there.Store(true)
				}
			})
			res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
			require.True(t, there.Load(), "the call ends only when the new page is there")
			require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
			require.Equal(t, dialogOpenLeft, decodeJSON(t, res.ForLLM)["note"])
			res = parityExec(t, registry, "browser_evaluate", map[string]any{
				"js": "location.pathname + ' ' + (document.getElementById('note') || {value: ''}).value",
			})
			require.False(t, res.IsError, "the page asked for is read; got: %s", res.ForLLM)
			require.Equal(t, row.there+" ", decodeJSON(t, res.ForLLM)["result"], "the page asked for, without the old text")
		})
	}
}

// A download leaves the page as it is, so there is no new page to wait for.
func TestLeaveQuestionRaisedByNavigate_ForADownload_EndsTheWait(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	pages.mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="report.bin"`)
		_, _ = w.Write([]byte("contents"))
	})
	parityNavigate(t, registry, pages.serveAt(t, "/asks", s050LeaveHTML))
	res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#note", "text": "draft"})
	require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)
	res = requireOpensAtOnce(t, registry, map[string]any{"url": pages.url + "/file"})
	require.Contains(t, res.ForLLM, "the page asks whether to leave it")

	began := time.Now()
	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.Less(t, time.Since(began), time.Second, "the call doesn't wait for a page; got: %s", res.ForLLM)
	require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
	require.Nil(t, decodeJSON(t, res.ForLLM)["note"], "the page was not left")
}
