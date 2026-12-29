package browser

// click_honesty_test.go — three rules (A16 = FR-004 to FR-006,
// A17 = FR-006, A18 = FR-027). Expected values come from the rules, never
// from the code:
//
//   - A16: "Clicks, drags and keys report success only if the page itself saw
//     them. Otherwise M-72; they are never repeated. If the page goes away
//     because of the click, that is a success."
//   - A17: "`frame` or `index` without a locator is refused by
//     browser_press_key: 'frame and index need selector, text, or role with
//     name. Nothing was done.'"
//   - A18: "If the page doesn't answer the captcha look within 2 s after an
//     input that arrived, the call stays a success; person_check says it
//     isn't known whether a check is there."
//
// The A16/A17/A18 rows fix the cases; the page's own server is the
// counter that decides "the page saw it": one navigation or one click record,
// never two, never a success without one. M-72 is asserted NEGATIVELY by its
// stable core ("not known whether it arrived") — a wording change in the
// message must not silently re-admit false M-72 answers.
//
// These rows are RED on the present tree by design: the honesty behaviour,
// drag_to and A17's refusal do not exist yet. They are the failing tests the
// implementations answer.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// a16M72Core is M-72's stable core (spec line 555); every row that forbids
// M-72 asserts its absence with this string.
const a16M72Core = "not known whether it arrived"

// a16Pages runs the pages the A16/A17 rows drive. Every navigation and every
// click the pages record is counted server-side: the server is the oracle for
// "the page itself saw it" and for "never two records".
type a16Pages struct {
	mu     sync.Mutex
	mux    *http.ServeMux
	server *http.Server
	url    string
	visits map[string]int // path -> GET count
	clicks map[string]int // record id -> POST count
	keys   []string       // recorded keys of /keylog
}

