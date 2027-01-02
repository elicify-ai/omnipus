package browser

// actionable_outside_review_e2e_test.go — issue #2554, the gaps that a code
// review found in the first repair. The rules come from the issue ("What should
// happen", "Done when") and docs/browser.md: an element whose middle stays outside
// the visible part is refused with that reason and the page receives nothing;
// what can be scrolled to is still clicked; a success means the click arrived.
//
// Helpers are those of actionable_outside_e2e_test.go. Where a page has to move
// at one exact moment, the page does it from its own functions, never after a
// delay. Each such test checks that the move happened.
//
// Gated by skipIfNoBrowser like the rest of the package's E2E suites.

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reviewFixtureHTML:
//   - frame-out: an embedded page left of the window. Its button "under" lies
//     inside the embedded page's own window, below another embedded page.
//   - nearlink, farlink: a link that wraps onto two lines with a gap between
//     them, on screen and below the visible part.
//   - stays: a visible button that moveAfterCheck takes out of the window.
//   - parked, drop: a button left of the window and a visible drag target.
//   - side-login: a button in a bar slid out of the window; top-login is the
//     visible match of the same class.
const reviewFixtureHTML = `<!doctype html><html><head><style>
  body { margin: 0; height: 2600px; }
  .at { position: absolute; box-sizing: border-box; width: 180px; height: 40px; margin: 0; }
  .wrap { position: absolute; left: 20px; width: 300px; margin: 0; font: 16px/48px monospace; }
  #side { position: fixed; top: 0; left: 0; width: 240px; height: 100%; transform: translateX(-100%); }
</style></head><body>
  <aside id="side"><button class="at login" id="side-login" style="left:20px;top:600px">Log in</button></aside>
  <button class="at login" id="top-login" style="left:520px;top:20px">Sign in at the top</button>
  <iframe id="frame-out" src="/covered" style="position:absolute;left:-500px;top:100px;width:300px;height:120px"></iframe>
  <p class="wrap" style="top:250px">xxxxxxxxxxxxxxxxxxxx <a id="nearlink" href="#">alpha bravocharlie</a></p>
  <button class="at" id="stays" style="left:300px;top:420px">Moves after the check</button>
  <button class="at" id="parked" style="left:-232px;top:480px">Parked</button>
  <div class="at" id="drop" style="left:300px;top:500px;background:#ddd">drop here</div>
  <p class="wrap" style="top:1500px">xxxxxxxxxxxxxxxxxxxx <a id="farlink" href="#">alpha bravocharlie</a></p>
  <script>
    window.got = {};
    window.moved = false;
    ['mouseover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(function(type) {
      window.addEventListener(type, function(e) {
        var id = (e.target && e.target.id) || 'page';
        window.got[type] = (window.got[type] || 0) + 1;
        window.got[type + ':' + id] = (window.got[type + ':' + id] || 0) + 1;
        if (type === 'click' && e.target.localName === 'a') { e.preventDefault(); }
      }, true);
    });

    // The check of an element ends with a reading inside an animation frame.
    // From now on, the first such frame takes the element out of the window
    // right after that reading.
    window.moveAfterCheck = function(id) {
      var raf = window.requestAnimationFrame.bind(window);
      window.requestAnimationFrame = function(callback) {
        return raf(function(time) {
          callback(time);
          if (!window.moved) {
            window.moved = true;
            document.getElementById(id).style.left = '-232px';
          }
        });
      };
      return true;
    };

    // While the refused element is being waited for, each animation frame is
    // asked for after a reading of it outside a frame. The first frame that is
    // asked for without one is the look at the other matches after the refusal:
    // the bar slides in at that moment.
    window.slideInAfterRefusal = function() {
      var el = document.getElementById('side-login');
      var raf = window.requestAnimationFrame.bind(window);
      var read = el.getBoundingClientRect.bind(el);
      var inFrame = false, looked = false;
      el.getBoundingClientRect = function() {
        if (!inFrame) { looked = true; }
        return read();
      };
      window.requestAnimationFrame = function(callback) {
        if (!looked && !window.moved) {
          window.moved = true;
          document.getElementById('side').style.transform = 'none';
        }
        looked = false;
        return raf(function(time) {
          inFrame = true;
          try { callback(time); } finally { inFrame = false; }
        });
      };
      return true;
    };
  </script>
</body></html>`

// reviewCoveredHTML is the embedded page: a button below a page of its own.
const reviewCoveredHTML = `<!doctype html><html><body style="margin:0">
  <button id="under" style="position:absolute;left:0;top:0;width:180px;height:40px">Under</button>
  <iframe src="/cover" style="position:absolute;left:0;top:0;width:200px;height:60px;border:0"></iframe>
  <script>
    ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(function(type) {
      window.addEventListener(type, function() { parent.got[type] = (parent.got[type] || 0) + 1; }, true);
    });
  </script>
</body></html>`

const reviewCoverHTML = `<!doctype html><html><body style="margin:0;width:200px;height:60px">
  <script>
    ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(function(type) {
      window.addEventListener(type, function() { parent.parent.got[type] = (parent.parent.got[type] || 0) + 1; }, true);
    });
  </script>
</body></html>`

func newReviewPage(t *testing.T) outsidePage {
	t.Helper()
	pages := map[string]string{"/covered": reviewCoveredHTML, "/cover": reviewCoverHTML}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		body, ok := pages[r.URL.Path]
		if !ok {
			body = reviewFixtureHTML
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	return outsidePage{url: srv.URL, registry: registry, mgr: mgr}
}

// Finding 1: the check inside the embedded page can't tell what lies at the
// middle of the button, and the embedded page is outside the window.
func TestOutsideReview_CoveredButtonInAFrameOutsideIsRefused(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)
	tab := page.load(t)

	var setUp bool
	require.NoError(t, runTab(tab, evaluateScript(`(function() {
		var frame = document.getElementById('frame-out'), doc = frame.contentDocument;
		return frame.getBoundingClientRect().right < 0 && doc.elementFromPoint(90, 20).localName === 'iframe';
	})()`, &setUp)))
	require.True(t, setUp, "the frame must be outside the window and a nested frame must lie over the button")

	res := page.call(t, "browser_click", map[string]any{"selector": "#under"})

	assertRefusedAsOutside(t, res)
	assertNoPress(t, tab)
}

