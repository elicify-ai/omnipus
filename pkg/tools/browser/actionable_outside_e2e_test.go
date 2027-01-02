package browser

// actionable_outside_e2e_test.go — issue #2554: an action that needs a spot on
// the screen must refuse an element whose middle is still outside the visible part
// of the window after scrolling, say why, and send the page nothing. Typing and
// choosing in a list need no spot, so they arrive.
//
// The expected values come from the issue's "What should happen" and "Done
// when", and for typing and choosing from the Chief Architect's answer to it: only
// actions that need a spot on the screen are refused. What the page received is
// read from the page itself, never from the tool's answer.
//
// Gated by skipIfNoBrowser like the rest of the package's E2E suites.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The window size at which the issue saw the fault.
const (
	outsideViewWidth  = 722
	outsideViewHeight = 733
)

// outsideFixtureHTML places elements by their id:
//   - left, left-field, left-select: at x = -232 with width 180, as in the issue.
//   - above: above the top of the page. folded: in a side bar slid out of the
//     window. No scrolling reaches any of them.
//   - half-out: partly visible, its middle (x = -10) is not. half-in: partly
//     outside, its middle (x = 10) is visible.
//   - down-*: further down the page, reachable by scrolling.
//   - frame-out, frame-in: embedded pages of the same website (outsideInnerHTML),
//     one left of the window where no scrolling reaches it, one inside it.
//   - tall: three windows high, its top visible and its middle not.
//   - slides: left of the window until window.slideIn() moves it in.
const outsideFixtureHTML = `<!doctype html><html><head><style>
  body { margin: 0; height: 2600px; font-family: sans-serif; }
  .at { position: absolute; box-sizing: border-box; width: 180px; height: 40px; margin: 0; }
  #side { position: fixed; top: 0; left: 0; width: 240px; height: 100%; transform: translateX(-100%); }
  .box { background: #ddd; }
</style></head><body>
  <aside id="side">
    <button class="at login" id="side-login" style="left:20px;top:240px">Log in</button>
    <button class="at" id="folded" style="left:20px;top:300px">Folded</button>
  </aside>
  <button class="at login" id="top-login" style="left:520px;top:20px">Sign in at the top</button>
  <button class="at" id="left" style="left:-232px;top:100px">Moved left</button>
  <button class="at" id="above" style="left:20px;top:-200px">Moved up</button>
  <button class="at" id="half-out" style="left:-100px;top:160px">Half out</button>
  <button class="at" id="half-in" style="left:-80px;top:220px">Half in</button>
  <input class="at" id="left-field" style="left:-232px;top:340px">
  <select class="at" id="left-select" style="left:-232px;top:400px">
    <option value="one">One</option><option value="two">Two</option>
  </select>
  <div class="at box" id="near-src" style="left:300px;top:300px">near source</div>
  <div class="at box" id="near-dst" style="left:300px;top:360px">near target</div>
  <button class="at" id="down-btn" style="left:20px;top:2000px">Further down</button>
  <input class="at" id="down-field" style="left:20px;top:2100px">
  <select class="at" id="down-select" style="left:20px;top:2200px">
    <option value="one">One</option><option value="two">Two</option>
  </select>
  <div class="at box" id="down-src" style="left:20px;top:2300px">low source</div>
  <div class="at box" id="down-dst" style="left:20px;top:2360px">low target</div>
  <iframe id="frame-out" src="/inner?id=inner-out" style="position:absolute;left:-420px;top:480px;width:300px;height:80px"></iframe>
  <iframe id="frame-in" src="/inner?id=inner-in" style="position:absolute;left:20px;top:620px;width:300px;height:80px"></iframe>
  <button class="at" id="tall" style="left:500px;top:80px;height:2199px">Tall</button>
  <button class="at" id="slides" style="left:-232px;top:560px">Slides in</button>
  <script>
    // got["click"] counts all clicks, got["click:left"] those on #left.
    window.got = {};
    ['mouseover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'keydown', 'input', 'change']
      .forEach(function(type) {
        window.addEventListener(type, function(e) {
          var id = (e.target && e.target.id) || 'page';
          window.got[type] = (window.got[type] || 0) + 1;
          window.got[type + ':' + id] = (window.got[type + ':' + id] || 0) + 1;
        }, true);
      });
    window.slideIn = function() {
      setTimeout(function() { document.getElementById('slides').style.left = '250px'; }, 1000);
      return true;
    };
  </script>
</body></html>`