func a16PageServer(t *testing.T) *a16Pages {
	t.Helper()
	p := &a16Pages{visits: map[string]int{}, clicks: map[string]int{}}
	mux := http.NewServeMux()
	p.mux = mux

	// count wraps a page handler: every GET is one visit of that path.
	count := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			p.visits[r.URL.Path]++
			p.mu.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			next(w, r)
		}
	}
	record := func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		p.mu.Lock()
		p.clicks[id]++
		p.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}

	mux.HandleFunc("/link", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><a id="gone" href="/gone">leave</a></body></html>`)
	}))
	mux.HandleFunc("/gone", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>gone</body></html>`)
	}))
	mux.HandleFunc("/submit", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><form method="GET" action="/submitted">`+
			`<input id="q" name="q"><input type="submit" id="send" value="Send"></form></body></html>`)
	}))
	mux.HandleFunc("/submitted", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>sent</body></html>`)
	}))
	mux.HandleFunc("/drop", count(func(w http.ResponseWriter, r *http.Request) {
		// The drop target navigates away on a real drop: the drop makes the
		// page go away, which A16 rules a success.
		fmt.Fprint(w, `<html><body><div id="card" draggable="true">card</div>`+
			`<div id="target" style="width:80px;height:80px;border:1px solid #333;">target</div>`+
			`<script>
var t = document.getElementById('target');
t.addEventListener('dragover', function (e) { e.preventDefault(); });
t.addEventListener('drop', function (e) { e.preventDefault(); location.href = '/dropped'; });
</script></body></html>`)
	}))
	mux.HandleFunc("/dropped", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>dropped</body></html>`)
	}))
	mux.HandleFunc("/form", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><form method="GET" action="/entered">`+
			`<input id="one" name="one"></form></body></html>`)
	}))
	mux.HandleFunc("/entered", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>entered</body></html>`)
	}))
	mux.HandleFunc("/swap", count(func(w http.ResponseWriter, r *http.Request) {
		// The button's node is REPLACED shortly after load: a click measured
		// before the swap presses against a node the page no longer has.
		fmt.Fprint(w, `<html><body><button id="btn">first</button>`+
			`<script>
document.getElementById('btn').addEventListener('click', function () {
  navigator.sendBeacon('/record?id=btn');
});
setTimeout(function () {
  var old = document.getElementById('btn');
  var neu = document.createElement('button');
  neu.id = 'btn'; neu.textContent = 'second';
  neu.addEventListener('click', function () { navigator.sendBeacon('/record?id=btn'); });
  old.replaceWith(neu);
}, 300);
</script></body></html>`)
	}))
	mux.HandleFunc("/option", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><select id="list"><option value=""></option>`+
			`<option value="two">Two</option></select>`+
			`<script>
document.getElementById('list').addEventListener('change', function (e) {
  navigator.sendBeacon('/record?id=opt-' + e.target.value);
});
</script></body></html>`)
	}))
	mux.HandleFunc("/right", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><div id="item" style="padding:12px;border:1px solid #333;">Item</div>`+
			`<script>
document.getElementById('item').addEventListener('contextmenu', function (e) {
  e.preventDefault(); navigator.sendBeacon('/record?id=right');
});
</script></body></html>`)
	}))
	mux.HandleFunc("/stealth", count(func(w http.ResponseWriter, r *http.Request) {
		// The page hides its events from every later listener: the window's
		// capture-phase listener stops immediate propagation, so no target
		// handler and no counter ever runs. The click was still sent.
		fmt.Fprint(w, `<html><body><div id="quiet" style="padding:12px;">quiet</div>`+
			`<script>
window.addEventListener('click', function (e) { e.stopImmediatePropagation(); }, true);
document.getElementById('quiet').addEventListener('click', function () {
  navigator.sendBeacon('/record?id=quiet');
});
</script></body></html>`)
	}))
	mux.HandleFunc("/disabled", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><button id="dead" disabled>dead</button>`+
			`<script>
document.getElementById('dead').addEventListener('click', function () {
  navigator.sendBeacon('/record?id=dead');
});
</script></body></html>`)
	}))
	mux.HandleFunc("/keylog", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><input id="in" type="text">`+
			`<script>
document.addEventListener('keydown', function (e) {
  navigator.sendBeacon('/key?id=' + encodeURIComponent(e.key));
});
</script></body></html>`)
	}))
	mux.HandleFunc("/record", record)
	mux.HandleFunc("/key", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.keys = append(p.keys, r.URL.Query().Get("id"))
		p.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})

	p.server = &http.Server{Handler: mux, Addr: "127.0.0.1:0"}
	ln, err := net.Listen("tcp", p.server.Addr)
	require.NoError(t, err)
	p.url = "http://" + ln.Addr().String()
	go func() { _ = p.server.Serve(ln) }()
	t.Cleanup(func() { _ = p.server.Close() })
	return p
}

// a16ArrivedOnce waits up to 2 s for the server to record exactly one visit
// and then re-checks after a pause: a submit can land up to ~19 ms after the
// click's answer, so the first read
// races the request, and a late duplicate must turn the row red.
func a16ArrivedOnce(t *testing.T, pages *a16Pages, path string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return pages.visitCount(path) == 1
	}, 2*time.Second, 20*time.Millisecond, "exactly one visit of %s arrives within 2 s", path)
	time.Sleep(150 * time.Millisecond) // a late duplicate would land here
	require.Equal(t, 1, pages.visitCount(path), "the visit of %s is never repeated", path)
}

func (p *a16Pages) visitCount(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.visits[path]
}

// serveAt serves one more page on the SAME server that keeps the counters, so
// the page's own beacons (they go to the page's origin) reach the counter a
// row reads. A page served anywhere else can never be counted.
func (p *a16Pages) serveAt(t *testing.T, path, html string) string {
	t.Helper()
	p.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.visits[r.URL.Path]++
		p.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	})
	return p.url + path
}

func (p *a16Pages) clickCount(id string) int {
	// The page's own beacon (the fetch that records the click) can arrive
	// after the click's answer — a read without the wait gave 0 for the choice and the
	// box while the beacon was still in flight.
	// Waiting before the read keeps every assertion below as strong as it
	// was: a count that stays 0 costs one second, a stray or duplicated
	// beacon turns the row red.
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		p.mu.Lock()
		n := p.clicks[id]
		p.mu.Unlock()
		if n > 0 {
			break
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clicks[id]
}

func (p *a16Pages) keyCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.keys)
}

// TestA16_PageGoneIsASuccess — a click, a submit, a drop and Enter that all
// make the page go away are SUCCESSES, never M-72; the page's own server
// counted exactly one visit of the new address each time (A16: "If the page
// goes away because of the click, that is a success").
func TestA16_PageGoneIsASuccess(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a16-gone")

	nav := func(t *testing.T, path string) {
		t.Helper()
		res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
			map[string]any{"url": pages.url + path})
		require.False(t, res.IsError, "navigate to %s must succeed: %s", path, res.ForLLM)
	}
	// Link click: the page goes away, exactly one visit of /gone.
	nav(t, "/link")
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#gone"})
	require.False(t, res.IsError, "a click that navigates away is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core, "never M-72 for a page-gone click")
	a16ArrivedOnce(t, pages, "/gone") // the server counts exactly one visit

	// Submit-button click: the form is sent, exactly one visit of /submitted.
	nav(t, "/submit")
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#send"})
	require.False(t, res.IsError, "a submit click that navigates away is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	a16ArrivedOnce(t, pages, "/submitted")

	// Drop onto a target that navigates away: success, one visit of /dropped.
	nav(t, "/drop")
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#card", "drag_to": map[string]any{"selector": "#target"}})
	require.False(t, res.IsError, "a drop that navigates away is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	a16ArrivedOnce(t, pages, "/dropped")

	// Enter in a one-input form: implicit submission navigates; success.
	nav(t, "/form")
	res = mustGetTool(t, registry, "browser_press_key").Execute(ctx,
		map[string]any{"key": "Enter", "selector": "#one"})
	require.False(t, res.IsError, "an Enter that navigates away is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	a16ArrivedOnce(t, pages, "/entered")
}

// TestA16_PageReplacedBetweenMeasureAndPress — the page swaps the node while
// the click runs. The answer is M-72 OR a success, but a success without a
// server record is forbidden, and two records are forbidden (A16: they are
// never repeated; report success only if the page saw it).
func TestA16_PageReplacedBetweenMeasureAndPress(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a16-swap")

	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/swap"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	time.Sleep(400 * time.Millisecond) // the swap timer has run

	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#btn"})
	require.NotNil(t, res)

	records := pages.clickCount("btn")
	if res.IsError {
		require.Contains(t, res.ForLLM, a16M72Core,
			"a failed press against a swapped page answers M-72, got: %s", res.ForLLM)
		require.LessOrEqual(t, records, 1, "never two records")
		return
	}
	// A success needs the page's own record; exactly one.
	require.Equal(t, 1, records,
		"a success without the page's own record is forbidden (got %d records): %s", records, res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
}

// TestA16_NoFalseM72 — inputs the page saw, or hid on purpose, are successes;
// a disabled button is refused the way the spec's gate refuses it, never with
// M-72, and nothing reaches the page.
func TestA16_NoFalseM72(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a16-false")

	// An option chosen in a drop-down list: a success. A16 is about REAL
	// presses — a closed dropdown's option has no box on screen, so the
	// choice goes through browser_select_option, the tool for it.
	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/option"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_select_option").Execute(ctx,
		map[string]any{"selector": "#list", "value": "two"})
	require.False(t, res.IsError, "choosing an option is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	require.Equal(t, 1, pages.clickCount("opt-two"), "the page recorded the choice exactly once")

	// A right click: a success.
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/right"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#item", "button": "right"})
	require.False(t, res.IsError, "a right click is a success: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)

	// A page that hides its events from every listener
	// (stopImmediatePropagation on window, capture phase): the click was
	// sent; the page recorded nothing; the answer is a success (no false
	// M-72 from a page that refuses to say).
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/stealth"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#quiet"})
	require.False(t, res.IsError, "a click on a silent page is still a success (A16): %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	require.Equal(t, 0, pages.clickCount("quiet"),
		"the page hid the event; the tool must not invent a record or a failure")

	// A disabled button: the spec's actionability answer is a refusal; never
	// M-72 (nothing was sent), and the page saw nothing.
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/disabled"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#dead"})
	require.True(t, res.IsError, "a disabled button is not clickable; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core,
		"a refused click never answers M-72: nothing was sent, got: %s", res.ForLLM)
	require.Equal(t, 0, pages.clickCount("dead"), "nothing reached the page")
}

// TestA17_FrameOrIndexWithoutLocatorRefused — browser_press_key with frame or
// index but without a locator carries the exact refusal of A17, and no key
// arrives at the page.
func TestA17_FrameOrIndexWithoutLocatorRefused(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a17-press")

	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.url + "/keylog"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)

	const want = `browser_press_key: frame and index need selector, text, or role with name. Nothing was done.`
	res = mustGetTool(t, registry, "browser_press_key").Execute(ctx,
		map[string]any{"key": "a", "frame": "top"})
	require.True(t, res.IsError, "frame without a locator is refused; got: %s", res.ForLLM)
	require.Equal(t, want, res.ForLLM, "the refusal is A17's exact text, got: %s", res.ForLLM)

	res = mustGetTool(t, registry, "browser_press_key").Execute(ctx,
		map[string]any{"key": "a", "index": 1})
	require.True(t, res.IsError, "index without a locator is refused; got: %s", res.ForLLM)
	require.Equal(t, want, res.ForLLM, "the refusal is A17's exact text, got: %s", res.ForLLM)

	require.Equal(t, 0, pages.keyCount(), "no key arrived at the page")
}

// TestA18_CaptchaLookSilentAfterInput — A18: if the page doesn't answer the
// captcha look within 2 s after an input that arrived, the call stays a
// success and person_check says it isn't known whether a check is there.
//
// Unit row over lookForCheck, the post-input look itself (captcha.go): the
// context carries no page that can answer — no tab, no browser — so the look
// cannot get an answer at all, the same branch a 2 s silence takes. The
// look's failure must NOT undo the arrived input: the error is nil and
// person_check answers exactly what the rule wants.
func TestA18_CaptchaLookSilentAfterInput(t *testing.T) {
	result := map[string]any{}
	err := lookForCheck(context.Background(), result)
	require.NoError(t, err, "an unanswered look must not undo the input that arrived")
	require.Contains(t, result, "person_check", "person_check must say that it is not known")
	require.Equal(t,
		"The page gave no answer afterwards, so it is not known whether it now asks to prove "+
			"that a person is there. Look at the page.",
		result["person_check"])
}

// --- A19 -------------------------------------------------------------------
//
// A19 (FR-004): "If another element gets the press between the check and the
// click, the result is the 'covered by' refusal and names that element; it
// got the click. An element's own label, its icon or text, a link around it
// and open web components count as the element itself, before and after the
// press."

// a19OverlayHTML — a static cover sits on the target button from load: the
// resolve-time check saw only the button, the press-time hit test sees the
// cover. That is the same "between the check and the press" situation as a
// late-appearing overlay, without timing races.
const a19OverlayHTML = `<!doctype html><html><head><style>
#stage { position: relative; width: 420px; height: 140px; }
#stage > * { position: absolute; top: 8px; left: 8px; width: 200px; height: 60px; }
#cover { background: #ddd; z-index: 5; }
</style></head><body>
<div id="stage">
  <button id="btn">Press</button>
  <button id="cover">Shield</button>
</div>
<script>
  document.getElementById('btn').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=btn');
  });
  document.getElementById('cover').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=cover');
  });
