package browser

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// goneTest is a page with an embedded page of another website, which has the
// sign "#sign" and the title Bank. It stops answering when the test says so.
type goneTest struct {
	registry *tools.ToolRegistry
	host     string // of the embedded page
}

func newGoneTest(t *testing.T) *goneTest {
	t.Helper()
	g := &goneTest{}
	g.registry, _ = parityRegistry(t)
	pages := a16PageServer(t)
	inner := strings.Replace(pages.serveAt(t, "/bank", `<!doctype html><title>Bank</title><p id="sign">Please wait</p><script>
onmessage = (e) => {
  const {after, busy, thenGone} = e.data;
  setTimeout(() => {
    parent.postMessage('busy', '*');
    setTimeout(() => {
      for (const end = Date.now() + busy; Date.now() < end;) {}
      if (thenGone) { setTimeout(() => document.getElementById('sign').remove(), thenGone); }
    }, 0);
  }, after);
};</script>`), "127.0.0.1", "localhost", 1)
	g.host = strings.TrimSuffix(strings.TrimPrefix(inner, "http://"), "/bank")
	parityNavigate(t, g.registry, pages.serveAt(t, "/around", fmt.Sprintf(`<!doctype html><title>Shop</title><script>
onmessage = () => { document.title = 'busy'; };</script><iframe src="%s"></iframe>`, inner)))
	res := parityExec(t, g.registry, "browser_wait", map[string]any{"selector": "#sign", "frame": "Bank"})
	require.False(t, res.IsError, "the embedded page is there and answers; got: %s", res.ForLLM)
	return g
}

func (g *goneTest) eval(t *testing.T, js string) string {
	t.Helper()
	res := parityExec(t, g.registry, "browser_evaluate", map[string]any{"js": js})
	require.False(t, res.IsError, res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	return text
}

// busy makes the embedded page stop answering at once, for so many ms.
func (g *goneTest) busy(t *testing.T, ms, thenGone int) {
	t.Helper()
	g.eval(t, fmt.Sprintf("frames[0].postMessage({after: 0, busy: %d, thenGone: %d}, '*'); 'x'", ms, thenGone))
	require.Eventually(t, func() bool { return g.eval(t, "document.title") == "busy" }, 5*time.Second, 20*time.Millisecond)
}

func (g *goneTest) wait(t *testing.T, args map[string]any) (*tools.ToolResult, time.Duration) {
	t.Helper()
	args["state"] = "gone"
	start := time.Now()
	res := parityExec(t, g.registry, "browser_wait", args)
	return res, time.Since(start)
}

// S-008.5: an element that was not seen can be in the page that gave no answer.
func TestParity_S008_5_WaitGone_EmbeddedPageDoesNotAnswer(t *testing.T) {
	g := newGoneTest(t)
	g.busy(t, 15000, 0)
	res, took := g.wait(t, map[string]any{"selector": "#sign", "timeout_ms": 2000})
	require.True(t, res.IsError, "nobody knows whether it is gone; got: %s", res.ForLLM)
	require.Equal(t, `browser_wait: "#sign" was not seen, but the embedded page without a title (`+g.host+
		") could not be looked into, so it is not known whether it is gone.", res.ForLLM)
	require.GreaterOrEqual(t, took, 2*time.Second, "the wait goes on until the time is over")
}

func TestWaitGone_EmbeddedPageAnswersAgain(t *testing.T) {
	g := newGoneTest(t)
	g.busy(t, 5000, 1500)
	res, took := g.wait(t, map[string]any{"selector": "#sign", "timeout_ms": 20000})
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, map[string]any{"gone": true, "was_there": true}, decodeJSON(t, res.ForLLM))
	require.GreaterOrEqual(t, took, 5*time.Second, "the sign was there until then")
}

// A page that gives no answer doesn't tell its title either: that no page is
// called Bank any more doesn't mean that the page has gone.
func TestWaitGone_TheNamedPageStopsAnswering(t *testing.T) {
	g := newGoneTest(t)
	g.eval(t, "frames[0].postMessage({after: 1000, busy: 15000}, '*'); 'x'")
	res, _ := g.wait(t, map[string]any{"selector": "#sign", "frame": "Bank", "timeout_ms": 4000})
	require.True(t, res.IsError, "the page is still there; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "could not be looked into, so it is not known whether it is gone.")
}

func TestWaitGone_TheEmbeddedPageGoesAway(t *testing.T) {
	for _, frame := range []string{"", "Bank"} {
		t.Run("frame "+frame, func(t *testing.T) {
			g := newGoneTest(t)
			g.eval(t, "setTimeout(() => document.querySelector('iframe').remove(), 1000); 'x'")
			args := map[string]any{"selector": "#sign", "timeout_ms": 10000}
			if frame != "" {
				args["frame"] = frame
			}
			res, _ := g.wait(t, args)
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, map[string]any{"gone": true, "was_there": true}, decodeJSON(t, res.ForLLM))
		})
	}
}
