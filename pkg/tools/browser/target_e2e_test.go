package browser

// target_e2e_test.go — the ARIA role + accessible-name branch against a REAL
// accessibility tree.
//
// Everything here needs a live renderer by construction: the computed role and
// the computed accessible name are Chrome's answers, not ours, and the whole
// value of this locator is that it agrees with what a person (or a screen
// reader) would call the element.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// axFixtureHTML is deliberately written the way a modern build tool emits a
// page: the class names are content hashes and change on every deploy, so a
// CSS locator against them is worthless by the following week. The accessible
// names do not change.
const axFixtureHTML = `<!doctype html><html><body>
  <button class="_1f3a9x_btn _9zq">Submit</button>
  <div class="_c81b2f_row">
    <button class="_1f3a9x_btn">Delete</button>
    <button class="_1f3a9x_btn">Delete</button>
    <button class="_1f3a9x_btn">Delete</button>
  </div>
  <button aria-hidden="true" class="_hidden">Ghost</button>
  <a href="#" class="_2ab">Learn more</a>
  <input aria-label="Search" class="_3cd" />
  <iframe title="child" srcdoc="&lt;button&gt;Framed&lt;/button&gt;"></iframe>
</body></html>`

func axFixtureTab(t *testing.T) (context.Context, *BrowserManager) {
	t.Helper()
	srv := htmlFixtureServer(t, axFixtureHTML)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))

	nav := mustGetTool(t, registry, "browser_navigate")
	res := nav.Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)

	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	return tabCtx, mgr
}

// searchCall prepares one findElements call on the session's own tab — the
// tabCall the new search starts from.
func searchCall(t *testing.T, mgr *BrowserManager) (tabCall, context.CancelFunc) {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	return startTabCall(mgr, context.Background(), tabCtx, 12*time.Second)
}

// TestRoleName_ResolvesOnHashedClasses is the headline: an element whose only
// CSS handle is a build hash resolves by what it IS and what it SAYS. Moved
// from resolveTarget to the new search: the marker-selector shape it used to
// assert is gone; the expected value that matters is that the role+name
// locator finds the hashed-class button and the click LANDS on it.
func TestRoleName_ResolvesOnHashedClasses(t *testing.T) {
	skipIfNoBrowser(t)
	srv := htmlFixtureServer(t, `<!doctype html><html><body>
	  <button class="_1f3a9x_btn _9zq">Submit</button>
	  <script>
	    var b = document.querySelector('button');
	    b.addEventListener('click', function () { window.__clicked = (window.__clicked || 0) + 1; });
	  </script>
	</body></html>`)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	require.False(t, nav.Execute(context.Background(), map[string]any{"url": srv.URL}).IsError, "navigate must succeed")

	res := mustGetTool(t, registry, "browser_click").
		Execute(context.Background(), map[string]any{"role": "button", "name": "Submit"})
	require.False(t, res.IsError, "role=button name=Submit must resolve and click; got: %s", res.ForLLM)

	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var clicked float64
	require.NoError(t, runTab(tabCtx, evaluateScript("window.__clicked || 0", &clicked)))
	require.Equal(t, float64(1), clicked,
		"the role+name locator must land the click on the hashed-class button itself")
}

// TestMultiMatch_ErrorsWithCount — three identical Delete buttons. Silently
// picking the first would be a click the agent did not ask for, on a
// destructive verb. Moved to findElements, same expected values.
func TestMultiMatch_ErrorsWithCount(t *testing.T) {
	skipIfNoBrowser(t)
	_, mgr := axFixtureTab(t)
	c, stop := searchCall(t, mgr)
	defer stop()

	_, done, err := findElements(c, "browser_click", Locator{Role: "button", Name: "Delete"}, lookToAct, 3*time.Second)
	done()
	if err == nil {
		t.Fatal("three matching elements must be an ambiguity error, never a silent first-match")
	}
	msg := err.Error()
	if !strings.Contains(msg, "3") {
		t.Errorf("the error must name HOW MANY matched, so the agent knows an index is available; got %q", msg)
	}
	if !strings.Contains(msg, "index") {
		t.Errorf("the error must name the way out; got %q", msg)
	}
}