</script>
</body></html>`

// TestA19_CoveredByAnotherElementIsRefused — another element gets the press:
// the result is the "covered by" refusal and names that element; the covered
// target itself has no record. RED on the present tree: without the
// press-time receiver check the tool answers success while the cover silently
// took the press.
func TestA19_CoveredByAnotherElementIsRefused(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a19-covered")

	// An overlay over a button. Page and counter live on one server, so the
	// beacons decide: a click that got through would arrive here and turn
	// the row red.
	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.serveAt(t, "/a19-overlay", a19OverlayHTML)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#btn"})
	require.True(t, res.IsError, "a press the cover takes is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "covered by", "the refusal is the 'covered by' answer; got: %s", res.ForLLM)
	// A27: the refusal gives the cover's visible name AND its id — a person
	// reading either form finds the element.
	require.Contains(t, res.ForLLM, "Shield", "A19: the refusal names the cover's visible name; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "button#cover", "A19: the refusal names the cover's id; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core,
		"a covered press is an actionability refusal, never M-72; got: %s", res.ForLLM)
	// The refusal happens BEFORE the press (the covered answer's first
	// form), so it never says that another element got the click — that
	// clause belongs to the second form, where something moves over the
	// element after the check.
	require.NotContains(t, res.ForLLM, "which got",
		"the covered-at-the-check refusal must not claim another element got the click; got: %s", res.ForLLM)
	require.Equal(t, 0, pages.clickCount("btn"), "the covered button has no record")
	require.Equal(t, 0, pages.clickCount("cover"),
		"the tool looks before it presses: the refusal went out instead of the press, so the cover counted nothing either")

	// A foreign label lying over a field (no for=, no wrapping): the press
	// never goes out — the refusal names the label, and the field saw
	// nothing.
	foreign := `<!doctype html><html><head><style>
