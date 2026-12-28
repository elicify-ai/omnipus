// text_selector.go — locating an element by its visible words.
//
// Agents can use text selectors such as button:has-text("Confirm").
// A browser rejects them as CSS, so the ending is taken off here and becomes a
// search for text (cssQuery in lookup.go). The other way is the text argument of
// a tool.

package browser

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// textResolvePollInterval is the time between two looks at the page. Elements
// often come later than the page, so a short interval finds them soon; a shorter
// one would only keep the page busy.
const textResolvePollInterval = 150 * time.Millisecond

// maxTextSelectorInputLen is the longest text or selector that is searched for.
const maxTextSelectorInputLen = 2048

// ---------------------------------------------------------------------------
// Pseudo-selector parsing
// ---------------------------------------------------------------------------

// textPseudoStartRe matches the START of any of the three text-pseudo forms.
// Used only to COUNT how many appear in a selector, so a second one is
// rejected with a clear error instead of being silently mis-parsed by
// textPseudoRe's single-pseudo, greedy-capture pattern (7-reviewer finding
// #8: `div:has-text("a"):text-is("b")` previously parsed as prefix="div",
// kind="has-text", needle=`a"):text-is("b` — garbage — because the greedy
// needle capture happily swallowed the second pseudo's literal syntax on its
// way to satisfying the trailing `"\)\s*$` anchor).
var textPseudoStartRe = regexp.MustCompile(`:(?:has-text|text-is|text)\(`)

// textPseudoRe recognizes a TRAILING Playwright-style text pseudo —
// :has-text("…")/:text("…") (substring) or :text-is("…") (exact) — on an
// otherwise-ordinary selector string, accepting either quote style via one
// alternation (7-reviewer finding #12 — collapses what used to be two
// separate regexes, one per quote style, since Go's RE2 engine doesn't
// support backreferences and so can't match "whichever quote opened").
//
// (?s) makes `.` match newlines too, in case an agent's text argument spans
// lines. The prefix capture is non-greedy so it stops at the EARLIEST
// plausible pseudo start; RE2's leftmost-first semantics (see the package
// regexp docs: it returns "the match that a backtracking search would have
// found first") guarantee the overall match is still correct even though
// `(has-text|text-is|text)` are tried in that order — a candidate
// alternative that doesn't lead to a full match is discarded automatically,
// so e.g. "text-is" is never partially matched as "text" leaving "-is(...)"
// unconsumed. FindStringSubmatchIndex (not FindStringSubmatch) is used to
// read the result, because FindStringSubmatch returns "" both for an
// UNMATCHED group (the alternative branch not taken) and for a matched-but-
// EMPTY capture (e.g. :text-is("")) — those two cases must be told apart to
// know which quote-style branch actually fired.
var textPseudoRe = regexp.MustCompile(`(?s)^(.*?):(has-text|text-is|text)\((?:"(.*)"|'(.*)')\)\s*$`)

// parseTextPseudo detects and parses a trailing text pseudo-selector on
// selector. Returns isText=false for a plain CSS selector (no trailing text
// pseudo) — callers keep the existing ByQuery fast path unchanged in that
// case, exactly zero behavior change for every selector written before this
// feature existed.
//
// cssPrefix is everything before the pseudo, trimmed; an empty prefix (e.g.
// bare `:has-text("x")`) becomes "*" (match any element). exact is true only
// for :text-is(...) (exact, normalized-text equality); :has-text(...) and
// :text(...) are both substring matches.
//
// Returns a non-nil err — cssPrefix/needle/exact/isText all zero-valued —
// when selector carries TWO OR MORE text pseudos chained together (7-reviewer
// finding #8): that shape is rejected outright rather than silently
// mis-parsed.
func parseTextPseudo(selector string) (cssPrefix, needle string, exact, isText bool, err error) {
	trimmed := strings.TrimRight(selector, " \t\r\n")

	if len(textPseudoStartRe.FindAllStringIndex(trimmed, 2)) > 1 {
		return "", "", false, false, fmt.Errorf("chained text pseudos are not supported — use one")
	}

	idx := textPseudoRe.FindStringSubmatchIndex(trimmed)
	if idx == nil {
		return "", "", false, false, nil
	}

	prefix := strings.TrimSpace(trimmed[idx[2]:idx[3]])
	if prefix == "" {
		prefix = "*"
	}
	pseudoKind := trimmed[idx[4]:idx[5]]

	var text string
	if idx[6] != -1 {
		// Double-quoted branch participated: `"(.*)"`.
		text = trimmed[idx[6]:idx[7]]
	} else {
		// Single-quoted branch participated: `'(.*)'`.
		text = trimmed[idx[8]:idx[9]]
	}

	return prefix, text, pseudoKind == "text-is", true, nil
}

// displayLocator names the element in a message or a result the way the agent
// wrote it: the selector, else the text, else role and name.
func displayLocator(loc Locator) string {
	if loc.Selector != "" {
		return loc.Selector
	}
	if loc.Text != "" {
		return loc.Text
	}
	return displayRoleName(loc)
}
