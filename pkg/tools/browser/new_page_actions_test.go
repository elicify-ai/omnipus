package browser

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// FR-050, Which calls: each of these public inputs submits a real form. The
// serving site witnesses the POST independently of the tool's new_page field.
func TestNewPage_SelectSubmitsAndNamesReceipt(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageActionSite(t, `<form method="post" action="/receipt">
<select id="order" name="order" onchange="this.form.requestSubmit()">
<option value="coffee">Coffee</option><option value="tea">Tea</option>
</select></form>`, newPageOrderReceipt)
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_select_option", map[string]any{"selector": "#order", "value": newPageFormValue})
	requireNewPageActionReceipt(t, res, base, events)
}

func TestNewPage_UploadSubmitsAndNamesReceipt(t *testing.T) {
	reg, home := parityAreaRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	const fileName = "order.txt"
	path := filepath.Join(home, fileName)
	require.NoError(t, os.WriteFile(path, []byte(newPageFormValue), 0o600))
	// A URL-encoded form sends the chosen file's basename. This fixture needs
	// no file storage at the server; the field must be set before it submits.
	base, events := newPageActionSite(t, `<form method="post" action="/receipt">
<input name="order" type="hidden" value="tea">
<input id="attachment" name="attachment" type="file" onchange="this.form.requestSubmit()">
</form>`, newPageReceiptWithField("attachment", fileName))
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_upload_file", map[string]any{"selector": "#attachment", "path": path})
	requireNewPageActionReceipt(t, res, base, events)
}

func TestNewPage_EvaluateSubmitsAndNamesReceipt(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageFormSite(t, `value="tea"`, newPageOrderReceipt)
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_evaluate", map[string]any{"js": `document.querySelector('form').submit(); 'sent'`})
	requireNewPageActionReceipt(t, res, base, events)
}

func TestNewPage_FieldsLastInputSubmitsAndNamesReceipt(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := WithToolPermission(testsBaseAgentCtx(t.Name()), func(string, map[string]any) ToolPermission { return ToolPermitted })
	// Use two option fields: neither needs a pointer click that could credit
	// the navigation independently of the form-fill action.
	base, events := newPageActionSite(t, `<form method="post" action="/receipt">
<select id="name" name="name"><option>Pat</option><option>Ada</option></select>
<select id="order" name="order" onchange="this.form.requestSubmit()">
<option value="coffee">Coffee</option><option value="tea">Tea</option>
</select></form>`, newPageReceiptWithField("name", "Ada"))
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_type", map[string]any{"fields": []any{
		map[string]any{"selector": "#name", "option": "Ada"},
		map[string]any{"selector": "#order", "option": "Tea"},
	}})
	requireNewPageActionReceipt(t, res, base, events)
}

var newPageOrderReceipt = newPageHTML(newPageThanks, `<p id="receipt">Order received</p>`)

func newPageActionSite(t *testing.T, form string, receipt http.HandlerFunc) (string, func() []string) {
	t.Helper()
	return newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, form), "/receipt": receipt,
	})
}

func newPageReceiptWithField(field, want string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if got := r.PostFormValue(field); got != want {
			newPageHTML("Wrong form data", "Incorrect submission")(w, r)
			return
		}
		newPageOrderReceipt(w, r)
	}
}

func requireNewPageActionReceipt(t *testing.T, res *tools.ToolResult, base string, events func() []string) {
	t.Helper()
	require.False(t, res.IsError, "the form action must succeed: %s", res.ForLLM)
	// Even if a tool forgets to wait for the new page, independently witness
	// the actual submission before diagnosing the captured tool result.
	require.Eventually(t, func() bool { return len(events()) >= 2 }, newPageFixtureWait, 10*time.Millisecond,
		"the form must reach the server")
	wantNewPageFormOnce(t, events)
	wantNewPage(t, decodeFirstJSON(t, res.ForLLM), base+"/receipt", newPageThanks)
}

// FR-050 distinguishes a replacement document (S-050.38) from a new history
// entry at the same address. The latter must not be called a new page.
func TestNewPage_SameAddressHistoryEntryIsNotNamed(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, `<button id="history" onclick="history.pushState({added: true}, '', location.href)">Record</button>`),
	})
	address := base + "/form"
	newPageOpen(t, reg, ctx, address)
	tab := newPageEvidenceTab(t, mgr)
	before := newPageHistory(t, tab)
	got := newPageClickJSON(t, newPageClick(reg, ctx, "#history"))
	after := newPageHistory(t, tab)
	require.Equal(t, before.CurrentIndex+1, after.CurrentIndex, "Chrome advanced by one history entry")
	require.Equal(t, address, after.Entries[after.CurrentIndex].URL, "the new entry uses the original address")
	require.Equal(t, []string{"GET /form"}, events(), "the original document was never reloaded")
	require.NotContains(t, got, "new_page", "a history entry at the same address must not be named")
}

func newPageEvidenceTab(t *testing.T, mgr *BrowserManager) context.Context {
	t.Helper()
	tab, err := mgr.Session(sessionKey(testKey, testOwner))
	require.NoError(t, err, "the original Chrome tab is still open")
	return tab
}

func newPageHistory(t *testing.T, tab context.Context) page.GetNavigationHistoryResult {
	t.Helper()
	probe, cancel := context.WithTimeout(tab, newPageFixtureWait)
	defer cancel()
	history, err := chromedp.Run(probe, chromedp.NavigationEntries())
	require.NoError(t, err, "Chrome returned the tab's navigation history")
	return history
}

// FR-050 excludes Chrome's own error document, even after a successful POST.
func TestNewPage_ConnectionRefusedErrorPageIsNotNamed(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	refused := "http://" + listener.Addr().String() + "/refused"
	require.NoError(t, listener.Close(), "the redirect target must refuse connections")
	base, events := newPageFormSite(t, `value="tea"`, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, refused, http.StatusSeeOther)
	})
	newPageOpen(t, reg, ctx, base+"/form")
	res := newPageClick(reg, ctx, "#send")
	got := newPageClickJSON(t, res)
	wantNewPageFormOnce(t, events)

	probe, cancel := context.WithTimeout(newPageEvidenceTab(t, mgr), newPageFixtureWait)
	defer cancel()
	var frame *page.FrameTree
	require.NoError(t, runTab(probe, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		frame, err = readFrameTree(ctx, s)
		return err
	})), "Chrome returned the committed document")
	require.NotNil(t, frame)
	require.NotNil(t, frame.Frame)
	require.Equal(t, refused, frame.Frame.UnreachableURL, "Chrome could not reach the POST redirect target")
	require.Equal(t, "chrome-error://chromewebdata/", frame.Frame.URL, "Chrome actually committed its error document")
	assert.NotContains(t, got, "new_page", "Chrome's error document must not be named as a new page")
	assert.NotContains(t, res.ForLLM, "chrome-error:", "Chrome's internal error address must not be exposed")
}