#f, #stray { position: absolute; top: 8px; left: 8px; width: 200px; height: 34px; }
#stray { background: #ddd; z-index: 5; }
</style></head><body>
<input id="f">
<label id="stray" for="gone">Stray</label>
<input id="gone" type="text" style="display:none">
<script>
  document.getElementById('f').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=field');
  });
</script>
</body></html>`
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.serveAt(t, "/a19-foreign", foreign)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#f"})
	require.True(t, res.IsError, "a press the foreign label takes is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "covered by", "the refusal is the 'covered by' answer; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Stray", "A19: the refusal NAMES the label that got the press; got: %s", res.ForLLM)
	require.Equal(t, 0, pages.clickCount("field"), "the covered field has no record")
}

// TestA19_OwnPartsCountAsTheElement — an element's own label, its icon or
// text, a link around it and open web components count as the element itself,
// before and after the press: these presses are SUCCESSES with the page's own
// record.
func TestA19_OwnPartsCountAsTheElement(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("a19-own")
	// Every page below is served on the SAME server that keeps the counters,
	// so the pages' beacons reach the counts this row reads.
	serveAt := func(t *testing.T, path, html string) string {
		t.Helper()
		return pages.serveAt(t, path, html)
	}

	// A styled check box covered by its OWN label: success, toggled exactly
	// once.
	ownLabel := `<!doctype html><html><head><style>
