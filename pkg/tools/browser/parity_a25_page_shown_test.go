package browser

// parity_a25_page_shown_test.go — A25 point 5:
// browser_navigate names the address the tab really has when it answers —
// plus A25's last sentence: a view (phone) holds on the next page.
//
// The overtaken, not-answering and Stop rows need the answer that names the page.
//
// Rows, oracles only from rule A25 and its texts, and
// the fault each would catch:
//
//	(a) overtaken — the page asked for forwards the tab on at once (by
//	    script or meta refresh): `url`, `title`, `status` belong together
//	    and are those of the page SHOWN, plus `asked_for` and the note word
//	    for word. Fault caught: navigate reporting the page it was ASKED
//	    for (its url/title) as if the tab still showed it.
//	(b) the next page does not answer — the second note, within the call's
//	    limit. Fault caught: the call hanging past its limit, or claiming
//	    plain success while the tab shows a forwarding stub.
//	(c) an ordinary server redirect — `redirected_from`, no `asked_for`.
//	    Fault caught: a server redirect reported as an overtake, or the
//	    asked address lost.
//	(d) an ordinary page — neither of the two. Fault caught: a spurious
//	    `asked_for`/`redirected_from` on a plain load.
//	(e) Stop while the server doesn't answer — the call ends within 1 s
//	    (A20 note: Stop ends a load that is still running at once). Fault
//	    caught: a Stop that cannot interrupt a running load.
//	view — a phone view holds on the next page: no fixture page carries a
//	    viewport line (pageHeader has none), the page's own width and touch
//	    are still the phone's (read from the page), and the picture shows
//	    the full width. Fault caught: the view silently resetting to the
//	    default screen on a new page.

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_A25_5_NavigateNamesThePageShown (row a): the page asked for
// sends the tab on at once — by script and by meta refresh — and the answer
// names the page the tab really shows.
func TestParity_A25_5_NavigateNamesThePageShown(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	t.Run("script", func(t *testing.T) {
		a25Overtaken(t, registry, srv.MainURL("/a25-forward"), srv.MainURL("/a25-after"))
	})
	t.Run("meta", func(t *testing.T) {
		a25Overtaken(t, registry, srv.MainURL("/a25-forward-meta"), srv.MainURL("/a25-after"))
	})
}

// a25Overtaken is row (a)'s oracle for one forwarding trigger: asked is the
// forwarding address, shown is where it lands.
func a25Overtaken(t *testing.T, registry *tools.ToolRegistry, asked, shown string) {
	t.Helper()
	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": asked})
	require.NotNil(t, res)
	require.False(t, res.IsError, "an overtake is not a failed call; got: %s", res.ForLLM)

	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, shown, got["url"], "url is the page shown, not the one asked for; got: %v", got["url"])
	require.Equal(t, "After", got["title"], "title is the page shown's; got: %v", got["title"])
	require.EqualValues(t, 200, got["status"], "status is the page shown's; got: %v", got["status"])
	require.Equal(t, asked, got["asked_for"], "asked_for names the address asked for; got: %v", got["asked_for"])
	require.Contains(t, res.ForLLM, fmt.Sprintf(
		"Another page change came in between: %s was asked for, the tab is now at %s. This answer describes that page.",
		asked, shown), "the note word for word; got: %s", res.ForLLM)
}

// TestParity_A25_5_ForwardNotAnsweringWithinLimit (row b): the asked page
// forwards at once, but the next page never answers — the call returns
// within the call's limit with the second note, word for word.
func TestParity_A25_5_ForwardNotAnsweringWithinLimit(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	began := time.Now()
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/a25-forward-hang")})
	elapsed := time.Since(began)
	require.NotNil(t, res)
	require.Less(t, elapsed, 30*time.Second,
		"the call ends within the call's limit (the parity page timeout is 15 s); took %s", elapsed)
	require.Contains(t, res.ForLLM,
		"This page is sending the tab on to another address, but the next page isn't there yet.",
		"the second note word for word; got: %s", res.ForLLM)
}

// TestParity_A25_5_ServerRedirectKeepsRedirectedFrom (row c): an ordinary
// server redirect (302) keeps redirected_from and says nothing of an
// overtake.
func TestParity_A25_5_ServerRedirectKeepsRedirectedFrom(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	asked := srv.MainURL("/a25-redirect")

	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": asked})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, srv.MainURL("/a25-after"), got["url"], "the tab is on the redirect's target")
	require.Equal(t, asked, got["redirected_from"], "an ordinary server redirect keeps redirected_from")
	require.NotContains(t, res.ForLLM, "asked_for",
		"a server redirect is no overtake; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "Another page change",
		"and it carries no overtake note; got: %s", res.ForLLM)
}

// TestParity_A25_5_OrdinaryPageSaysNeither (row d): a plain page names
// neither asked_for nor redirected_from, and no overtake note.
func TestParity_A25_5_OrdinaryPageSaysNeither(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": srv.MainURL("/a25-after")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, srv.MainURL("/a25-after"), got["url"])
	require.Equal(t, "After", got["title"])
	require.EqualValues(t, 200, got["status"])
	require.NotContains(t, res.ForLLM, "asked_for", "an ordinary page says neither; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "redirected_from", "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "Another page change", "got: %s", res.ForLLM)
}

