package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewPage_ClickKeepsReceiptWhenEncodedTextIsLeftOut(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	token := strings.Repeat("TGV0dGVy", 512)
	path := "/receipt?token=" + token
	// This button stays on the form. Its name looks encoded but fits the selector limit.
	buttonID := strings.Repeat("TGV0dGVy", 224)
	button := fmt.Sprintf(`<button type="button" id="%s" onclick="this.textContent = 'Checked'">Check</button>`, buttonID)
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form":    newPageHTML(newPageFormTitle, button+fmt.Sprintf(newPageForm, path, `value="tea"`)),
		"/receipt": newPageHTML(newPageThanks, "Your order was received."),
	})
	newPageOpen(t, reg, ctx, base+"/form")

	plain := newPageClick(reg, ctx, "#"+buttonID)
	require.False(t, plain.IsError, "the Check button was clicked: %s", plain.ForLLM)
	tab := newPageEvidenceTab(t, mgr)
	require.Equal(t, base+"/form Checked", newPageR3DOM(t, tab, `location.href + ' ' + document.querySelector('button[type=button]').textContent`),
		"Chrome saw the button change on the original page")
	require.Equal(t, []string{"GET /form"}, events(), "checking did not send the form")
	require.Regexp(t, `(?i)^[^\n]*omitted[^\n]*$`, plain.ForLLM, "without a new page the agent sees only a note that text was left out")
	require.NotContains(t, plain.ForLLM, "new_page")
	require.NotContains(t, plain.ForLLM, buttonID)

	click := newPageClick(reg, ctx, "#send")
	wantNewPageFormOnce(t, events)
	wantReceiptInHistory(t, tab, base+path, newPageThanks)
	require.False(t, click.IsError, "the order was sent: %s", click.ForLLM)
	record, note, ok := strings.Cut(click.ForLLM, "\n")
	require.True(t, ok, "the receipt is on its own line above the note: %s", click.ForLLM)
	body, ok := strings.CutPrefix(record, "new_page: ")
	require.True(t, ok, "the result starts with the receipt: %s", click.ForLLM)
	require.Equal(t, plain.ForLLM, note, "the same omission note follows the receipt")
	var page map[string]string
	require.NoError(t, json.Unmarshal([]byte(body), &page), "the receipt is complete JSON")
	require.Len(t, page, 2, "the receipt has an address and a title")
	require.Equal(t, newPageThanks, page["title"])
	prefix, shortened := strings.CutSuffix(page["url"], "...")
	require.True(t, shortened, "the long token address ends in three dots")
	require.True(t, strings.HasPrefix(prefix, base+"/receipt?token="), "the shortened address still identifies the receipt")
	require.True(t, strings.HasPrefix(base+path, prefix), "the shortened address preserves the original prefix")
	require.LessOrEqual(t, len(page["url"]), 1_000, "the written address fits the spec's limit")
}

func TestNewPage_ClickNamesReceiptFromHistoryWhenAlertOpens(t *testing.T) {
	const title = "Receipt for Ada"
	const message = "Order received"
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageFormSite(t, `value="tea"`, newPageHTML(title,
		`<script>alert("Order received")</script>`))
	newPageOpen(t, reg, ctx, base+"/form")
	tab := newPageEvidenceTab(t, mgr)

	checked := false
	newPageR1AfterSend(t, mgr, func() {
		require.Eventually(t, func() bool {
			return mgr.PendingDialogOnTab(sessionKey(testKey, testOwner), tab) != nil
		}, newPageFixtureWait, 10*time.Millisecond, "the receipt's alert is already open")
		wantReceiptInHistory(t, tab, base+"/receipt", title)
		checked = true
	})
	res := newPageClick(reg, ctx, "#send")
	require.True(t, checked, "the alert and the receipt in history were seen before the result was returned")
	wantNewPageFormOnce(t, events)
	got := newPageClickJSON(t, res)
	require.Contains(t, got["dialog"], `alert dialog saying "`+message+`"`, "the result tells the agent what is blocking the receipt")
	require.NotContains(t, got, "page_change", "the tab's history names the receipt")
	wantNewPage(t, got, base+"/receipt", title)
}

func TestNewPage_ClickNamesReceiptFromHistoryWhenPageDoesNotAnswer(t *testing.T) {
	const title = "Receipt for Ada"
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	asked, release := make(chan struct{}, 1), make(chan struct{})
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form":    newPageHTML(newPageFormTitle, fmt.Sprintf(newPageForm, "/receipt", `value="tea"`)),
		"/receipt": newPageHTML(title, newPageDialogScript+`<script>waitForPageWork('/wait')</script>`),
		"/wait": func(w http.ResponseWriter, r *http.Request) {
			select {
			case asked <- struct{}{}:
			default:
			}
			select {
			case <-release:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		},
	})
	defer close(release)
	newPageOpen(t, reg, ctx, base+"/form")
	tab := newPageEvidenceTab(t, mgr)

	checked := false
	newPageR1AfterSend(t, mgr, func() {
		newPageR3Receive(t, asked, "the receipt is waiting for an unanswered request")
		wantReceiptInHistory(t, tab, base+"/receipt", title)
		probe, cancel := context.WithTimeout(tab, 250*time.Millisecond)
		defer cancel()
		var liveTitle string
		require.ErrorIs(t, runTab(probe, evaluateScript("document.title", &liveTitle)), context.DeadlineExceeded,
			"the receipt in history cannot answer a separate live question")
		checked = true
	})
	res := newPageClick(reg, ctx, "#send")
	require.True(t, checked, "the live page was blocked before the result was returned")
	require.Equal(t, []string{"GET /form", "POST /receipt order=tea", "GET /wait"}, events(), "the order was sent once and its receipt is still waiting")
	got := newPageClickJSON(t, res)
	require.NotContains(t, got, "dialog", "there was no dialog")
	require.NotContains(t, got, "page_change", "the tab's history names the receipt")
	wantNewPage(t, got, base+"/receipt", title)
}

func wantReceiptInHistory(t *testing.T, tab context.Context, address, title string) {
	t.Helper()
	history := newPageHistory(t, tab)
	require.GreaterOrEqual(t, int(history.CurrentIndex), 0, "Chrome has a current history entry")
	require.Less(t, int(history.CurrentIndex), len(history.Entries), "the current entry is in the tab's history")
	entry := history.Entries[history.CurrentIndex]
	require.Equal(t, address, entry.URL, "the tab's history holds the full receipt address")
	require.Equal(t, title, entry.Title, "the tab's history already knows the receipt's title")
}