label.switch { position: relative; display: inline-block; width: 64px; height: 32px; background: #ccc; }
label.switch input { position: absolute; inset: 0; opacity: 0; margin: 0; }
label.switch span { position: absolute; inset: 0; text-align: center; line-height: 32px; pointer-events: none; }
</style></head><body>
<label class="switch"><input type="checkbox" id="c"><span>Toggle</span></label>
<script>
  var n = 0;
  document.getElementById('c').addEventListener('change', function () {
    n++;
    navigator.sendBeacon('/record?id=toggled-' + n);
  });
</script>
</body></html>`
	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": serveAt(t, "/a19-own-label", ownLabel)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#c"})
	require.False(t, res.IsError, "a press its own label takes is a success; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	require.Equal(t, 1, pages.clickCount("toggled-1"), "the box toggled exactly once")
	require.Equal(t, 0, pages.clickCount("toggled-2"), "the box toggled exactly once")

	// An icon inside a button: the icon counts as the button; one record.
	iconBtn := `<!doctype html><html><body>
<button id="save" style="width:56px;height:56px;padding:0">
  <svg width="28" height="28" viewBox="0 0 28 28"><rect x="2" y="2" width="24" height="24" fill="#456"></rect></svg>
</button>
<script>
  document.getElementById('save').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=save');
  });
</script>
</body></html>`
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": serveAt(t, "/a19-own-icon", iconBtn)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#save"})
	require.False(t, res.IsError, "a press on a button's icon is a success; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	require.Equal(t, 1, pages.clickCount("save"), "the button itself got the press, exactly once")

	// A link around a picture: the picture is the link; one navigation.
	// The link's target lives on the same server, or the navigation could
	// never be counted.
	serveAt(t, "/picland", `<!doctype html><html><body>picland</body></html>`)
	picLink := `<!doctype html><html><body>
