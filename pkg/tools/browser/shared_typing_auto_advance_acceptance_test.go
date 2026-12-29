package browser

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 4 row 2: page-driven focus movement is not a person's click. Slow
// typing follows the page from its first field to the next one.
func TestSharedSlowTypingContinuesWhenThePageMovesFocus(t *testing.T) {
	w := newSharedTypingPage(t)
	address := a16PageServer(t).serveAt(t, "/auto-advance", `<!doctype html>
		<input id="first" maxlength="1" oninput="document.querySelector('#next').focus()">
		<input id="next" maxlength="2" oninput="if (this.value.length === 2) document.querySelector('#last').focus()">
		<input id="last" maxlength="3">
		<input id="unrelated">`)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{"url": address}))
	out := w.exec(t, w.regAgent, parityTurnAgent, "browser_type", map[string]any{
		"selector": "#first", "text": "012345", "slowly": true,
	})
	tab := w.personTabCtx(t)
	var focused string
	require.NoError(t, runTab(tab, evaluateScript("document.activeElement.id", &focused)))
	first, err := chromedp.Run(tab, chromedp.Value("#first"))
	require.NoError(t, err)
	require.Equal(t, "0", first, "the tool typed the first character into the field it was asked to focus")
	second, err := chromedp.Run(tab, chromedp.Value("#next"))
	require.NoError(t, err)
	last, err := chromedp.Run(tab, chromedp.Value("#last"))
	require.NoError(t, err)
	unrelated, err := chromedp.Run(tab, chromedp.Value("#unrelated"))
	require.NoError(t, err)
	assert.Equal(t, "12", second, "the second field receives the next two characters in order")
	assert.Equal(t, "345", last, "the third field receives the remaining characters in order")
	assert.Equal(t, "last", focused, "the page advanced through both focus boundaries")
	assert.Empty(t, unrelated, "work remains in the form's selected fields")
	require.NotNil(t, out)
	assert.False(t, out.IsError, "the page advancing focus does not interrupt typing: %s", out.ForLLM)
	assert.NotContains(t, out.ForLLM, "person_acted", "no person acted")
}
