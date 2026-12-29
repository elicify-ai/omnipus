package browser

// parity_s014_embedded_test.go — FR-014 (row 14, table B) "Embedded pages",
// scenarios S-014.1 to S-014.13, including the fixed 47-case list of
// S-014.6.
//
// Spec oracle (FR-014): "Every tool that takes a locator, and
// browser_snapshot, browser_get_text and browser_evaluate, MUST work inside
// embedded pages, from the same site and from other sites, nested up to five
// deep, at most 50 per page. Nothing extra is needed: a locator is looked up
// in the main page and all visible embedded pages together." `frame`
// narrows; M-26 when nothing matches it, M-27 when several do. An embedded
// page of another site is attached as a target of its own (T-01), a point
// rests before mouse input lands, and from --disable-features only
// site-per-process goes.
//
// RED shape: today's lookups cover the light DOM of the tab's main page
// only, so every cross-frame case fails today with "not found" where the
// spec demands success — and the cases that need a NEW argument (drag_to,
// scroll, area, frame, the upload tool) die BLOCKED naming the spec rule.

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S014_1_TypeInEmbeddedPage: on /checkout, typing `4111` into the
// card field by `role: textbox, name: "Card number"` reaches the second
// site's embedded page; the result names "Payment"; after a click on "Pay"
// the second site's server received 4111.
func TestParity_S014_1_TypeInEmbeddedPage(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	res := parityExec(t, registry, "browser_type",
		map[string]any{"role": "textbox", "name": "Card number", "text": "4111"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"typing must reach the field inside the embedded page; got: %s", res.ForLLM)
	// "the result names \"Payment\"" — FR-014: one match says where it acted.
	require.Contains(t, res.ForLLM, "Payment",
		"the result must name the embedded page it acted in; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click",
		map[string]any{"text": "Pay"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clicking Pay must succeed; got: %s", res.ForLLM)

	var pays []browserpages.Record
	require.Eventually(t, func() bool {
		pays = srv.Of("card-pay")
		return len(pays) >= 1
	}, 3*time.Second, 100*time.Millisecond, "the payment POST arrives")
	require.Len(t, pays, 1, "the second site's server received the payment once")
	require.Equal(t, "4111", pays[0].Str("card"),
		"the server received what was typed (S-014.1)")
}

// TestParity_S014_2_SnapshotShowsEmbeddedPagesInPlace: the snapshot shows
// the embedded page's contents in place, under a line with its title and its
// site.
func TestParity_S014_2_SnapshotShowsEmbeddedPagesInPlace(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	res := parityExec(t, registry, "browser_snapshot", map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	title := strings.Index(res.ForLLM, "Payment")
	field := strings.Index(res.ForLLM, "Card number")
	require.GreaterOrEqual(t, title, 0, "the snapshot names the embedded page's title; got: %s", res.ForLLM)
	require.GreaterOrEqual(t, field, 0, "the snapshot shows the field inside it; got: %s", res.ForLLM)
	require.Less(t, title, field,
		"\"Card number\" appears UNDER the \"Payment\" line (in place); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "127.0.0.1",
		"the embedded page's line carries its site; got: %s", res.ForLLM)
}

// TestParity_S014_3_ClickFiveDeep: on /deep the innermost page of the
// five-deep chain is found by text and clicked; the innermost page counted
// one click.
func TestParity_S014_3_ClickFiveDeep(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/deep"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Inner"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"the innermost page of the chain must be found by text; got: %s", res.ForLLM)

	require.Eventually(t, func() bool { return len(srv.Of("inner-click")) >= 1 }, 3*time.Second, 100*time.Millisecond, "the innermost page counted one click")
}

// TestParity_S014_4_FrameNarrowsToPayment: on /checkout?two,
// `text: Pay` with `frame: Payment` clicks ONLY in the payment page; the
// help page's second Pay is not touched.
func TestParity_S014_4_FrameNarrowsToPayment(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	needParam(t, registry, "browser_click", "frame", "FR-014 frame / S-014.4")
	parityNavigate(t, registry, srv.MainURL("/checkout?two"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Pay", "frame": "Payment"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	require.Eventually(t, func() bool { return len(srv.Of("card-pay")) >= 1 }, 3*time.Second, 100*time.Millisecond, "the payment page counted the click")
	require.Empty(t, srv.Of("pay-click"),
		"the help page's Pay must not be clicked on a frame-narrowed call")
}

// TestParity_S014_5_FrameWithoutMatchRefused: `frame: Shipping` names no
// embedded page; the refusal is M-26 with the real list.
func TestParity_S014_5_FrameWithoutMatchRefused(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	needParam(t, registry, "browser_click", "frame", "FR-014 frame / S-014.5")
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Pay", "frame": "Shipping"})
	wantRefusal(t, res, "browser_click",
		`no embedded page matches "Shipping"`,
		"This page has:", // M-26 carries the list of what IS there
		"Payment",        // the real list names the payment page
	)

	require.Empty(t, srv.Of("card-pay"), "nothing was clicked")
}

// TestParity_S014_7_FrameMovedBetweenFindAndClick covers the three forced
// moves of S-014.7: between finding and clicking, the embedded page moves to
// another page of its site, to the third site, or to the main page's own
// site. The click lands in the NEW page's Pay — or is refused with M-53;
// never in the old page, and never "stopped answering".
func TestParity_S014_7_FrameMovedBetweenFindAndClick(t *testing.T) {
	// servePage is the path the fixture records in "page-serve" (with the
	// leading slash — pageSimple and pageHelp record the full path);
	// clickPage is the tag the Pay button puts in its "pay-click" record
	// under the "which" detail (without the slash — 'card2', 'card3', 'help'
	// are hardcoded in the fixture). The detail cannot be named "page": the
	// pages' recording helper overwrites a detail of that name with the
	// page's own path, and the server moves that into the record's Page
	// field — the detail arrived empty and every comparison against it read
	// "". The record's Page field is used alongside the tag, so the
	// row proves twice that a click landed in the NEW page.
	for _, move := range []struct{ flag, servePage, clickPage string }{
		{"frame", "/card2", "card2"}, // another page of its own site
		{"site", "/card3", "card3"},  // the third site
		{"main", "/help", "help"},    // the main page's own site
	} {
		t.Run("moved to "+move.servePage, func(t *testing.T) {
			srv := parityPages(t)
			registry, _ := parityRegistry(t)
			parityNavigate(t, registry, srv.MainURL("/checkout?leave="+move.flag))

			// The frame moves itself ~800 ms after its load; wait until the
			// SERVER has served the new page into the frame. The iframe
			// element's src attribute keeps its original value when the page
			// inside moves itself — reading the src was this test's own
			// mistake. pageSimple and /help record "page-serve" with
			// the page's path (wait for the frame's new content; the server's record IS the
			// proof the new content is in).
			require.Eventually(t, func() bool {
				for _, r := range srv.Of("page-serve") {
					if r.Page == move.servePage {
						return true
					}
				}
				return false
			}, 5*time.Second, 50*time.Millisecond, "the embedded page moved to %s", move.servePage)

			res := parityExec(t, registry, "browser_click",
				map[string]any{"text": "Pay"})

			if res.IsError {
				// M-53 (not found) is the acceptable outcome; M-72 ("was
				// sent, but it is not known whether it arrived") is accepted
				// too, but ONLY if the page's own record shows the click did
				// not land on a wrong element.
				// "Stopped answering" is never acceptable.
				require.NotContains(t, res.ForLLM, "stopped answering",
					"a moved frame must never read as stopped answering; got: %s", res.ForLLM)
				isM53 := strings.Contains(res.ForLLM, "not found")
				isM72 := strings.Contains(res.ForLLM, "was sent, but it is not known whether it arrived")
				require.True(t, isM53 || isM72,
					"the outcome must be the not-found kind (M-53) or the delivery-unknown kind (M-72); got: %s", res.ForLLM)
				if isM53 {
					require.Contains(t, res.ForLLM, "embedded page",
						"M-53 says where was looked; got: %s", res.ForLLM)
				}
				// No wrong element was clicked: the OLD page's Pay never
				// fires, and a pay-click, if one landed despite the unknown
				// delivery, is the NEW page's.
				require.Empty(t, srv.Of("card-pay"),
					"the OLD page must never be clicked after the move")
				for _, c := range srv.Of("pay-click") {
					require.Equal(t, move.clickPage, c.Str("which"),
						"any Pay click that did land was the NEW page's")
					require.Equal(t, move.servePage, c.Page,
						"the record's own page path names the NEW page")
				}
				return
			}

			var clicks []browserpages.Record
			require.Eventually(t, func() bool {
				clicks = srv.Of("pay-click")
				return len(clicks) >= 1
			}, 3*time.Second, 100*time.Millisecond, "the Pay click's record arrives")
			require.Len(t, clicks, 1, "exactly one Pay was clicked")
			require.Equal(t, move.clickPage, clicks[0].Str("which"),
				"the click landed in the NEW page's Pay")
			require.Equal(t, move.servePage, clicks[0].Page,
				"the record's own page path names the NEW page")
			require.Empty(t, srv.Of("card-pay"),
				"the OLD page must never be clicked after the move")
		})
	}
}

// TestParity_S014_8_TwoPaymentFramesRefused: two embedded pages titled
// "Payment"; `frame: Payment` is refused with M-27 listing both addresses.
func TestParity_S014_8_TwoPaymentFramesRefused(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	needParam(t, registry, "browser_click", "frame", "FR-014 frame / S-014.8")
	parityNavigate(t, registry, srv.MainURL("/checkout?pay2"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Pay", "frame": "Payment"})
	wantRefusal(t, res, "browser_click",
		`"Payment" fits 2 embedded pages`,
		"Use a longer part of the title or address",
		// M-27 lists both addresses.
		"/card", "/card2",
	)

	require.Empty(t, srv.Of("card-pay"), "nothing was clicked")
	require.Empty(t, srv.Of("pay-click"), "nothing was clicked")
}

// TestParity_S014_9_PersonTabSurvivesTypeAndStop: the person's tab and its
// "Payment" embedded page stay open after a type, and after a Stop while
// typing; Chrome's list of tabs is unchanged in both.
func TestParity_S014_9_PersonTabSurvivesTypeAndStop(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	tabs := func() []any {
		res := parityExec(t, registry, "browser_list_tabs", map[string]any{})
		require.NotNil(t, res)
		require.False(t, res.IsError, "list_tabs must work; got: %s", res.ForLLM)
		data := decodeJSON(t, res.ForLLM)
		list, _ := data["tabs"].([]any)
		return list
	}
	before := tabs()

	t.Run("type then the turn ends", func(t *testing.T) {
		res := parityExec(t, registry, "browser_type",
			map[string]any{"role": "textbox", "name": "Card number", "text": "4111"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "got: %s", res.ForLLM)

		require.Equal(t, before, tabs(),
			"Chrome's list of tabs is unchanged after the type")
		// The page still answers and still carries the embedded page.
		snap := parityExec(t, registry, "browser_snapshot", map[string]any{})
		require.False(t, snap.IsError, "the tab still answers; got: %s", snap.ForLLM)
		require.Contains(t, snap.ForLLM, "Payment", "the embedded page is still in the tab")
	})

	t.Run("Stop while typing", func(t *testing.T) {
		// The text goes in one key at a time here: the Stop must land in
		// running typing, and text put in at once would be over before the
		// Stop arrives.
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan *tools.ToolResult, 1)
		go func() {
			done <- parityExecCtx(t, registry, "browser_type", ctx,
				map[string]any{"role": "textbox", "name": "Card number",
					"text": strings.Repeat("4111 1111 1111 1111 ", 400), "slowly": true})
		}()
		time.Sleep(300 * time.Millisecond)
		cancel() // the Stop

		select {
		case <-done:
			// Execute returned — the stop does not wedge the call.
		case <-time.After(15 * time.Second):
			t.Fatal("the type call never returned after Stop")
		}

		require.Equal(t, before, tabs(),
			"Chrome's list of tabs is unchanged after the Stop")
		snap := parityExec(t, registry, "browser_snapshot", map[string]any{})
		require.False(t, snap.IsError, "the tab still answers after the Stop; got: %s", snap.ForLLM)
		require.Contains(t, snap.ForLLM, "Payment", "the embedded page is still in the tab")
	})
}

// TestParity_S014_10_ClickAccuracyScaledFrame: on /checkout?small the
// payment frame sits at 80 % size 1,800 px down; a click on "Pay" lands at
// most 1 pixel from the button's middle — scrolled to the top and scrolled
// past "Payment" alike.
func TestParity_S014_10_ClickAccuracyScaledFrame(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scroll bool
	}{
		{"scrolled to the top", false},
		{"scrolled past Payment", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := parityPages(t)
			registry, _ := parityRegistry(t)
			parityNavigate(t, registry, srv.MainURL("/checkout?small"))

			if tc.scroll {
				res := parityExec(t, registry, "browser_evaluate",
					map[string]any{"js": `window.scrollTo(0, 2400); 'scrolled'`})
				require.False(t, res.IsError, "got: %s", res.ForLLM)
			}

			res := parityExec(t, registry, "browser_click",
				map[string]any{"text": "Pay"})
			require.NotNil(t, res)
			require.False(t, res.IsError,
				"a click in the scaled, out-of-view frame must work; got: %s", res.ForLLM)

			var points []browserpages.Record
			require.Eventually(t, func() bool {
				points = srv.Of("pay-point")
				return len(points) >= 1
			}, 3*time.Second, 100*time.Millisecond, "the page's click-point record arrives")
			require.Len(t, points, 1, "the page recorded where the click landed")
			dx := points[0].Num("dx")
			dy := points[0].Num("dy")
			require.LessOrEqual(t, dx, 1.0, "at most 1 pixel from the button's middle (dx)")
			require.GreaterOrEqual(t, dx, -1.0, "at most 1 pixel from the button's middle (dx)")
			require.LessOrEqual(t, dy, 1.0, "at most 1 pixel from the button's middle (dy)")
			require.GreaterOrEqual(t, dy, -1.0, "at most 1 pixel from the button's middle (dy)")
			require.True(t, points[0].Bool("trusted"), "a real click, not a synthetic event")

			require.Eventually(t, func() bool { return len(srv.Of("card-pay")) >= 1 }, 3*time.Second, 100*time.Millisecond, "the payment page counted the click")
		})
	}
}

// TestParity_S014_11_SixtyFramesFiftyLookedInto: /frames?60 — the snapshot
// names 50 different frame numbers and the other 10 as not looked into;
// afterwards none is attached (the tab set is what it was).
//
// The "at most 50 MB more" bound is a measurement, not a behaviour claim a
// tool result can carry; it belongs to the measuring stick (spec §Levels,
// Measurement row) and is noted in REPORT.md.
func TestParity_S014_11_SixtyFramesFiftyLookedInto(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/frames?60"))

	tabsBefore := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, tabsBefore.IsError, "got: %s", tabsBefore.ForLLM)

	res := parityExec(t, registry, "browser_snapshot", map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	nums := map[string]bool{}
	for _, m := range regexp.MustCompile(`Frame (\d+)`).FindAllStringSubmatch(res.ForLLM, -1) {
		nums[m[1]] = true
	}
	require.GreaterOrEqual(t, len(nums), 50,
		"50 different frame numbers are looked into (got %d)", len(nums))

	require.Contains(t, res.ForLLM, "not looked into",
		"the other frames are named as not looked into; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "10", "the ten not looked into are counted")

	// Afterwards none is attached: the tab set is unchanged.
	tabsAfter := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, tabsAfter.IsError, "got: %s", tabsAfter.ForLLM)
	require.Equal(t, decodeJSON(t, tabsBefore.ForLLM)["tabs"], decodeJSON(t, tabsAfter.ForLLM)["tabs"],
		"no target stays attached after the snapshot")
}

// TestParity_S014_12_SilentFrameNamedNotLookedInto: the payment frame is out
// of view and cannot answer in time (forced by the fixture: its document is
// inserted at the page's load and stalls). A click by `role: button,
// name: Nothing` is refused with M-53 within 8 s, naming "Payment" as not
// looked into — never "stopped answering".
func TestParity_S014_12_SilentFrameNamedNotLookedInto(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout?stall&small"))

	start := time.Now()
	res := parityExec(t, registry, "browser_click",
		map[string]any{"role": "button", "name": "Nothing"})
	elapsed := time.Since(start)

	text := refusalOf(t, res)
	require.Contains(t, text, "not found", "the not-found kind (M-53); got: %s", text)
	require.Contains(t, text, "neither in the page nor in its",
		"M-53 says where was looked; got: %s", text)
	require.Contains(t, text, "Payment",
		"the silent frame is named; got: %s", text)
	require.Contains(t, text, "not looked into",
		"the frame is named as NOT LOOKED INTO, not as absent; got: %s", text)
	require.NotContains(t, text, "stopped answering",
		"never \"stopped answering\"; got: %s", text)

	require.LessOrEqual(t, elapsed, 8*time.Second,
		"M-53 must come within 8 s (spec S-014.12); took %s", elapsed)
}

// TestParity_S014_13_CommandLineKeepsFeatures: Chrome's final command line
// keeps every --disable-features value it had before the change — ours and
// the library's — except site-per-process, which is deleted, never
// "corrected".
func TestParity_S014_13_CommandLineKeepsFeatures(t *testing.T) {
	profile := t.TempDir()
	srv := parityPages(t)
	registry, _ := parityRegistryProfile(t, profile)
	parityNavigate(t, registry, srv.MainURL("/a"))

	out, err := exec.Command("ps", "ax", "-o", "command=").CombinedOutput()
	require.NoError(t, err, "ps: %v", err)

	var features string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, profile) || strings.Contains(line, "--type=") {
			continue // only the browser process, not its renderers
		}
		if m := regexp.MustCompile(`--disable-features=(\S+)`).FindStringSubmatch(line); m != nil {
			features = m[1]
		}
	}
	require.NotEmpty(t, features,
		"Chrome's command line carries --disable-features (profile %s)", profile)

	lower := strings.ToLower(features)
	require.NotContains(t, lower, "site-per-process",
		"site-per-process is deleted from --disable-features (never \"corrected\"); got: %s", features)
	// The library's own shipped values stay (chromedp 0.25's allocator
	// default: Translate,BlinkGenPropertyTrees).
	require.Contains(t, features, "Translate", "the library's values stay; got: %s", features)
	require.Contains(t, features, "BlinkGenPropertyTrees", "the library's values stay; got: %s", features)
}

// ---------------------------------------------------------------------------
// S-014.6 — the fixed list of 47 cases: every tool on every place.
//
// "Every one of these tools MUST work the same in the main page, in an
// embedded page of the same site, in one of another site, and in an open
// web component." (spec FR-014). M = main page, S = same-site embedded
// page, O = other-site embedded page, C = open web component. The test
// fails if a case of the list is missing or skipped.
// ---------------------------------------------------------------------------

// parityRec is one expected record: the widget's kind and place letter.
type parityRec struct {
	kind  string
	place string
}

// parityCase is one of the 47: a tool, its locator per place, the
// BLOCKED probes it needs, the records the page must (and only must) have
// afterwards, and any extra check on the result.
type parityCase struct {
	name  string // "<row>-<place>"
	tool  string
	needs []func(t *testing.T, registry *tools.ToolRegistry)
	args  map[string]any
	place string
	want  []parityRec
	// allow records MAY arrive besides the wanted ones without failing the
	// case — timing-dependent side records the page itself sends. They are
	// NOT waited for (the wanted ones are).
	allow []parityRec
	// relaxRecords drops the "nothing else recorded anything" police for
	// the case entirely: the action's own check (from/to, the field's
	// value, …) is the oracle (for the drag cases check that the RIGHT element got
	// the action, not that nothing
	// else was recorded — the pointer hovers its way to the target).
	relaxRecords bool
	check        func(t *testing.T, srv *browserpages.Server, place string, res *tools.ToolResult)
}

func needKey(tool, key, ref string) func(t *testing.T, r *tools.ToolRegistry) {
	return func(t *testing.T, r *tools.ToolRegistry) { needParam(t, r, tool, key, ref) }
}

// findFilePath returns the first string in the JSON value that names an
// existing file — FR-030's "path in the result, in the form read_file
// accepts", read shape-independently.
func findFilePath(v any) string {
	switch x := v.(type) {
	case string:
		if strings.Contains(x, "/") {
			if _, err := os.Stat(x); err == nil {
				return x
			}
		}
	case []any:
		for _, e := range x {
			if p := findFilePath(e); p != "" {
				return p
			}
		}
	case map[string]any:
		for _, e := range x {
			if p := findFilePath(e); p != "" {
				return p
			}
		}
	}
	return ""
}

// TestParity_S014_6_ToolOnEveryPlace runs the spec's fixed list of 47 cases:
// the table of rows in parityS014Rows, each on the four locator places of
// the /everywhere fixture, plus the evaluate-with-frame row. The case list
// is built by parityS014Cases, one case is driven by runS014Case.
func TestParity_S014_6_ToolOnEveryPlace(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)

	catPath := filepath.Join(t.TempDir(), "cat.png")
	require.NoError(t, os.WriteFile(catPath, bytes.Repeat([]byte("x"), 2048), 0o644),
		"the 2048-byte cat.png for the upload cases")

	all := parityS014Cases(registry, catPath)
	require.Len(t, all, 47, "the spec's fixed list of 47 cases — none missing, none extra")

	for _, tc := range all {
		t.Run(tc.name, func(t *testing.T) {
			runS014Case(t, registry, srv, tc)
		})
	}
}

// parityS014Row is one row of the spec's S-014.6 table: the tool, its extra
// BLOCKED probes, the four locator cells, the records the page must record
// (each want entry's place letter is filled in when the list is flattened),
// records that may arrive in addition (an allow entry keeps its OWN place;
// an empty place matches any place), whether the record police is dropped
// for the row, and the row's own check of the result / page state.
type parityS014Row struct {
	name         string
	tool         string
	needs        []func(t *testing.T, r *tools.ToolRegistry)
	locs         map[string]map[string]any
	want         []parityRec
	allow        []parityRec
	relaxRecords bool
	check        func(t *testing.T, srv *browserpages.Server, place string, res *tools.ToolResult)
}

// parityS014Rows is the spec's table, transcribed literally: rows 1–11, each
// against the four locator places of the /everywhere fixture. catPath is the
// file the upload rows upload; getText reads a field's value through
// browser_get_text for the rows' checks.
func parityS014Rows(registry *tools.ToolRegistry, catPath string) []parityS014Row {
	// rows[name] = {tool, needs, locator per place, expected records, check}.
	// The last column of the spec's table, transcribed literally:
	// `s` = `selector`, `t` = `text`, `r` = `role` with `name`.
	loc := func(m, s, o, c map[string]any) map[string]map[string]any {
		return map[string]map[string]any{"M": m, "S": s, "O": o, "C": c}
	}
	textOf := func(place string) string { return "Go " + place }

	getText := func(t *testing.T, place, sel string) string {
		res := parityExec(t, registry, "browser_get_text",
			map[string]any{"selector": sel})
		require.NotNil(t, res)
		require.False(t, res.IsError, "reading %s must succeed; got: %s", sel, res.ForLLM)
		text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
		return strings.TrimSpace(text)
	}

	rows := []parityS014Row{
		{
			name: "click-go", tool: "browser_click",
			locs: loc(map[string]any{"selector": "#go-M"},
				map[string]any{"text": "Go S"},
				map[string]any{"role": "button", "name": "Go O"},
				map[string]any{"selector": "#go-C"}),
			want: []parityRec{{"go-click", "M"}},
		},
		{
			name: "click-drag", tool: "browser_click",
			needs: []func(t *testing.T, r *tools.ToolRegistry){
				needKey("browser_click", "drag_to", "FR-004 drag_to / S-014.6")},
			locs: loc(map[string]any{"text": "Box M", "drag_to": map[string]any{"text": "Go M"}},
				map[string]any{"role": "button", "name": "Box S", "drag_to": map[string]any{"role": "button", "name": "Go S"}},
				map[string]any{"selector": "#box-O", "drag_to": map[string]any{"selector": "#go-O"}},
				map[string]any{"text": "Box C", "drag_to": map[string]any{"text": "Go C"}}),
			want: []parityRec{{"drag", ""}},
			// The drag ALSO records hovers on the way (the pointer has to be
			// over the box to press it and travels to the target). The rule: allow the
			// dragged box's and the target's hovers, and check that the RIGHT element got
			// the action, not that nothing else was recorded. The case's oracle is the drag
			// record below — from=box, to=go —
			// and the record police is dropped for these four cases.
			relaxRecords: true,
			check: func(t *testing.T, srv *browserpages.Server, place string, _ *tools.ToolResult) {
				drags := srv.Of("drag")
				require.NotEmpty(t, drags, "the drop was recorded")
				require.Equal(t, "box", drags[len(drags)-1].Str("from"), "press on Box")
				require.Equal(t, "go", drags[len(drags)-1].Str("to"), "release on Go")
			},
		},
		{
			name: "hover-box", tool: "browser_hover",
			locs: loc(map[string]any{"role": "button", "name": "Box M"},
				map[string]any{"selector": "#box-S"},
				map[string]any{"text": "Box O"},
				map[string]any{"role": "button", "name": "Box C"}),
			want: []parityRec{{"hover", ""}},
		},
		{
			name: "hover-scroll-log", tool: "browser_hover",
			needs: []func(t *testing.T, r *tools.ToolRegistry){
				needKey("browser_hover", "scroll", "FR-007 hover scroll / S-014.6")},
			locs: loc(map[string]any{"selector": "#log-M", "scroll": "bottom"},
				map[string]any{"role": "region", "name": "Log S", "scroll": "bottom"},
				map[string]any{"selector": "#log-O", "scroll": "bottom"},
				map[string]any{"role": "region", "name": "Log C", "scroll": "bottom"}),
			want: []parityRec{{"scroll", ""}},
			check: func(t *testing.T, srv *browserpages.Server, place string, _ *tools.ToolResult) {
				// The box scrolls in steps and the page reports each one, so the
				// first report can come from the way. The newest one counts; the
				// reports can arrive in any order, their seq tells which it is.
				require.Eventually(t, func() bool {
					newest, atEnd := -1.0, false
					for _, r := range srv.Of("scroll") {
						if seq := r.Num("seq"); seq > newest {
							newest, atEnd = seq, r.Bool("atEnd")
						}
					}
					return atEnd
				}, 3*time.Second, 100*time.Millisecond,
					"the box is at its end (hover scroll: bottom)")
			},
		},
		{
			name: "wait-go", tool: "browser_wait",
			locs: loc(map[string]any{"text": "Go M"},
				map[string]any{"role": "button", "name": "Go S"},
				map[string]any{"selector": "#go-O"},
				map[string]any{"text": "Go C"}),
			want: nil,
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				if place == "S" || place == "O" {
					require.Contains(t, res.ForLLM, "Everywhere "+place,
						"`in` names the place; got: %s", res.ForLLM)
				}
				if place == "C" {
					require.Contains(t, strings.ToLower(res.ForLLM), "component",
						"`in` names the component; got: %s", res.ForLLM)
				}
			},
		},
		{
			name: "gettext-go", tool: "browser_get_text",
			locs: loc(map[string]any{"role": "button", "name": "Go M"},
				map[string]any{"selector": "#go-S"},
				map[string]any{"text": "Go O"},
				map[string]any{"role": "button", "name": "Go C"}),
			want: nil,
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
				require.Equal(t, textOf(place), strings.TrimSpace(text),
					"\"Go\" with the letter of the place")
			},
		},
		{
			name: "shot-box", tool: "browser_screenshot",
			needs: []func(t *testing.T, r *tools.ToolRegistry){
				needKey("browser_screenshot", "area", "FR-009 area element / S-014.6")},
			locs: loc(map[string]any{"area": "element", "selector": "#box-M"},
				map[string]any{"area": "element", "text": "Box S"},
				map[string]any{"area": "element", "role": "button", "name": "Box O"},
				map[string]any{"area": "element", "selector": "#box-C"}),
			want: nil,
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				// The shot result's JSON is followed by the general tool
				// layer's media note line — decode the FIRST JSON value.
				data := decodeFirstJSON(t, res.ForLLM)
				path := findFilePath(data)
				require.NotEmpty(t, path,
					"FR-030: the result carries the file's path; got: %s", res.ForLLM)
				f, err := os.Open(path)
				require.NoError(t, err, "the picture is on disk at the named path")
				defer f.Close()
				img, _, err := image.Decode(f)
				require.NoError(t, err, "the picture decodes")
				spec := browserpages.PlaceBoxSpec[place]
				require.InDelta(t, float64(spec.W), img.Bounds().Dx(), 1.5,
					"the picture has the box's width (place %s)", place)
				require.InDelta(t, float64(spec.H), img.Bounds().Dy(), 1.5,
					"the picture has the box's height (place %s)", place)
				r, g, b, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
				want := hexToRGBTriplet(spec.HexRGB)
				require.InDelta(t, float64(want[0]), float64(r>>8), 12, "box %s centre colour R", place)
				require.InDelta(t, float64(want[1]), float64(g>>8), 12, "box %s centre colour G", place)
				require.InDelta(t, float64(want[2]), float64(b>>8), 12, "box %s centre colour B", place)
			},
		},
		{
			name: "presskey-field", tool: "browser_press_key",
			locs: loc(map[string]any{"key": "x", "text": "Field M"},
				map[string]any{"key": "x", "role": "textbox", "name": "Field S"},
				map[string]any{"key": "x", "selector": "#field-O"},
				map[string]any{"key": "x", "text": "Field C"}),
			want: []parityRec{{"input", ""}},
			check: func(t *testing.T, _ *browserpages.Server, place string, _ *tools.ToolResult) {
				require.Equal(t, "x", getText(t, place, "#field-"+place),
					"the field contains x")
			},
		},
		{
			name: "select-two", tool: "browser_select_option",
			locs: loc(map[string]any{"role": "combobox", "name": "List M", "label": "Two"},
				map[string]any{"selector": "#list-S", "label": "Two"},
				map[string]any{"text": "List O", "label": "Two"},
				map[string]any{"role": "combobox", "name": "List C", "label": "Two"}),
			want: []parityRec{{"change", ""}},
			check: func(t *testing.T, srv *browserpages.Server, place string, _ *tools.ToolResult) {
				changes := waitS014Record(t, srv, "change", "the page's change record arrives")
				require.Equal(t, "Two", changes[len(changes)-1].Str("value"))
			},
		},
		{
			name: "upload-file", tool: "browser_upload_file",
			needs: []func(t *testing.T, r *tools.ToolRegistry){
				func(t *testing.T, r *tools.ToolRegistry) {
					needTool(t, r, "browser_upload_file", "FR-001 / S-014.6 (held back by #659)")
				}},
			locs: loc(map[string]any{"selector": "#file-M", "path": catPath},
				map[string]any{"text": "File S", "path": catPath},
				map[string]any{"role": "button", "name": "File O", "path": catPath},
				map[string]any{"selector": "#file-C", "path": catPath}),
			want: []parityRec{{"file-chosen", ""}},
			// The page itself sends every chosen file, so besides
			// `file-chosen` it records `upload-received` — timing-dependent,
			// seen in S and possible in M and C the same way. Allowed, never waited for.
			allow: []parityRec{{"upload-received", ""}},
			check: func(t *testing.T, srv *browserpages.Server, place string, _ *tools.ToolResult) {
				waitS014Record(t, srv, "file-chosen", "the page's file-chosen record arrives")
				require.Equal(t, "cat.png 2048", getText(t, place, "#picked-"+place),
					"the page shows \"cat.png 2048\"")
			},
		},
		{
			name: "type-field", tool: "browser_type",
			locs: loc(map[string]any{"selector": "#field-M", "text": "abc"},
				map[string]any{"role": "textbox", "name": "Field S", "text": "abc"},
				map[string]any{"selector": "#field-O", "text": "abc"},
				map[string]any{"role": "textbox", "name": "Field C", "text": "abc"}),
			want: []parityRec{{"input", ""}},
			check: func(t *testing.T, srv *browserpages.Server, place string, _ *tools.ToolResult) {
				inputs := waitS014Record(t, srv, "input", "the page's input record arrives")
				require.Equal(t, "abc", inputs[len(inputs)-1].Str("value"),
					"the last input record carries the full text")
				require.Equal(t, "abc", getText(t, place, "#field-"+place),
					"the field contains abc")
			},
		},
	}
	return rows
}

