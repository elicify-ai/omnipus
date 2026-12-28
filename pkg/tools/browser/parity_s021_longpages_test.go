package browser

// parity_s021_longpages_test.go — FR-021 "Long pages" acceptance tests (spec
// §FR-021, scenarios S-021.1 to S-021.6).
//
// Oracles come from the spec's scenario table:
//   S-021.1  get_text find:"invoice 1042" on /rows → one place, in row 4,321,
//            with position and surroundings
//   S-021.2  get_text again and again with `from` until the end → all parts
//            together equal the page's text exactly
//   S-021.3  snapshot find:"Invoice 1042" → the line with its table and row
//            above it (no time bound: the speed requirement changed, FR-038)
//   S-021.4  get_text find:"zebra" → M-33
//   S-021.5  the page shrank to 100 characters; get_text from:64000 → M-59
//   S-021.6  a page of 64,010 characters with emoji around position 64,000;
//            get_text; then from:64000; the same with snapshot → both parts
//            together equal the text; total counts code points; no broken
//            sign
//
// M-33: "\"<words>\" does not occur. The text has <total> characters."
// M-59: "position <n> does not exist: the text has
// <total> characters. If the page has changed, read it again from the
// start."
//
// `find` and `from` are NEW browser_get_text/browser_snapshot arguments; the
// rows die loudly with BLOCKED naming FR-021 until they exist — never a skip.

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityPageText reads a page's whole text through browser_evaluate in
// 50,000-code-point chunks (browser_evaluate truncates at 64,000 — S-029),
// giving the ground truth the paged-read oracles compare against. The page
// itself is the spec's oracle: the "Test pages" table fixes what each page
// serves, and the fixture checks (pages_serve_check_test.go) prove the page
// serves what the spec says.
func parityPageText(t *testing.T, registry *tools.ToolRegistry) string {
	t.Helper()
	var b strings.Builder
	for at := 0; ; at += 50000 {
		res := parityExec(t, registry, "browser_evaluate",
			map[string]any{"js": "document.body.innerText.slice(" + strconv.Itoa(at) + ", " + strconv.Itoa(at+50000) + ")"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "evaluating chunk at %d must succeed; got: %s", at, res.ForLLM)
		chunk, _ := decodeJSON(t, res.ForLLM)["result"].(string)
		if chunk == "" {
			break
		}
		b.WriteString(chunk)
	}
	return b.String()
}

// TestParity_S021_1_FindOnePlace_PositionAndSurroundings: find "invoice
// 1042" (case-insensitive) on /rows names the ONE place, row 4,321, with a
// position and the surrounding rows (spec S-021.1).
func TestParity_S021_1_FindOnePlace_PositionAndSurroundings(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	needParam(t, registry, "browser_get_text", "find", "FR-021/S-021.1")
	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"find": "invoice 1042"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "finding the invoice must succeed; got: %s", res.ForLLM)

	// One place: "Invoice 1042" occurs exactly once on the page and the
	// result reports exactly one match.
	require.Equal(t, 1, strings.Count(strings.ToLower(res.ForLLM), "invoice 1042"),
		"the result names exactly the one place; got: %s", res.ForLLM)
	// Position and surroundings: the found row's own text is just
	// "Invoice 1042" — its number is nowhere in that text — so the row is
	// named by its two neighbours: row 4320 directly before it and row 4322
	// directly after it. Together they place the line in
	// row 4,321 (spec S-021.1).
	require.Contains(t, res.ForLLM, "4320", "the result shows the row before (spec S-021.1)")
	require.Contains(t, res.ForLLM, "4322", "the result shows the row after (spec S-021.1)")
}