// TestIndexSelectsDocumentOrder — the ordering guarantee is asserted DIRECTLY,
// through the page's own record of which button each index-clicked landed on.
// Moved from resolveTarget/idOfMarkedElement (the marker is gone) to the tool
// path; the expected value — DOCUMENT order — is unchanged.
func TestIndexSelectsDocumentOrder(t *testing.T) {
	skipIfNoBrowser(t)
	srv := htmlFixtureServer(t, `<!doctype html><html><body>
	  <button id="first">Go</button>
	  <button id="second">Go</button>
	  <button id="third">Go</button>
	  <script>
	    document.querySelectorAll('button').forEach(function (b) {
	      b.addEventListener('click', function () {
	        window.__hits = (window.__hits ? window.__hits + ',' : '') + b.id;
	      });
	    });
	  </script>
	</body></html>`)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	require.False(t, nav.Execute(context.Background(), map[string]any{"url": srv.URL}).IsError)

	wantIDs := []string{"first", "second", "third"}
	for i, wantID := range wantIDs {
		res := mustGetTool(t, registry, "browser_click").Execute(context.Background(),
			map[string]any{"role": "button", "name": "Go", "index": float64(i)})
		require.Falsef(t, res.IsError, "index %d must resolve and click; got: %s", i, res.ForLLM)
		tabCtx, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		var hits string
		require.NoError(t, runTab(tabCtx, evaluateScript("window.__hits || ''", &hits)))
		got := strings.Split(hits, ",")
		if len(got) != i+1 || got[i] != wantID {
			t.Fatalf("index %d resolved %q (hits %q), want #%s — the ordering must be DOCUMENT order, "+
				"not whatever order the search happened to return", i, got[len(got)-1], hits, wantID)
		}
	}

	// Out of range names the count rather than silently clamping.
	res := mustGetTool(t, registry, "browser_click").Execute(context.Background(),
		map[string]any{"role": "button", "name": "Go", "index": float64(7)})
	if res == nil || !res.IsError || !strings.Contains(res.ForLLM, "3") {
		t.Errorf("an out-of-range index must name how many DID match; got %+v", res)
	}
}

// TestAllIgnoredNamesTheCount — Chrome returns matches "including nodes that
// are ignored for accessibility". A hidden node must never win. But an agent
// that genuinely needs to reach one would otherwise get a "not found"
// indistinguishable from a genuinely absent element, so the count of ignored
// matches is in the error — that one number is what lets it fall back to a CSS
// locator instead of retrying forever. Moved to findElements, same values.
func TestAllIgnoredNamesTheCount(t *testing.T) {
	skipIfNoBrowser(t)
	_, mgr := axFixtureTab(t)
	c, stop := searchCall(t, mgr)
	defer stop()

	_, done, err := findElements(c, "browser_click", Locator{Role: "button", Name: "Ghost"}, lookToAct, 1500*time.Millisecond)
	done()
	if err == nil {
		t.Fatal("an aria-hidden element must not resolve")
	}
	msg := err.Error()
	if !strings.Contains(msg, "hidden from assistive technology") {
		t.Errorf("the error must say the element is HIDDEN, not merely absent — the two need different "+
			"next moves; got %q", msg)
	}
	if !strings.Contains(msg, "1 element") {
		t.Errorf("the error must name HOW MANY hidden candidates were found; got %q", msg)
	}
	if !strings.Contains(msg, "selector") {
		t.Errorf("the error must name the fallback that works; got %q", msg)
	}
}

// TestHiddenDiagnosisSurvivesAnyDeadlinePhase — the "found but hidden"
// diagnosis must not depend on WHERE IN THE POLL CYCLE the caller's timeout
// happens to land.
//
// Sweeping the timeout across more than one full poll interval walks the
// deadline through every phase of the cycle, so a lost diagnosis is entered by
// construction rather than by luck. Moved to findElements, same sweep, same
// values.
func TestHiddenDiagnosisSurvivesAnyDeadlinePhase(t *testing.T) {
	skipIfNoBrowser(t)
	_, mgr := axFixtureTab(t)

	for d := 180 * time.Millisecond; d <= 420*time.Millisecond; d += 20 * time.Millisecond {
		c, stop := searchCall(t, mgr)
		_, done, err := findElements(c, "browser_click", Locator{Role: "button", Name: "Ghost"}, lookToAct, d)
		done()
		stop()
		if err == nil {
			t.Fatalf("timeout=%s: an aria-hidden element must not resolve", d)
		}
		if !strings.Contains(err.Error(), "hidden from assistive technology") {
			t.Errorf("timeout=%s: the hidden-candidate diagnosis was lost — an agent told merely "+
				"\"not found\" retries the same locator forever; got %q", d, err)
		}
		if !strings.Contains(err.Error(), "1 element") {
			t.Errorf("timeout=%s: the count of hidden candidates was lost; got %q", d, err)
		}
	}
}