// outsideInnerHTML is the embedded page. It adds what it receives to the counts
// of the page around it. The two %s are the id and the text of its one button.
const outsideInnerHTML = `<!doctype html><html><body style="margin:0">
  <button id="%s" style="width:180px;height:40px">%s</button>
  <script>
    ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(function(type) {
      window.addEventListener(type, function(e) {
        var id = (e.target && e.target.id) || 'page';
        parent.got[type] = (parent.got[type] || 0) + 1;
        parent.got[type + ':' + id] = (parent.got[type + ':' + id] || 0) + 1;
      }, true);
    });
  </script>
</body></html>`

// saysOutside matches a refusal that gives the reason. The wording is not
// decided, so any of the usual ways to say it counts.
var saysOutside = regexp.MustCompile(`(?i)outside|off[- ]?screen|out of (the )?(view|window)|` +
	`not (in|inside|within) the (visible|view|window)|visible (part|area)`)

var pressEventNames = []string{"pointerdown", "mousedown", "pointerup", "mouseup", "click"}

type outsidePage struct {
	url      string
	registry *tools.ToolRegistry
	mgr      *BrowserManager
}

func newOutsidePage(t *testing.T) outsidePage {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/inner" {
			id := r.URL.Query().Get("id")
			_, _ = fmt.Fprintf(w, outsideInnerHTML, id, id)
			return
		}
		_, _ = w.Write([]byte(outsideFixtureHTML))
	}))
	t.Cleanup(srv.Close)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	return outsidePage{url: srv.URL, registry: registry, mgr: mgr}
}

// load opens a fresh copy of the page in a window of the issue's size and
// returns the tab.
func (p outsidePage) load(t *testing.T) context.Context {
	t.Helper()
	res := mustGetTool(t, p.registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": p.url})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	tab, err := p.mgr.Session(testSessionID)
	require.NoError(t, err)
	require.NoError(t, chromedp.Do(tab, chromedp.EmulateViewport(outsideViewWidth, outsideViewHeight)))
	var size []int
	require.NoError(t, runTab(tab, evaluateScript(`[window.innerWidth, window.innerHeight]`, &size)))
	require.Equal(t, []int{outsideViewWidth, outsideViewHeight}, size, "the window must have the issue's size")
	return tab
}

func (p outsidePage) call(t *testing.T, tool string, args map[string]any) *tools.ToolResult {
	t.Helper()
	return mustGetTool(t, p.registry, tool).Execute(context.Background(), args)
}

// received returns what the page has counted.
func received(t *testing.T, tab context.Context) map[string]int {
	t.Helper()
	got := map[string]int{}
	require.NoError(t, runTab(tab, evaluateScript(`window.got`, &got)))
	return got
}

func valueOf(t *testing.T, tab context.Context, id string) string {
	t.Helper()
	var v string
	require.NoError(t, runTab(tab, evaluateScript(`document.getElementById("`+id+`").value`, &v)))
	return v
}

func assertRefusedAsOutside(t *testing.T, res *tools.ToolResult) {
	t.Helper()
	assert.True(t, res.IsError, "the call must be refused; the agent was told: %s", res.ForLLM)
	assert.Regexp(t, saysOutside, res.ForLLM, "the answer must say that the element is outside the visible part")
}

func assertNoPress(t *testing.T, tab context.Context) {
	t.Helper()
	got := received(t, tab)
	for _, name := range pressEventNames {
		assert.Zero(t, got[name], "the page must receive no %s; it counted %v", name, got)
	}
}

// Done when, 1: moved out to the left, above, inside a folded side bar; and the
// rule itself, "if its middle still lies outside the visible part".
func TestOutsideView_ClickIsRefused(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	for _, tc := range []struct{ name, id string }{
		{"moved out to the left", "left"},
		{"above the page", "above"},
		{"in a folded side bar", "folded"},
		{"partly visible with its middle outside", "half-out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			res := page.call(t, "browser_click", map[string]any{"selector": "#" + tc.id})
			assertRefusedAsOutside(t, res)
			assertNoPress(t, tab)
		})
	}
}

