package browser

// parity_s015_matches_test.go — FR-015 (row 15) "Several matches", scenarios
// S-015.1 to S-015.6.
//
// Spec oracle (docs/internal/specs/browser-agent-parity-spec.md, FR-015):
// "a tool that acts on one element MUST refuse when more than one visible
// element matches, do nothing, and list the matches (M-29): number, role,
// name, nearby text, embedded page; at most 10, then the count. `index` MUST
// then pick one, for every kind of locator."
//
// RED note: today's rule is "the first of several matches wins" — the spec's
// "Existing tests that change" table calls that rule replaced. So these
// tests fail today by ACTING where the spec demands a refusal (S-015.1: a
// row is deleted; S-015.3: a Pay is clicked), which is exactly the wrong
// implementation this group exists to catch.
//
// M-29: `<n> elements match <locator>, nothing was done: <numbered list>.
// Add index, or narrow the locator.`
// M-60: `index <n> does not exist: <n> elements match, 0 to <n> are
// possible.`

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S015_1_RefusesSeveralMatches: on /delete both `text: Delete`
// and `selector: button.del` match three visible buttons; the click must be
// refused with M-29 both times, listing Anna, Ben and Cleo, and nothing is
// deleted.
func TestParity_S015_1_RefusesSeveralMatches(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/delete"))

	// First refusal: by text.
	res := parityExec(t, registry, "browser_click", map[string]any{"text": "Delete"})
	wantRefusal(t, res, "browser_click",
		"3 elements match", "nothing was done", "Anna", "Ben", "Cleo",
		"Add index, or narrow the locator")

	// Second refusal: by selector — same three visible matches (Dave's row is
	// display:none, invisible, so never counted).
	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "button.del"})
	wantRefusal(t, res, "browser_click",
		"3 elements match", "nothing was done", "Anna", "Ben", "Cleo")

	// Nothing was deleted: the server saw no deletion POST at all.
	require.Empty(t, srv.Of("delete"),
		"a refusal must not delete anything; the server recorded: %v", srv.Of("delete"))
}

// TestParity_S015_2_IndexPicksOneMatch: with the page opened anew each time,
// `index` picks exactly one of the three matches for every kind of locator —
// text:Delete index 1 → Ben, selector:button.del index 1 → Ben, role button
// name Delete index 2 → Cleo (0-based, document order).
func TestParity_S015_2_IndexPicksOneMatch(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	cases := []struct {
		name    string
		args    map[string]any
		wantWho string
	}{
		{"text Delete, index 1", map[string]any{"text": "Delete", "index": 1}, "Ben"},
		{"selector button.del, index 1", map[string]any{"selector": "button.del", "index": 1}, "Ben"},
		{"role button name Delete, index 2", map[string]any{"role": "button", "name": "Delete", "index": 2}, "Cleo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// "opened anew each time": a fresh page with an empty record.
			srv.Reset()
			parityNavigate(t, registry, srv.MainURL("/delete"))

			res := parityExec(t, registry, "browser_click", tc.args)
			require.NotNil(t, res)
			require.False(t, res.IsError, "index %v must pick one match; got refusal: %s",
				tc.args["index"], res.ForLLM)

			var deletes []browserpages.Record
			require.Eventually(t, func() bool {
				deletes = srv.Of("delete")
				return len(deletes) >= 1
			}, 3*time.Second, 100*time.Millisecond, "the page's delete record arrives")
			require.Len(t, deletes, 1, "exactly one deletion must have happened")
			require.Equal(t, tc.wantWho, deletes[0].Str("who"),
				"index %v must pick %s (0-based, document order)", tc.args["index"], tc.wantWho)
		})
	}
}

