package browser

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 2c: A sends a form; its receipt opens a confirmation. B's real
// answer moves the same tab before A looks. Unlike a second click, the
// answer runs without taking the browser write lease.
func TestNewPage_R2_OtherTurnDialogAnswerIsNotTheFirstCallsPage(t *testing.T) {
	reg, mgr := parityRegistry(t)
	a := testsBaseAgentCtx(t.Name() + "/send")
	b := testsBaseAgentCtx(t.Name() + "/answer")
	require.NotEqual(t, tools.ToolTurnID(a), tools.ToolTurnID(b), "the two calls belong to different turns")
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, `<form action="/receipt" method="post">
<input name="order" value="tea"><button id="send">Send</button></form>`),
		"/receipt": newPageHTML("Receipt needs confirmation", `<p>We got the order</p>
<form id="confirm-order" action="/details" method="post"><input type="hidden" name="order" value="tea"></form>
<script>
  if (confirm('Really send?')) document.querySelector('#confirm-order').submit();
</script>`),
		"/details": newPageHTML("Confirmed order", `<p id="confirmed">Confirmed by the second turn</p>`),
	})
	newPageOpen(t, reg, a, base+"/form")
	tab := newPageEvidenceTab(t, mgr)
	var answered *tools.ToolResult
	newPageR1AfterSend(t, mgr, func() {
		wantNewPageFormOnce(t, events)
		require.Eventually(t, func() bool {
			return mgr.PendingDialogOnTab(sessionKey(testKey, testOwner), tab) != nil
		}, newPageFixtureWait, 10*time.Millisecond, "the receipt opened a real dialog in the sending tab")
		turn, stop := context.WithTimeout(b, newPageFixtureWait)
		defer stop()
		answered = answerNewPageDialog(reg, turn, true)
		requireNewPageDialogAnswer(t, answered, true, base+"/receipt")
		view, cancel := context.WithTimeout(tab, newPageFixtureWait)
		defer cancel()
		require.NoError(t, runTab(view, tabStep(chromedp.WaitVisible(chromedp.CSS("#confirmed")))),
			"the answer's destination is visible in A's tab before A can look")
	})
	first := newPageClick(reg, a, "#send")
	require.NotNil(t, answered, "turn B actually answered during the checkpoint")
	require.Equal(t, []string{"GET /form", "POST /receipt order=tea", "POST /details order=tea"}, events(),
		"A sent one form, then B's answer sent the distinct confirmation form")
	wantNewPageText(t, reg, b, "#confirmed", "Confirmed by the second turn")
	got := newPageClickJSON(t, first)
	newPageR1CheckUnreadableNote(t, got) // M-152, not a page owned by B.
	require.NotContains(t, first.ForLLM, base+"/details", "A must not name the destination reached by B")
}

// Round 2d: Chrome accepts the input once. Reading this field's value then
// throws a site error that resembles a deadline; the rest of the page works.
func TestNewPage_R2_FormReportsUnreadableValueAfterOneInput(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	const sent = "Tea for Ada"
	base, _ := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML("One field", `<form><input id="recipient" name="recipient"></form>
<script>
  const field = document.querySelector('#recipient');
  const nativeValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').get;
  const deliveries = [];
  const readFailure = 'application reader: context deadline exceeded';
  let failedRead = '';
  Object.defineProperty(field, 'value', {get() {
    if (deliveries.length) {
      failedRead = readFailure;
      throw new Error(readFailure);
    }
    return nativeValue.call(this);
  }});
  field.addEventListener('input', () => deliveries.push(nativeValue.call(field)));
</script>`),
	})
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_type", map[string]any{
		"fields": []any{map[string]any{"selector": "#recipient", "text": sent}},
	})
	witness := reg.Execute(ctx, "browser_evaluate", map[string]any{
		"js": `[deliveries.length, deliveries.join(','), nativeValue.call(field), failedRead].join('|')`,
	})
	require.False(t, witness.IsError, witness.ForLLM)
	require.Equal(t, "1|"+sent+"|"+sent+"|application reader: context deadline exceeded",
		decodeFirstJSON(t, witness.ForLLM)["result"], "the text arrived once, stayed in the native field, and the site getter threw on the readback")
	require.False(t, res.IsError, "successful input is not undone by an unreadable value: %s", res.ForLLM)
	got := decodeFirstJSON(t, res.ForLLM)
	fields, ok := got["fields"].([]any)
	require.True(t, ok, "the result lists the fields")
	require.Len(t, fields, 1)
	field, ok := fields[0].(map[string]any)
	require.True(t, ok, "the field has a structured result")
	require.Equal(t, `"#recipient"`, field["field"])
	require.Equal(t, "filled", field["state"], "the field received the text")
	require.NotContains(t, field, "shows", "the result must not invent a value it did not read")
	require.Regexp(t, `\b(?:could not|couldn't|cannot|can't|unable to|failed to|not able to)\s+(?:be\s+)?(?:read|check|verify|see|checked|verified|seen)\b|\b(?:unreadable|not (?:read|checked|verified|seen))\b`,
		strings.ToLower(res.ForLLM), "the result says the value in the only field could not be read or verified")
}