// wrapsWithGap reports whether the link has two lines and the middle of the box
// around both lies on neither.
func wrapsWithGap(id string) string {
	return `(function() {
		var a = document.getElementById('` + id + `'), lines = a.getClientRects(), box = a.getBoundingClientRect();
		var x = box.x + box.width / 2, y = box.y + box.height / 2;
		return lines.length === 2 && Array.prototype.every.call(lines, function(l) {
			return x < l.left || x > l.right || y < l.top || y > l.bottom;
		});
	})()`
}

// Finding 2: a link below the visible part that wraps onto two lines is scrolled
// to and clicked. It works without the repair, so this guards against a step back.
func TestOutsideReview_WrappedLinkFurtherDownIsClicked(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)
	tab := page.load(t)

	var setUp bool
	require.NoError(t, runTab(tab, evaluateScript(wrapsWithGap("farlink"), &setUp)))
	require.True(t, setUp, "the link must wrap, with the middle of its box between the two lines")
	var below bool
	require.NoError(t, runTab(tab, evaluateScript(
		`document.getElementById('farlink').getBoundingClientRect().top > window.innerHeight`, &below)))
	require.True(t, below, "the link must start below the visible part")

	res := page.call(t, "browser_click", map[string]any{"selector": "#farlink"})

	require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
	got := received(t, tab)
	assert.Equal(t, 1, got["click:farlink"], "the link must receive the click; counted %v", got)
}

// The same link already on screen: the click lands on a line of the link.
func TestOutsideReview_WrappedLinkOnScreenIsClicked(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)
	tab := page.load(t)

	var setUp bool
	require.NoError(t, runTab(tab, evaluateScript(wrapsWithGap("nearlink"), &setUp)))
	require.True(t, setUp, "the link must wrap, with the middle of its box between the two lines")

	res := page.call(t, "browser_click", map[string]any{"selector": "#nearlink"})

	require.False(t, res.IsError, "the click must succeed; got: %s", res.ForLLM)
	got := received(t, tab)
	assert.Equal(t, 1, got["click:nearlink"], "the link must receive the click; counted %v", got)
}

// Finding 3: the element leaves the window right after it was checked. A success
// must mean that it got the input.
func TestOutsideReview_LeavesAfterTheCheck(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)

	for _, tc := range []struct{ tool, event string }{
		{"browser_click", "click"},
		{"browser_hover", "mouseover"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			tab := page.load(t)
			var armed bool
			require.NoError(t, runTab(tab, evaluateScript(`window.moveAfterCheck('stays')`, &armed)))

			res := page.call(t, tc.tool, map[string]any{"selector": "#stays"})

			var moved bool
			require.NoError(t, runTab(tab, evaluateScript(`window.moved`, &moved)))
			require.True(t, moved, "the element must have been moved during the call")
			got := received(t, tab)
			if !res.IsError {
				assert.Positive(t, got[tc.event+":stays"],
					"success was reported (%s) but the element got no %s; counted %v", res.ForLLM, tc.event, got)
				return
			}
			assertRefusedAsOutside(t, res)
			assertNoPress(t, tab)
		})
	}
}

// measuredFromElement matches a text that says that x and y count from the
// element, in any of the usual ways.
var measuredFromElement = regexp.MustCompile(`(?i)(measured|counted|counts?|relative|taken)\s+(from|to)\b[^.]*element|` +
	`(from|of|in|on|inside|within) (the |that |this )?element\b|element's (top|left|corner)|` +
	`top[- ]left (corner )?of`)

// Finding 5: x and y with an element count from the element, so the refusal must
// not present them as a point of the page.
func TestOutsideReview_PointOfAParkedElement(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)

	for _, tc := range []struct {
		name string
		more map[string]any
	}{
		{"drag", map[string]any{"drag_to": map[string]any{"selector": "#drop"}}},
		{"click", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			args := map[string]any{"selector": "#parked", "x": float64(5), "y": float64(5)}
			for k, v := range tc.more {
				args[k] = v
			}

			res := page.call(t, "browser_click", args)

			assertRefusedAsOutside(t, res)
			assert.Regexp(t, measuredFromElement, res.ForLLM,
				"the answer must say that the point is measured from the element")
			assertNoPress(t, tab)
		})
	}
}

// Finding 6: the refused element slides in just after the refusal. It is not one
// of the "other" matches.
func TestOutsideReview_RefusedElementIsNotAnOtherMatch(t *testing.T) {
	skipIfNoBrowser(t)
	page := newReviewPage(t)
	tab := page.load(t)
	var armed bool
	require.NoError(t, runTab(tab, evaluateScript(`window.slideInAfterRefusal()`, &armed)))

	res := page.call(t, "browser_click", map[string]any{"selector": ".login", "index": 0})

	var moved bool
	require.NoError(t, runTab(tab, evaluateScript(`window.moved`, &moved)))
	require.True(t, moved, "the bar must have slid in during the call")
	assertRefusedAsOutside(t, res)
	assert.Regexp(t, `(?i)Sign in at the top|top-login`, res.ForLLM, "the other visible match must be named")
	assert.NotContains(t, res.ForLLM, "Log in", "the refused element must not be listed among the other matches")
	assertNoPress(t, tab)
}