// parityS014Cases builds the flat case list in the spec's order: rows 1–11
// row by row, place by place, then row 12 — evaluate `document.title` with
// `frame` — M, S and O only. The expected records carry the case's own place
// letter. The fixed count of the list is asserted by the caller.
func parityS014Cases(registry *tools.ToolRegistry, catPath string) []parityCase {
	// The places in the spec's column order, and the four locators of each
	// row: M = selector, text, role+name per the spec's cell.
	places := []string{"M", "S", "O", "C"}
	rows := parityS014Rows(registry, catPath)

	all := make([]parityCase, 0, len(places)*len(rows)+3)
	for _, rw := range rows {
		for _, place := range places {
			args := map[string]any{}
			for k, v := range rw.locs[place] {
				args[k] = v
			}
			want := make([]parityRec, len(rw.want))
			for i, w := range rw.want {
				want[i] = parityRec{kind: w.kind, place: place}
			}
			// An allow entry keeps its OWN place letter — an empty place
			// matches any place. The upload's `upload-received` is a
			// SERVER-side record (the upload target posts it) and carries no
			// place detail at all, so rewriting its allow entry to the
			// case's letter demanded a place the record never has and every
			// place's upload case failed (S-014.6 upload-file-S).
			allow := make([]parityRec, len(rw.allow))
			copy(allow, rw.allow)
			all = append(all, parityCase{
				name: rw.name + "-" + place, tool: rw.tool, needs: rw.needs,
				args: args, place: place, want: want, allow: allow,
				relaxRecords: rw.relaxRecords, check: rw.check,
			})
		}
	}

	// Row 12 of the table: evaluate `document.title` with `frame` — M, S and
	// O only.
	evalNeeds := []func(t *testing.T, r *tools.ToolRegistry){
		needKey("browser_evaluate", "frame", "FR-014 frame / S-014.6")}
	all = append(all,
		parityCase{name: "eval-title-M", tool: "browser_evaluate", needs: evalNeeds,
			args:  map[string]any{"js": "document.title", "frame": "top"},
			place: "M",
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				require.Equal(t, "Everywhere M", decodeJSON(t, res.ForLLM)["result"],
					"title of that page")
			}},
		parityCase{name: "eval-title-S", tool: "browser_evaluate", needs: evalNeeds,
			args:  map[string]any{"js": "document.title", "frame": "Everywhere S"},
			place: "S",
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				require.Equal(t, "Everywhere S", decodeJSON(t, res.ForLLM)["result"],
					"title of that page")
			}},
		parityCase{name: "eval-title-O", tool: "browser_evaluate", needs: evalNeeds,
			args:  map[string]any{"js": "document.title", "frame": "Everywhere O"},
			place: "O",
			check: func(t *testing.T, _ *browserpages.Server, place string, res *tools.ToolResult) {
				require.Equal(t, "Everywhere O", decodeJSON(t, res.ForLLM)["result"],
					"title of that page")
			}},
	)

	return all
}