// Done when, 2: scrolled to and clicked, as before. The second row is the other
// side of the middle rule.
func TestOutsideView_ReachableElementIsClicked(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	for _, tc := range []struct {
		name, id string
		scrolls  bool
	}{
		{"further down the page", "down-btn", true},
		{"partly outside with its middle visible", "half-in", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			res := page.call(t, "browser_click", map[string]any{"selector": "#" + tc.id})
			require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
			got := received(t, tab)
			assert.Equal(t, 1, got["click:"+tc.id], "exactly one click on the element; counted %v", got)
			if tc.scrolls {
				var y float64
				require.NoError(t, runTab(tab, evaluateScript(`window.scrollY`, &y)))
				assert.Positive(t, y, "the page must have been scrolled to the element")
			}
		})
	}
}

// Done when, 3: a second visible match is named in the answer. The first match
// of .login is in the folded side bar, the second is at the top right.
func TestOutsideView_RefusalNamesTheVisibleMatch(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)
	tab := page.load(t)

	res := page.call(t, "browser_click", map[string]any{"selector": ".login", "index": 0})

	assertRefusedAsOutside(t, res)
	assert.Regexp(t, `(?i)top-login|Sign in at the top|index\W{0,3}1\b`, res.ForLLM,
		"the answer must name the other match, which is visible")
	assertNoPress(t, tab)
}

// Done when, 4: hovering follows the same rule.
func TestOutsideView_Hover(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	t.Run("outside is refused", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_hover", map[string]any{"selector": "#left"})
		assertRefusedAsOutside(t, res)
		got := received(t, tab)
		assert.Zero(t, got["mouseover:left"], "the pointer must not reach the element; counted %v", got)
		assertNoPress(t, tab)
	})
	t.Run("further down is hovered", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_hover", map[string]any{"selector": "#down-btn"})
		require.False(t, res.IsError, "the hover must succeed; got: %s", res.ForLLM)
		got := received(t, tab)
		assert.Positive(t, got["mouseover:down-btn"], "the pointer must reach the element; counted %v", got)
	})
}

// Typing needs no spot on the screen: the text arrives in a field outside the
// window, without the 5 s wait for it to move in.
func TestOutsideView_Type(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	t.Run("outside arrives", func(t *testing.T) {
		tab := page.load(t)
		start := time.Now()
		res := page.call(t, "browser_type", map[string]any{"selector": "#left-field", "text": "abc"})
		took := time.Since(start)
		require.False(t, res.IsError, "typing must succeed; got: %s", res.ForLLM)
		assert.Less(t, took, 5*time.Second, "typing must not wait for the field to move in")
		assert.Equal(t, "abc", valueOf(t, tab, "left-field"))
		got := received(t, tab)
		assert.Positive(t, got["input:left-field"], "the page must see the input; counted %v", got)
	})
	t.Run("further down is typed into", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_type", map[string]any{"selector": "#down-field", "text": "abc"})
		require.False(t, res.IsError, "typing must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "abc", valueOf(t, tab, "down-field"))
		got := received(t, tab)
		assert.Positive(t, got["input:down-field"], "the page must see the input; counted %v", got)
	})
}