// TestChildFrameMatchIsFoundAndActedOn — SPEC CHANGE from the old
// TestResolveTarget_ChildFrameMatchErrors. The old test asserted that a match
// inside an embedded page is REFUSED by name; the spec says the opposite
// (browser-agent-parity-spec.md line 248, FR-014: "a locator is looked up in
// the main page and all visible embedded pages together. One match: the tool
// acts and says where (in: \"embedded page Payment (pay.example)\")."). The
// embedded-page match is now found, clicked, and the result says where it
// acted. The fixture button is inside a srcdoc iframe — same origin, so the
// parent page can see whether the click landed.
func TestChildFrameMatchIsFoundAndActedOn(t *testing.T) {
	skipIfNoBrowser(t)
	srv := htmlFixtureServer(t, `<!doctype html><html><body>
	  <iframe title="child" srcdoc="&lt;script&gt;window.__clicked=0;&lt;/script&gt;&lt;button onclick=&quot;window.__clicked=(window.__clicked||0)+1&quot;&gt;Framed&lt;/button&gt;"></iframe>
	</body></html>`)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	require.False(t, nav.Execute(context.Background(), map[string]any{"url": srv.URL}).IsError)

	res := mustGetTool(t, registry, "browser_click").
		Execute(context.Background(), map[string]any{"role": "button", "name": "Framed"})
	require.False(t, res.IsError, "FR-014: a match inside an embedded page is found and acted on; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "embedded page",
		"FR-014: the result says WHERE it acted (in: \"embedded page …\"); got: %s", res.ForLLM)

	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var clicked float64
	require.NoError(t, runTab(tabCtx, evaluateScript(
		"var f = document.querySelector('iframe'); (f && f.contentWindow && f.contentWindow.__clicked) || 0", &clicked)))
	require.Equal(t, float64(1), clicked, "the click landed on the button inside the embedded page")
}

// TestEmptyAXTreeErrors — a tab with no committed document is a named error,
// never a nil deref and never a silent zero-match. Moved to findElements,
// same values.
func TestEmptyAXTreeErrors(t *testing.T) {
	skipIfNoBrowser(t)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	_ = nav.Execute(context.Background(), map[string]any{"url": "about:blank"})

	c, stop := searchCall(t, mgr)
	defer stop()
	_, done, err := findElements(c, "browser_click", Locator{Role: "button", Name: "Anything"}, lookToAct, 1200*time.Millisecond)
	done()
	if err == nil {
		t.Fatal("resolving against a blank page must fail, not hang or return an empty target")
	}
	if strings.Contains(err.Error(), "nil pointer") {
		t.Errorf("must be a NAMED error, not a panic surfaced as text; got %q", err)
	}
}

// TestMultiMatch_NamesAtMostTen — FR-015 (spec line 270): the refusal lists
// the matches — number, role, name, nearby text, embedded page — "at most 10,
// then the count". This replaces TestDescribeFirstCandidates_NamesAtMostThree,
// which pinned the old limit of three; see target_test.go for the note.
func TestMultiMatch_NamesAtMostTen(t *testing.T) {
	skipIfNoBrowser(t)
	var b strings.Builder
	b.WriteString("<!doctype html><html><body>")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&b, `<button aria-label="Pick">choice %d</button>`, i+1)
	}
	b.WriteString("</body></html>")
	srv := htmlFixtureServer(t, b.String())
	registry, _ := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	require.False(t, nav.Execute(context.Background(), map[string]any{"url": srv.URL}).IsError)

	res := mustGetTool(t, registry, "browser_click").
		Execute(context.Background(), map[string]any{"role": "button", "name": "Pick"})
	require.NotNil(t, res)
	require.True(t, res.IsError, "twelve matches must be refused, never a silent first pick; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `12 elements match role=button name="Pick", nothing was done:`,
		"FR-015/M-29: the refusal names the complete count and says nothing was done; got: %s", res.ForLLM)
	// Count only numbered candidates; the heading names the locator too.
	candidates := regexp.MustCompile(`\b([0-9]+)\. button "Pick"`).FindAllStringSubmatch(res.ForLLM, -1)
	require.Len(t, candidates, 10,
		"FR-015: twelve matches name the first ten, then the remaining count; got: %s", res.ForLLM)
	for i, candidate := range candidates {
		require.Equal(t, strconv.Itoa(i), candidate[1], "candidate indices must be 0 through 9; got: %s", res.ForLLM)
	}
	require.Contains(t, res.ForLLM, "and 2 more", "FR-015: the two omitted candidates are counted; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "index", "FR-015: index must pick one, for every kind of locator; got: %s", res.ForLLM)
}

// TestResolveTarget_AllActionToolsShareSeam — the seam is the point. Four
// shipped tools resolve the SAME element from the SAME locator, so an agent
// that learned one locator syntax has learned all of them.
func TestResolveTarget_AllActionToolsShareSeam(t *testing.T) {
	skipIfNoBrowser(t)
	srv := htmlFixtureServer(t, `<!doctype html><html><body>
	  <button id="target" class="_hash1">Continue</button>
	</body></html>`)
	registry, _ := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	require.False(t, nav.Execute(context.Background(), map[string]any{"url": srv.URL}).IsError)

	loc := map[string]any{"role": "button", "name": "Continue"}
	for _, name := range []string{"browser_wait", "browser_get_text", "browser_click"} {
		tool := mustGetTool(t, registry, name)
		res := tool.Execute(context.Background(), loc)
		if res.IsError {
			t.Errorf("%s must accept the same role+name locator as every other tool; got: %s", name, res.ForLLM)
		}
	}
}

// htmlFixtureServer serves one fixed HTML document.
func htmlFixtureServer(t *testing.T, html string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(html))
	}))
	t.Cleanup(srv.Close)
	return srv
}
