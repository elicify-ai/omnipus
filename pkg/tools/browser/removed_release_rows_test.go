package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

// Rows of older tests that their replacements leave out.

// A page that answers the search and then nothing more: the check before the
// action has seen nothing of the element, so it names the tab.
func TestWaitElementActionable_PageGoesSilentAfterTheSearch(t *testing.T) {
	SetActionabilityGate(ActionabilityGateFull)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	el := &foundElement{ctx: ctx, id: "1", page: &pageFrame{}, loc: Locator{Selector: "#go"}}
	before := gateFailureTotal(CondVisible)
	_, err := waitElementActionable(el, "browser_click")
	var silent *TabNotAnsweringError
	require.ErrorAs(t, err, &silent)
	require.Equal(t, "browser_click", silent.Tool)
	require.Equal(t, "#go", silent.Display)
	require.Contains(t, err.Error(), "browser_handle_dialog")
	require.NotContains(t, err.Error(), "not actionable")
	require.Equal(t, before, gateFailureTotal(CondVisible), "no condition of the element was seen to fail")
}

// Whatever ends the search for a text, the answer names the text.
func TestTextMiss_ClosedTabOrFailedSearch_NamesTheText(t *testing.T) {
	mgr, err := NewBrowserManager(BrowserConfig{}, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	loc := Locator{Text: "Book a call"}
	act := func(*foundElement) error { return nil }

	t.Run("the tab closes", func(t *testing.T) {
		tab, closeTab := context.WithCancel(context.Background())
		closeTab()
		c, stop := startTabCall(mgr, context.Background(), tab, time.Second)
		defer stop()
		err := onElement(c, "browser_click", loc, lookToAct, true, act)
		require.ErrorIs(t, err, context.Canceled)
		require.Contains(t, c.actionError(testSessionID, "browser_click", loc, err), "Book a call")
	})
	t.Run("the time is over", func(t *testing.T) {
		c, stop := startTabCall(mgr, context.Background(), context.Background(), -time.Second)
		defer stop()
		_, done, err := findElements(c, "browser_click", loc, lookToAct, time.Second)
		done()
		require.ErrorIs(t, err, context.DeadlineExceeded, "the search passes the kind on")
		// An action turns it into the finding that the tab gave no answer.
		err = onElement(c, "browser_click", loc, lookToAct, true, act)
		var silent *TabNotAnsweringError
		require.ErrorAs(t, err, &silent)
		require.Contains(t, c.actionError(testSessionID, "browser_click", loc, err), "Book a call")
	})
	t.Run("the search itself fails", func(t *testing.T) {
		c, stop := startTabCall(mgr, context.Background(), context.Background(), 2*time.Second)
		defer stop()
		_, done, err := findElements(c, "browser_click", loc, lookToAct, time.Second)
		done()
		require.Error(t, err)
		require.Contains(t, err.Error(), "Book a call")
		require.Contains(t, err.Error(), "could not be looked for", "the cause is named, not a missing element")
		require.NotContains(t, err.Error(), "not found")
	})
}

// A text that isn't there is reported as that, also when the limit of the whole
// call is shorter than the wait for an element. Nothing asks the page again for a
// text, as it does for a selector, so the search has to end in time by itself.
func TestTextMiss_CallLimitBeforeTheWait_StaysNotFound(t *testing.T) {
	registry, mgr := elementPageLimitPage(t, 3*time.Second)
	for _, tool := range []string{"browser_get_text", "browser_click"} {
		res := mustGetTool(t, registry, tool).Execute(context.Background(), map[string]any{"text": "Book a call"})
		assert.True(t, res.IsError, "%s: %s", tool, res.ForLLM)
		assert.Contains(t, res.ForLLM, `element text "Book a call" not found`)
		assert.NotContains(t, res.ForLLM, "answer", "the page did answer")
	}
	rendererStillAnswers(t, mgr)
}

// The outline starts with the page itself, counts its lines, and counts its
// bytes after the replacer.
func TestSnapshot_Outline_PageLineAndCounts(t *testing.T) {
	prev := sensitiveReplacer.Load()
	t.Cleanup(func() { sensitiveReplacer.Store(prev) })
	SetSensitiveDataReplacer(strings.NewReplacer("sk-live-abc123", "[FILTERED]"))

	page := &pageFrame{}
	outline := &outliner{occurrence: map[string]int{}, trees: map[*pageFrame][]*accessibility.Node{page: {
		axNode("1", "RootWebArea", "Sign in", "", false, "2", "3"),
		axNode("2", "textbox", "API key", "sk-live-abc123", false),
		axNode("3", "button", "Continue", "", false),
	}}}
	outline.page(page, 0, -1)
	r, err := outlinePart("browser_snapshot", outline.lines, 0, 64_000)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(r.Text, `RootWebArea "Sign in" index=0`), "the page itself comes first: %s", r.Text)
	assert.Contains(t, r.Text, "\n"+snapshotIndent+`textbox "API key" value="[FILTERED]" index=0`)
	assert.Equal(t, 3, r.NodeCount)
	assert.Equal(t, len(r.Text), r.OutputBytes, "the size after masking")
	assert.NotContains(t, r.Text, "sk-live-abc123")
}