// waitS014Record waits (up to 3 s) for the page's next record of one kind —
// the shared shape of the scroll / change / file-chosen / input checks: the
// page sends its record with a request that lands a moment after the tool
// returns.
func waitS014Record(t *testing.T, srv *browserpages.Server, kind, why string) []browserpages.Record {
	var recs []browserpages.Record
	require.Eventually(t, func() bool {
		recs = srv.Of(kind)
		return len(recs) >= 1
	}, 3*time.Second, 100*time.Millisecond, why)
	return recs
}

// waitS014Wanted waits (up to 3 s) until every record the case expects
// (kind + place) has arrived, and returns what the page recorded by then.
// The page sends its records with a request that lands a moment after the
// tool returns; wait for the WANTED records before judging what else
// arrived, or a case sees its predecessor's records.
func waitS014Wanted(t *testing.T, srv *browserpages.Server, tc parityCase) []browserpages.Record {
	var recs []browserpages.Record
	require.Eventually(t, func() bool {
		recs = srv.Records()
		for _, w := range tc.want {
			found := false
			for _, r := range recs {
				if r.Kind == w.kind && r.Str("place") == w.place {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}, 3*time.Second, 100*time.Millisecond, "%s: the page records what the tool did", tc.name)
	return recs
}

// forbidS014Extra is the record police: "nothing else on the page recorded
// anything" — every record must be one the case expects (kind + place) or
// one the case explicitly allows.
func forbidS014Extra(t *testing.T, tc parityCase, recs []browserpages.Record) {
	if len(tc.want) == 0 && !tc.relaxRecords && len(tc.allow) == 0 {
		require.Empty(t, recs, "%s: nothing else recorded anything; got %v", tc.name, recs)
	}
	if tc.relaxRecords {
		// The case's own check is the oracle (e.g. the drag's from/to);
		// extra records on the way are not policed.
		return
	}
	for _, r := range recs {
		matched := false
		for _, w := range append(append([]parityRec{}, tc.want...), tc.allow...) {
			// An allow entry with an empty place matches any place (the
			// server-side records carry no place detail); want entries are
			// always stamped with the case's place, so they stay strict.
			if r.Kind == w.kind && (w.place == "" || r.Str("place") == w.place) {
				matched = true
				break
			}
		}
		require.True(t, matched,
			"%s: nothing else on the page recorded anything; got %s/%s",
			tc.name, r.Kind, r.Str("place"))
	}
}

// runS014Case drives one case of the fixed list: a fresh page per case
// ("nothing else on the page recorded anything" must hold against an empty
// record), the case's BLOCKED probes, the tool call, the case's own check,
// then the record police.
func runS014Case(t *testing.T, registry *tools.ToolRegistry, srv *browserpages.Server, tc parityCase) {
	// A fresh page per case: "nothing else on the page recorded
	// anything" must hold against an empty record.
	srv.Reset()
	parityNavigate(t, registry, srv.MainURL("/everywhere"))

	for _, need := range tc.needs {
		need(t, registry)
	}

	res := parityExec(t, registry, tc.tool, tc.args)
	require.NotNil(t, res)
	require.False(t, res.IsError, "%s must succeed; got: %s", tc.name, res.ForLLM)
	if tc.check != nil {
		tc.check(t, srv, tc.place, res)
	}

	recs := waitS014Wanted(t, srv, tc)
	forbidS014Extra(t, tc, recs)
}

// hexToRGBTriplet renders "#rrggbb" as 8-bit channels for pixel compares.
func hexToRGBTriplet(hex string) [3]int {
	var r, g, b int
	fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b)
	return [3]int{r, g, b}
}