<a id="pic" href="/picland"><img alt="Chart" style="width:120px;height:80px" src="data:image/gif;base64,R0lGODlhAQABAAAAACH5BAEKAAEALAAAAAABAAEAAAICTAEAOw=="></a>
</body></html>`
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": serveAt(t, "/a19-own-pic", picLink)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#pic"})
	require.False(t, res.IsError, "a press on a picture inside its link is a success; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	// The navigation is a document request that can land after the click's
	// answer, so it is read the way this file reads every visit: wait for
	// exactly one, then re-check that it never repeats.
	a16ArrivedOnce(t, pages, "/picland")

	// An open web component: the press inside the open shadow root counts as
	// the host element; one record.
	openShadow := `<!doctype html><html><body>
<my-button></my-button>
<script>
  customElements.define('my-button', class extends HTMLElement {
    connectedCallback() {
      if (this.shadowRoot) { return; }
      var root = this.attachShadow({ mode: 'open' });
      root.innerHTML = '<button id="inner" style="width:64px;height:32px">Send</button>';
      root.getElementById('inner').addEventListener('click', function () {
        navigator.sendBeacon('/record?id=shadow');
      });
    }
  });
</script>
</body></html>`
	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": serveAt(t, "/a19-own-shadow", openShadow)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "my-button"})
	require.False(t, res.IsError, "a press inside an open web component is a success; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, a16M72Core)
	require.Equal(t, 1, pages.clickCount("shadow"), "the host element got the press, exactly once")
}

// --- S-004.12 ---------------------------------------------------------------

// s004CoverMoveHTML: a button and a shield that starts well away from it.
// The page's script answers the actionability check's own hit-test question
// (elementFromPoint at the button's centre) by moving the shield over the
// button at that exact moment and still naming the button — so the check
// passes. The press itself never asks the page: the browser's own hit-test
// routes it to the shield that is on top now. That is the row's "something
// moves over the button between the check and the press", forced without
// timing races. Page and counter live on one server, so the beacons decide.
const s004CoverMoveHTML = `<!doctype html><html><head><style>
#stage { position: relative; width: 420px; height: 140px; }
#stage > * { position: absolute; top: 8px; left: 8px; width: 200px; height: 60px; }
#cover { left: -320px; background: #ddd; z-index: 5; }
</style></head><body>
<div id="stage">
  <button id="btn">Press</button>
  <button id="cover">Shield</button>
</div>
<script>
  document.getElementById('btn').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=btn');
  });
  document.getElementById('cover').addEventListener('click', function () {
    navigator.sendBeacon('/record?id=cover');
  });
  (function () {
    var real = document.elementFromPoint.bind(document);
    var moved = false;
    document.elementFromPoint = function (x, y) {
      var got = real(x, y);
      if (got && (got.id === 'btn' || got.id === 'cover')) {
        if (!moved) {
          moved = true;
          document.getElementById('cover').style.left = '8px';
        }
        return document.getElementById('btn');
      }
      return got;
    };
  })();