// TestParity_S015_3_RefusalNamesEmbeddedPages: on /checkout?two `text: Pay`
// matches a button in EACH embedded page; the refusal's list must name the
// embedded page of each match — "Payment" and "Help" — and no Pay may be
// clicked.
func TestParity_S015_3_RefusalNamesEmbeddedPages(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout?two"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Pay"})
	text := refusalOf(t, res)
	require.True(t, strings.HasPrefix(text, "browser_click:"),
		"the refusal must start with the tool's name (spec §Messages); got: %s", text)
	require.Contains(t, text, "2 elements match")
	require.Contains(t, text, "nothing was done")
	// The list names each match's embedded page (FR-015: number, role, name,
	// nearby text, embedded page).
	require.Contains(t, text, "Payment", "the refusal must name the Payment embedded page; got: %s", text)
	require.Contains(t, text, "Help", "the refusal must name the Help embedded page; got: %s", text)

	// Nothing was clicked in either embedded page.
	require.Empty(t, srv.Of("card-pay"), "no payment must have been made")
	require.Empty(t, srv.Of("pay-click"), "no Pay button may be clicked on a refusal")
}

// TestParity_S015_4_GetTextNumbersAllMatches: browser_get_text does not
// refuse on several matches — it returns the text of ALL of them, numbered
// (FR-015). On /delete, selector .name reads Anna, Ben, Cleo as three
// numbered texts.
func TestParity_S015_4_GetTextNumbersAllMatches(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/delete"))

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": ".name"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading several matches must succeed; got: %s", res.ForLLM)

	text := res.ForLLM
	for _, name := range []string{"Anna", "Ben", "Cleo"} {
		require.Contains(t, text, name, "all three matches must be returned; got: %s", text)
	}
	// In document order.
	a, b, c := strings.Index(text, "Anna"), strings.Index(text, "Ben"), strings.Index(text, "Cleo")
	require.Greater(t, b, a, "matches must be numbered in document order")
	require.Greater(t, c, b, "matches must be numbered in document order")
	// "Three numbered texts": each carries its number.
	require.Contains(t, text, "1", "matches are numbered (FR-015); got: %s", text)
	require.Contains(t, text, "2", "matches are numbered (FR-015); got: %s", text)
	require.Contains(t, text, "3", "matches are numbered (FR-015); got: %s", text)
}

// TestParity_S015_5_IndexOutOfRangeRefused: `text: Delete`, `index: 7` must
// be refused with M-60 — `index 7 does not exist: 3 elements match, 0 to 2
// are possible.` — and delete nothing.
func TestParity_S015_5_IndexOutOfRangeRefused(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/delete"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Delete", "index": 7})
	wantRefusal(t, res, "browser_click",
		"index 7 does not exist", "3 elements match", "0 to 2 are possible")

	require.Empty(t, srv.Of("delete"), "an out-of-range index must delete nothing")
}

// TestParity_S015_6_TextMatchAmbiguousThenIndex: on /ambiguous,
// `text: the` matches all three elements; the refusal lists all three texts
// and no click is recorded. The same call with `index: 1` clicks exactly
// once, on "the news".
func TestParity_S015_6_TextMatchAmbiguousThenIndex(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/ambiguous"))

	res := parityExec(t, registry, "browser_click", map[string]any{"text": "the"})
	text := refusalOf(t, res)
	require.Contains(t, text, "3 elements match")
	// "with all three texts": the list names every match's own words.
	for _, want := range []string{"The list", "the news", "the end"} {
		require.Contains(t, text, want, "the refusal must list %q; got: %s", want, text)
	}
	require.Empty(t, srv.Of("click"), "a refusal must not click anything")

	res = parityExec(t, registry, "browser_click", map[string]any{"text": "the", "index": 1})
	require.NotNil(t, res)
	require.False(t, res.IsError, "index 1 must pick \"the news\"; got refusal: %s", res.ForLLM)

	var clicks []browserpages.Record
	require.Eventually(t, func() bool {
		clicks = srv.Of("click")
		return len(clicks) >= 1
	}, 3*time.Second, 100*time.Millisecond, "the page's click record arrives")
	require.Len(t, clicks, 1, "exactly one click, on the match index 1 names")
	require.Equal(t, "the news", clicks[0].Str("text"),
		"index 1 (0-based, document order) must be \"the news\"")
}