// TestParity_S021_2_PagedRead_PartsTogetherEqualTheText: get_text with
// `from` again and again until the end — all parts together equal the page's
// text exactly (spec S-021.2). The page's own text, read through
// browser_evaluate in sub-64,000 chunks, is the ground truth.
func TestParity_S021_2_PagedRead_PartsTogetherEqualTheText(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	needParam(t, registry, "browser_get_text", "from", "FR-021/S-021.2")

	want := parityPageText(t, registry)
	require.NotEmpty(t, want, "the page has text to read")

	// The paged read: from:0, then the position the answer names ("go on
	// with from: n"), until an answer names none — the end (never ask past the end;
	// a bigger position is refused). Each part is
	// at most 64,000 code points and starts exactly where the walk stands:
	// no gap and no character twice (spec FR-021).
	var got strings.Builder
	spanRe := regexp.MustCompile(`characters (\d+) to (\d+) of (\d+)`)
	goOnRe := regexp.MustCompile(`go on with from: (\d+)`)
	at := 0
	for {
		res := parityExec(t, registry, "browser_get_text",
			map[string]any{"selector": "body", "from": at})
		require.NotNil(t, res)
		require.False(t, res.IsError, "reading from %d must succeed; got: %s", at, res.ForLLM)
		m := decodeJSON(t, res.ForLLM)
		partName, _ := m["part"].(string)
		part, _ := m["text"].(string)
		require.LessOrEqual(t, len([]rune(part)), 64000,
			"each part is at most 64,000 code points (spec FR-021)")

		span := spanRe.FindStringSubmatch(partName)
		require.NotNil(t, span,
			"a cut answer says which part it is; got: %q", partName)
		require.Equal(t, strconv.Itoa(at), span[1],
			"the part starts at the walked position — no gap, no character twice")

		got.WriteString(part)
		goOn := goOnRe.FindStringSubmatch(partName)
		if goOn == nil {
			break // the answer names no position to go on from: the end
		}
		next, err := strconv.Atoi(goOn[1])
		require.NoError(t, err)
		require.Greater(t, next, at, "the walk moves forward")
		at = next
	}

	require.Equal(t, want, got.String(),
		"all parts together equal the page's text exactly (spec S-021.2)")
}

// TestParity_S021_3_SnapshotFind_LineWithContext: snapshot find:"Invoice
// 1042" carries the line with its parents in the outline — its own row and
// its table, below the page's root (spec S-021.3 as changed: the line with
// its parents; the neighbouring rows are not part of the row).
func TestParity_S021_3_SnapshotFind_LineWithContext(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	needParam(t, registry, "browser_snapshot", "find", "FR-021/S-021.3")
	// The row carries no time bound any more: the speed requirement for long
	// pages changed to a comparison against the other tool's whole
	// description, measured outside the ordinary rounds (FR-038). The
	// content check below stays complete.
	res := parityExec(t, registry, "browser_snapshot",
		map[string]any{"find": "Invoice 1042"})

	require.NotNil(t, res)
	require.False(t, res.IsError, "the snapshot must succeed; got: %s", res.ForLLM)

	// The context is the found line TOGETHER WITH ITS PARENTS, in outline
	// order: the cell's line, the row above it, the table above that, the
	// page's root above that. The order is the contract — a bag of
	// unrelated lines would satisfy a plain "contains" and not the row.
	ctxAt := strings.Index(res.ForLLM, "position")
	require.GreaterOrEqual(t, ctxAt, 0, "the answer names the line's position; got: %s", res.ForLLM)
	ctx := res.ForLLM[ctxAt:]
	cell := strings.Index(ctx, `cell "Invoice 1042"`)
	require.GreaterOrEqual(t, cell, 0, "the found line is named with its kind and text; got: %s", ctx)
	row := strings.LastIndex(ctx[:cell], "row")
	require.GreaterOrEqual(t, row, 0, "the found line's own row is in the context (spec S-021.3); got: %s", ctx)
	table := strings.LastIndex(ctx[:row], "table")
	require.GreaterOrEqual(t, table, 0, "the row's table is in the context (spec S-021.3); got: %s", ctx)
	root := strings.LastIndex(ctx[:table], "RootWebArea")
	require.GreaterOrEqual(t, root, 0, "the outline runs up to the page's root (spec S-021.3); got: %s", ctx)
}

// TestParity_S021_4_FindNothing_M33: "zebra" does not occur — refused with
// M-33 naming the search and the text's size (spec S-021.4).
func TestParity_S021_4_FindNothing_M33(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	needParam(t, registry, "browser_get_text", "find", "FR-021/S-021.4")
	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"find": "zebra"})
	wantRefusal(t, res, "browser_get_text",
		`"zebra" does not occur`, "The text has")
}