</script>
</body></html>`

// TestS004_12_CoverMovesBetweenCheckAndPress_NamesWhoGotTheClick — S-004.12:
// the shield moves over the button between the check and the press; the press
// goes out and the shield takes it. The refusal names the shield (visible
// name and id), says that the click got there instead, and the button counted
// nothing. RED on a tree that only checks before it presses: the check
// passed, so the tool would answer success while the shield silently took
// the press.
func TestS004_12_CoverMovesBetweenCheckAndPress_NamesWhoGotTheClick(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	ctx := testsBaseAgentCtx("s004-12")

	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.serveAt(t, "/s004-cover", s004CoverMoveHTML)})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#btn"})
	require.True(t, res.IsError, "a press the shield took is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "covered by", "the refusal is the 'covered by' answer; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "button#cover", "the refusal names the shield's id; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Shield", "the refusal names the shield's visible name; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "which got the click instead",
		"the refusal says which action the shield got instead; got: %s", res.ForLLM)
	require.Equal(t, 1, pages.clickCount("cover"), "the press went out and the shield took it")
	require.Equal(t, 0, pages.clickCount("btn"), "the button counted nothing")
}

// --- A20 -------------------------------------------------------------------

// TestA20_StopEndsAWaitWithinASecond — A20 (FR-004, all waits; found in the
// hands-on of #1995): "start a wait of 20 s, cancel the turn after 1 s, the
// call returns within 1 s and the in-flight count is 0". After Stop no
// browser call keeps running in the background: the wait ends with the turn,
// also in the person's tab, and the browser no longer counts it as a running
// call. RED on the present tree: the wait runs on to its own limit, so the
// return takes far longer than 1 s.
func TestA20_StopEndsAWaitWithinASecond(t *testing.T) {
	registry, mgr := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("a20-stop"))

	res := mustGetTool(t, registry, "browser_navigate").Execute(turn,
		map[string]any{"url": pages.url + "/keylog"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)

	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- mustGetTool(t, registry, "browser_wait").Execute(turn,
			map[string]any{"timeout_ms": float64(20000)})
	}()

	time.Sleep(time.Second) // let the wait settle in
	started := time.Now()
	stop() // the Stop

	select {
	case <-done:
		toolCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		// The wait is over; give the counter a moment to settle, then demand
		// the browser counts no running call.
		for i := 0; i < 30 && mgr.InFlight() != 0; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		require.Equal(t, 0, mgr.InFlight(), "after the Stop the browser counts no running call")
		_ = toolCtx
	case <-time.After(time.Second):
		t.Fatalf("A20: the wait did not end within 1 s of the Stop (still running after %s); "+
			"the call keeps running to its own 20 s limit", time.Since(started).Round(time.Second))
	}
}

// TestA20_StopDuringNavigate_BlankTabNothingRunning — A20's note: Stop during
// browser_navigate on a page that never finishes loading — the call ends
// within 1 s of the Stop, the tab is blank, and nothing counts as running.
func TestA20_StopDuringNavigate_BlankTabNothingRunning(t *testing.T) {
	registry, mgr := testsBaseRealChromeRegistry(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("a20-nav"))
	// A page that never answers: the navigation never finishes.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(60 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)

	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- mustGetTool(t, registry, "browser_navigate").Execute(turn,
			map[string]any{"url": srv.URL})
	}()
	time.Sleep(time.Second) // the navigation is in flight
	started := time.Now()
	stop()

	select {
	case <-done:
		for i := 0; i < 30 && mgr.InFlight() != 0; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		require.Equal(t, 0, mgr.InFlight(), "nothing counts as running after the Stop")
		// The tab is blank: the never-loading page did not arrive (the Stop
		// rule: a page that is still loading stops at once and the tab goes
		// blank, as after any failed load). A blank page has no text, and
		// the answer says exactly that.
		res := mustGetTool(t, registry, "browser_get_text").Execute(context.Background(),
			map[string]any{"selector": "body"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "reading a blank tab answers its empty text; got: %s", res.ForLLM)
		require.Equal(t, `{"text":""}`, res.ForLLM,
			"the tab stayed blank after the stopped navigation; got: %s", res.ForLLM)
	case <-time.After(time.Second):
		t.Fatalf("A20: the navigate did not end within 1 s of the Stop (still running after %s)",
			time.Since(started).Round(time.Second))
	}
}

// TestA20_StopRightAfterThePageIsThere_ThePageStays — A20's note: Stop right
// after a page is there — the page stays. A Stop must not blank or close a
// tab whose page already arrived.
func TestA20_StopRightAfterThePageIsThere_ThePageStays(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	pages := a16PageServer(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("a20-stays"))

	res := mustGetTool(t, registry, "browser_navigate").Execute(turn,
		map[string]any{"url": pages.url + "/keylog"})
	require.False(t, res.IsError, "test setup: %s", res.ForLLM)

	stop() // the page is there; the turn stops right after

	// The page stays: a fresh call on the same browser still sees it.
	res = mustGetTool(t, registry, "browser_navigate").Execute(context.Background(),
		map[string]any{"url": pages.url + "/keylog"})
	require.False(t, res.IsError, "the browser still works after the Stop; got: %s", res.ForLLM)
	res = mustGetTool(t, registry, "browser_press_key").Execute(context.Background(),
		map[string]any{"key": "a", "selector": "#in"})
	require.False(t, res.IsError, "the page that was there before the Stop is still drivable; got: %s", res.ForLLM)
	require.Equal(t, 1, pages.keyCount(), "the key arrived on the page that stayed")
}