// TestParity_A25_5_StopEndsSilentLoadWithin1s (row e): navigate to a server
// that never answers, Stop mid-load — the call ends within 1 s (A20 note:
// Stop ends a load that is still running at once). The call runs in a
// goroutine; the arguments are marshalled in the test goroutine first, and
// every require lives here, not in the goroutine.
func TestParity_A25_5_StopEndsSilentLoadWithin1s(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	// The browser is already up before the hanging load: a first, fast page
	// starts Chrome, so the Stop below lands in the running load and not in
	// the browser's start — and the browser is no longer mid-start when the
	// test's folder is cleaned up.
	warm := parityExec(t, registry, "browser_navigate", map[string]any{"url": srv.MainURL("/a")})
	require.NotNil(t, warm)
	require.False(t, warm.IsError, "the browser starts on the warm-up page; got: %s", warm.ForLLM)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := parityArgs(t, map[string]any{"url": srv.MainURL("/a25-hang")})
	callCtx := parityAgentCtx(ctx, paritySessionKey, parityOwner, parityTurnID)

	type outcome struct{ res *tools.ToolResult }
	done := make(chan outcome, 1)
	go func() {
		res := registry.ExecuteWithContext(callCtx, "browser_navigate", args, "", "", nil)
		done <- outcome{res: res}
	}()

	time.Sleep(500 * time.Millisecond) // the load is running, the server silent
	stopBegan := time.Now()
	cancel() // the Stop
	select {
	case out := <-done:
		require.Less(t, time.Since(stopBegan), time.Second,
			"Stop ends the running load at once; took %s", time.Since(stopBegan))
		require.NotNil(t, out.res, "the stopped call still returns a result")
	case <-time.After(10 * time.Second):
		t.Fatalf("the call did not end within 10 s of Stop — Stop cannot interrupt a running load")
	}
}

// TestParity_A25_ViewHoldsOnNextPage: open /a with the phone view, then
// open another page — no fixture page carries a viewport line (pageHeader
// has none) — and the page's own width and touch are still the phone's,
// read from the page; the picture shows the full width. A25, last sentence.
func TestParity_A25_ViewHoldsOnNextPage(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	res := parityExec(t, registry, "browser_navigate", map[string]any{
		"url": srv.MainURL("/a"), "view": map[string]any{"preset": "phone"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	firstWidth := a25PageWidth(t, registry)
	require.InDelta(t, 390.0, firstWidth, 3,
		"premise: /a is on the phone view (FR-012: 390 x 844 with touch); got %v", firstWidth)
	require.GreaterOrEqual(t, a25TouchPoints(t, registry), 1.0, "premise: /a sees touch")

	// Another page, without a viewport line of its own.
	res = parityExec(t, registry, "browser_navigate", map[string]any{"url": srv.MainURL("/scripted")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	width := a25PageWidth(t, registry)
	require.InDelta(t, firstWidth, width, 1,
		"the page's own width is still what it was on /a; got %v", width)
	require.InDelta(t, 390.0, width, 3, "still the phone width; got %v", width)
	require.GreaterOrEqual(t, a25TouchPoints(t, registry), 1.0, "still touch")

	// The picture shows the full width: within 4 px of a whole
	// device-pixel multiple of 390 — a desktop reset would be 1280, which
	// is none (390, 780, 1170 all miss by more than 100).
	res = parityExec(t, registry, "browser_screenshot", map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	path := findFilePath(decodeFirstJSON(t, res.ForLLM))
	require.NotEmpty(t, path, "the result carries the file's path; got: %s", res.ForLLM)
	f, err := os.Open(path)
	require.NoError(t, err, "the picture is on disk at the named path")
	defer f.Close()
	img, _, err := image.Decode(f)
	require.NoError(t, err, "the picture decodes")
	w := float64(img.Bounds().Dx())
	times := math.Round(w / 390.0)
	require.GreaterOrEqual(t, times, 1.0, "the picture is not empty; got %d px", img.Bounds().Dx())
	require.InDelta(t, times*390.0, w, 4,
		"the picture shows the full phone width; got %d px", img.Bounds().Dx())
}

// a25PageWidth reads window.innerWidth from the page the tab shows.
func a25PageWidth(t *testing.T, registry *tools.ToolRegistry) float64 {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "window.innerWidth"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading window.innerWidth; got: %s", res.ForLLM)
	width, _ := decodeJSON(t, res.ForLLM)["result"].(float64)
	return width
}

// a25TouchPoints reads navigator.maxTouchPoints from the page the tab shows.
func a25TouchPoints(t *testing.T, registry *tools.ToolRegistry) float64 {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "navigator.maxTouchPoints"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading navigator.maxTouchPoints; got: %s", res.ForLLM)
	n, _ := decodeJSON(t, res.ForLLM)["result"].(float64)
	return n
}