// Choosing in a list needs no spot on the screen: the choice arrives in a list
// outside the window, without the 5 s wait.
func TestOutsideView_SelectOption(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	t.Run("outside arrives", func(t *testing.T) {
		tab := page.load(t)
		start := time.Now()
		res := page.call(t, "browser_select_option", map[string]any{"selector": "#left-select", "label": "Two"})
		took := time.Since(start)
		require.False(t, res.IsError, "choosing must succeed; got: %s", res.ForLLM)
		assert.Less(t, took, 5*time.Second, "choosing must not wait for the list to move in")
		assert.Equal(t, "two", valueOf(t, tab, "left-select"))
		got := received(t, tab)
		assert.Positive(t, got["change:left-select"], "the page must see the change; counted %v", got)
	})
	t.Run("further down is chosen", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_select_option", map[string]any{"selector": "#down-select", "label": "Two"})
		require.False(t, res.IsError, "choosing must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "two", valueOf(t, tab, "down-select"))
		got := received(t, tab)
		assert.Positive(t, got["change:down-select"], "the page must see the change; counted %v", got)
	})
}

// Done when, 4: dragging follows the same rule, at either end.
func TestOutsideView_Drag(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)
	drag := func(t *testing.T, from, to string) *tools.ToolResult {
		t.Helper()
		return page.call(t, "browser_click", map[string]any{
			"selector": "#" + from, "drag_to": map[string]any{"selector": "#" + to},
		})
	}

	for _, tc := range []struct{ name, from, to string }{
		{"start outside is refused", "left", "near-dst"},
		{"target outside is refused", "near-src", "left"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			assertRefusedAsOutside(t, drag(t, tc.from, tc.to))
			assertNoPress(t, tab)
		})
	}
	t.Run("further down is dragged", func(t *testing.T) {
		tab := page.load(t)
		res := drag(t, "down-src", "down-dst")
		require.False(t, res.IsError, "the drag must succeed; got: %s", res.ForLLM)
		got := received(t, tab)
		assert.Equal(t, 1, got["mousedown:down-src"], "pressed on the start; counted %v", got)
		assert.Equal(t, 1, got["mouseup:down-dst"], "released on the target; counted %v", got)
	})
}

// An element inside an embedded page of the same website is tested like any
// other: "indeterminate" is for another website's page only. The second row shows
// that a click inside an embedded page is counted.
func TestOutsideView_EmbeddedPage(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)

	t.Run("embedded page outside the window", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_click", map[string]any{"selector": "#inner-out"})
		assertRefusedAsOutside(t, res)
		assertNoPress(t, tab)
	})
	t.Run("embedded page inside the window", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_click", map[string]any{"selector": "#inner-in"})
		require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
		got := received(t, tab)
		assert.Equal(t, 1, got["click:inner-in"], "exactly one click on the element; counted %v", got)
	})
}

// An element larger than the window has a part that can be scrolled to its
// middle, so it is clicked.
func TestOutsideView_LargerThanTheWindowIsClicked(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)
	tab := page.load(t)

	res := page.call(t, "browser_click", map[string]any{"selector": "#tall"})

	require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
	got := received(t, tab)
	assert.Equal(t, 1, got["click:tall"], "the click must land on the element; counted %v", got)
}

// A page that is still moving an element in gets it clicked, not refused. The
// element arrives one second after the call starts.
func TestOutsideView_SlidingInIsClicked(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)
	tab := page.load(t)
	var started bool
	require.NoError(t, runTab(tab, evaluateScript(`window.slideIn()`, &started)))

	res := page.call(t, "browser_click", map[string]any{"selector": "#slides"})

	require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
	got := received(t, tab)
	assert.Equal(t, 1, got["click:slides"], "the click must land on the element; counted %v", got)
}

// An element in a fixed bar outside the window never arrives. The refusal must
// not use up the page time limit (15 s here): docs/browser.md gives the page up
// to 5 seconds to move it in, and the rest is room for a busy machine.
func TestOutsideView_FixedBarIsRefusedInTime(t *testing.T) {
	skipIfNoBrowser(t)
	page := newOutsidePage(t)
	tab := page.load(t)

	start := time.Now()
	res := page.call(t, "browser_click", map[string]any{"selector": "#folded"})
	took := time.Since(start)

	assertRefusedAsOutside(t, res)
	assert.Less(t, took, 12*time.Second, "the refusal must come well before the page time limit")
	assertNoPress(t, tab)
}
