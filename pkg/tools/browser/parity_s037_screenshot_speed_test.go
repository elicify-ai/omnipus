package browser

// parity_s037_screenshot_speed_test.go — FR-037 / S-037.1 and .2, this
// author's rows (REST). Oracles: FR-037 ("the middle value of 30 screenshots
// … is at most 100 ms … On a page still loading the tool waits for it, at
// most 3 seconds, and says so if it was not finished") and the S-037 rows —
// never the screenshot code's own timing.
//
// S-037.1 is the measurement row: it runs only when OMNIPUS_BROWSER_TEST_MEASURE
// is set and otherwise skips NAMING the
// gate — a deliberate exception to the "never skip" rule,
// because a wall-clock measurement is not a correctness RED and must not run
// in every plain test round. With the gate set it is RED today (the spec
// measured 624 ms for the full page before the change).
//
// S-037.2 is a correctness row and runs always: it is RED today when the
// result does not mark the picture as not finished within 4 s.
//
// Planted mistake per row is named above each test.

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S037_1_30ScreenshotsMedianAtMost100ms — /a, loaded; 30
// screenshots with area: page and 30 with area: view; the middle value of
// each at most 100 ms.
//
// Planted mistake: a fixed pause or an expensive capture path that keeps the
// middle value above 100 ms.
func TestParity_S037_1_30ScreenshotsMedianAtMost100ms(t *testing.T) {
	if os.Getenv("OMNIPUS_BROWSER_TEST_MEASURE") == "" {
		t.Skip("S-037.1 is the measurement row of FR-037; it runs only with " +
			"OMNIPUS_BROWSER_TEST_MEASURE set")
	}
	registry, _, _ := parityS050Registry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))

	// One warm-up picture, so the timed calls measure the tool and not the
	// browser's first-capture costs.
	warm := parityExec(t, registry, "browser_screenshot", map[string]any{"area": "page"})
	require.NotNil(t, warm)
	require.False(t, warm.IsError, "the warm-up picture must succeed; got: %s", warm.ForLLM)

	// medianOf30 takes the middle value of 30 wall-clock times (the 15th of
	// the sorted list — the lower of the two middle values).
	medianOf30 := func(area string) time.Duration {
		durs := make([]time.Duration, 0, 30)
		for i := 0; i < 30; i++ {
			began := time.Now()
			res := parityExec(t, registry, "browser_screenshot", map[string]any{"area": area})
			elapsed := time.Since(began)
			require.NotNil(t, res)
			require.False(t, res.IsError,
				"the %s picture (call %d) must succeed; got: %s", area, i+1, res.ForLLM)
			durs = append(durs, elapsed)
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		return durs[14]
	}

	page := medianOf30("page")
	require.LessOrEqual(t, page.Milliseconds(), int64(100),
		"the middle value of 30 full-page screenshots is %v (FR-037: at most 100 ms; the spec measured 624 ms before the change)", page)
	view := medianOf30("view")
	require.LessOrEqual(t, view.Milliseconds(), int64(100),
		"the middle value of 30 visible-part screenshots is %v (FR-037: at most 100 ms)", view)
}

// TestParity_S037_2_StillLoading_PictureWithin4sMarkedNotFinished — a page
// that never finishes loading; screenshot → a picture within 4 s, marked as
// not finished.
//
// The page is /neverdone: its body is there (so the navigation lands), but an
// image request never ends, so the page's load never completes. The tool must
// wait at most 3 s (FR-037), then take the picture anyway and say so.
//
// Planted mistake: the tool waits for the load past 4 s, hangs, or takes the
// picture without saying it was not finished.
func TestParity_S037_2_StillLoading_PictureWithin4sMarkedNotFinished(t *testing.T) {
	registry, _, _ := parityS050Registry(t)
	rp := restStart(t)

	// The load of /neverdone never finishes, so a NAVIGATE to it waits for
	// the load, fails, and leaves the tab where it was — the picture would
	// show about:blank (S-037.2). The load is started by a script
	// instead: a loaded launch page assigns the address, the tab begins the
	// never-finishing load, and the picture is taken while it is under way.
	// A blank tab cannot green this row by accident: it is loaded, so the
	// tool answers without the "not finished" mark and the last assert dies.
	nav := parityExec(t, registry, "browser_navigate", map[string]any{"url": rp.URL("/bigtext")})
	require.NotNil(t, nav)
	require.False(t, nav.IsError, "the launch page must load; got: %s", nav.ForLLM)
	start := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": fmt.Sprintf("location.href = %q", rp.URL("/neverdone"))})
	require.NotNil(t, start)
	t.Logf("the script that starts the never-finishing load answered: %s", start.ForLLM)

	// A context guard so a tool that waits forever still returns and the
	// assertion reports the miss instead of hanging the run.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	began := time.Now()
	res := parityExecCtx(t, registry, "browser_screenshot", ctx, map[string]any{})
	elapsed := time.Since(began)

	require.NotNil(t, res)
	require.False(t, res.IsError,
		"a picture must be taken on the still-loading page (S-037.2), within 4 s — took %v; got: %s", elapsed, res.ForLLM)
	require.Less(t, elapsed, 4*time.Second,
		"the picture must be there within 4 s (FR-037: wait at most 3 s); took %v", elapsed)
	require.Contains(t, strings.ToLower(res.ForLLM), "not finished",
		"the result must say the page was not finished (FR-037: it says so if it was not finished); got: %s", res.ForLLM)
}