// Texts and scopes that look like code are only searched for.
func TestTextSel_TextsThatLookLikeCode_AreFoundAndClicked(t *testing.T) {
	skipIfNoBrowser(t)
	texts := []string{
		`"; alert(1); //`,
		`</script><script>alert(1)</script>`,
		`");alert(document.cookie);(""`,
		`say "hi" then leave`,
		"line one\nline two",
	}
	data, err := json.Marshal(texts)
	require.NoError(t, err)
	srv := onePageServer(t, `<!doctype html><html><body><div data-x="y"></div><script>
	  window.__ran = 0; window.alert = function () { window.__ran++; }; window.__clicked = [];
	  `+string(data)+`.forEach(function (text, i) {
	    var b = document.createElement('button');
	    b.textContent = text;
	    b.onclick = function () { window.__clicked.push(i); };
	    document.querySelector('div').append(b);
	  });
	</script></body></html>`)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, res.ForLLM)
	for _, text := range texts {
		res = mustGetTool(t, registry, "browser_click").Execute(context.Background(),
			map[string]any{"selector": `div[data-x="y"] button`, "text": text})
		assert.False(t, res.IsError, "%q: %s", text, res.ForLLM)
	}
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var state string
	require.NoError(t, runTab(tab, evaluateScript(`JSON.stringify([window.__clicked, window.__ran])`, &state)))
	require.Equal(t, `[[0,1,2,3,4],0]`, state, "each text once on its own button, and none of them ran")
}

// A page that replaces the element at every look is not a page without it.
func TestClick_PageKeepsReplacingTheElement_SaysSo(t *testing.T) {
	skipIfNoBrowser(t)
	srv := onePageServer(t, `<!doctype html><html><body><button>hello</button><script>
	  window.__hits = 0; window.__swaps = 0;
	  var real = Element.prototype.getBoundingClientRect;
	  Element.prototype.getBoundingClientRect = function () {
	    var r = real.call(this);
	    if (this.localName === 'button' && this.isConnected) {
	      var twin = document.createElement('button');
	      twin.textContent = 'hello';
	      twin.onclick = function () { window.__hits++; };
	      this.replaceWith(twin);
	      window.__swaps++;
	    }
	    return r;
	  };
	</script></body></html>`)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(context.Background(), map[string]any{"text": "hello"})
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var swaps, hits int
	require.NoError(t, runTab(tab, evaluateScript(`window.__swaps`, &swaps), evaluateScript(`window.__hits`, &hits)))
	t.Logf("%d replacements, %d clicks, answer: %s", swaps, hits, res.ForLLM)
	require.Positive(t, swaps, "test set-up: the page replaced nothing")
	require.True(t, res.IsError)
	require.Zero(t, hits)
	require.Contains(t, res.ForLLM, "kept replacing it")
	require.Contains(t, res.ForLLM, "Nothing was done")
	require.NotContains(t, res.ForLLM, "not found")
	require.NotContains(t, res.ForLLM, "stopped answering")
}