// TestParity_S021_5_PageShrank_PositionNoLongerExists: the page shrinks its
// own text to 100 code points in the live document (?decay=2); a follow-up
// get_text from:64000 is refused with M-59 (spec S-021.5). A21 (SPEC-
// ADDITIONS) gives M-59 a new text, expected word for word: "position <n>
// does not exist: the text has <total> characters. If the page has changed,
// read it again from the start." — the old words ("the page has changed: it
// now has", "no longer exists") go. RED until the product says the new text.
func TestParity_S021_5_PageShrank_PositionNoLongerExists(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/longtext?n=64010&decay=2"))

	needParam(t, registry, "browser_get_text", "from", "FR-021/S-021.5")

	// The shrink is a live-document change the page records; wait for it.
	require.Eventually(t, func() bool {
		return len(srv.Of("shrunk")) > 0
	}, 6*time.Second, 200*time.Millisecond, "the page shrinks after two seconds")

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"from": 64000})
	require.NotNil(t, res)
	require.True(t, res.IsError, "a position past the end is refused (spec S-021.5); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "position 64000 does not exist",
		"M-59 names the position (A21 wording, spec S-021.5); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the text has 100 characters",
		"M-59 names the text's size (A21 wording); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "If the page has changed, read it again from the start.",
		"M-59's closing sentence (A21 wording); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "no longer exists", "A21 retires the old wording")
	require.NotContains(t, res.ForLLM, "the page has changed: it now has", "A21 retires the old wording")
}

// TestParity_S021_6_EmojiBoundary_PartsEqual_NoBrokenSign: the 64,010-code
// point page; the first read and the from:64000 read together equal the
// constructed text exactly; total counts code points; no broken sign (spec
// S-021.6).
func TestParity_S021_6_EmojiBoundary_PartsEqual_NoBrokenSign(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/longtext?n=64010"))

	needParam(t, registry, "browser_get_text", "from", "FR-021/S-021.6")

	// Ground truth: the page's whole text, evaluated in chunks (the fixture
	// check TestPages_LongText_ExactConstruction proves the page serves the
	// spec's 64,010-code-point construction with the emoji straddling the
	// body's position 64,000).
	want := parityPageText(t, registry)
	require.Contains(t, want, "🇩🇪", "the flag is on the page")
	require.Contains(t, want, "👨‍👩", "the ZWJ family is on the page")

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "body"})
	require.False(t, res.IsError, "the first read must succeed; got: %s", res.ForLLM)
	first := decodeJSON(t, res.ForLLM)
	part1, _ := first["text"].(string)
	require.Equal(t, float64(len([]rune(want))), first["total"],
		"total counts code points, not bytes (spec S-021.6)")
	require.Equal(t, 64000, len([]rune(part1)), "the first part carries exactly 64,000 code points")

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"from": 64000})
	require.False(t, res.IsError, "the continuation read must succeed; got: %s", res.ForLLM)
	text2, _ := decodeJSON(t, res.ForLLM)["text"].(string)

	// Both parts together equal the page's text exactly — the emoji at the
	// boundary must come through unbroken in whichever part holds it.
	joined := part1 + text2
	require.Equal(t, want, joined, "both parts together equal the page's text (spec S-021.6)")
	require.Contains(t, joined, "🇩🇪", "the flag survives unbroken")
	require.Contains(t, joined, "👨‍👩", "the ZWJ family survives unbroken")
	require.False(t, hasUnpairedSurrogate(joined), "no broken sign: no unpaired surrogates")

	// The same with snapshot: the find-less paged snapshot carries the same
	// text parts.
	needParam(t, registry, "browser_snapshot", "from", "FR-021/S-021.6")
	res = parityExec(t, registry, "browser_snapshot",
		map[string]any{"from": 64000})
	require.False(t, res.IsError, "the snapshot continuation must succeed; got: %s", res.ForLLM)
}

// hasUnpairedSurrogate reports whether s holds a UTF-16 surrogate code point
// without its pair — a broken sign.
func hasUnpairedSurrogate(s string) bool {
	for _, r := range s {
		if (r >= 0xD800 && r <= 0xDBFF) || (r >= 0xDC00 && r <= 0xDFFF) {
			return true
		}
	}
	return false
}
