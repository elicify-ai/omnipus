// Unit tests for the text-selector primitives — parseTextPseudo and cssQuery.
// These exercise the parsing/query logic without a live browser (see
// text_selector_e2e_test.go for the real-Chromium resolution tests; the old
// buildTextSelectorScript/tokenFromMarkerSelector tests are gone with the
// functions they pinned).
//
// Root cause under test: agents write Playwright-style selectors like
// button:has-text("Confirm") that chromedp.CSS (standard CSS
// querySelector) rejects outright. parseTextPseudo must recognize that shape
// and split it into a CSS scope + text needle + exactness so
// resolveTextTarget can match by visible text instead.

package browser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// parseTextPseudo
// ---------------------------------------------------------------------------

func TestParseTextPseudo(t *testing.T) {
	tests := []struct {
		name          string
		selector      string
		wantCSSPrefix string
		wantNeedle    string
		wantExact     bool
		wantIsText    bool
		wantErr       bool
	}{
		{
			name:          "has-text double quotes",
			selector:      `button:has-text("Book")`,
			wantCSSPrefix: "button",
			wantNeedle:    "Book",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "text-is double quotes — exact",
			selector:      `a:text-is("14")`,
			wantCSSPrefix: "a",
			wantNeedle:    "14",
			wantExact:     true,
			wantIsText:    true,
		},
		{
			name:          "text substring (no -is)",
			selector:      `td:text("14")`,
			wantCSSPrefix: "td",
			wantNeedle:    "14",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "empty prefix defaults to wildcard",
			selector:      `:has-text("x")`,
			wantCSSPrefix: "*",
			wantNeedle:    "x",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "single quotes",
			selector:      `a:has-text('Book a call')`,
			wantCSSPrefix: "a",
			wantNeedle:    "Book a call",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "single quotes exact",
			selector:      `a:text-is('14')`,
			wantCSSPrefix: "a",
			wantNeedle:    "14",
			wantExact:     true,
			wantIsText:    true,
		},
		{
			name:       "plain CSS — no pseudo — unchanged",
			selector:   `button.btn-primary`,
			wantIsText: false,
		},
		{
			name:       "plain CSS with id",
			selector:   `#submit-button`,
			wantIsText: false,
		},
		{
			name:       "plain CSS with unrelated pseudo-class",
			selector:   `li:nth-child(2)`,
			wantIsText: false,
		},
		{
			name:          "text with spaces and punctuation",
			selector:      `a:has-text("Pick a 30-min slot!")`,
			wantCSSPrefix: "a",
			wantNeedle:    "Pick a 30-min slot!",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "trailing whitespace after pseudo",
			selector:      `button:has-text("Confirm")   `,
			wantCSSPrefix: "button",
			wantNeedle:    "Confirm",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:          "compound css prefix preserved",
			selector:      `div.modal button.btn-primary:has-text("Confirm")`,
			wantCSSPrefix: `div.modal button.btn-primary`,
			wantNeedle:    "Confirm",
			wantExact:     false,
			wantIsText:    true,
		},
		{
			name:       "empty selector",
			selector:   "",
			wantIsText: false,
		},
		{
			name:          "text-is with empty text",
			selector:      `a:text-is("")`,
			wantCSSPrefix: "a",
			wantNeedle:    "",
			wantExact:     true,
			wantIsText:    true,
		},
		// --- 7-reviewer finding #8: chained text pseudos ---
		{
			name:     "chained pseudos — has-text then text-is — rejected",
			selector: `div:has-text("a"):text-is("b")`,
			wantErr:  true,
		},
		{
			name:     "chained pseudos — two has-text — rejected",
			selector: `div:has-text("a"):has-text("b")`,
			wantErr:  true,
		},
		{
			name:     "chained pseudos — mixed quote styles — rejected",
			selector: `div:has-text("a"):text-is('b')`,
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cssPrefix, needle, exact, isText, err := parseTextPseudo(tc.selector)
			if tc.wantErr {
				require.Error(t, err, "expected chained-pseudo error for %q", tc.selector)
				assert.Contains(t, err.Error(), "chained text pseudos are not supported")
				assert.False(t, isText)
				assert.Equal(t, "", cssPrefix)
				assert.Equal(t, "", needle)
				assert.False(t, exact)
				return
			}
			require.NoError(t, err, "unexpected error for %q", tc.selector)
			assert.Equal(t, tc.wantIsText, isText, "isText mismatch for %q", tc.selector)
			if !tc.wantIsText {
				return
			}
			assert.Equal(t, tc.wantCSSPrefix, cssPrefix, "cssPrefix mismatch for %q", tc.selector)
			assert.Equal(t, tc.wantNeedle, needle, "needle mismatch for %q", tc.selector)
			assert.Equal(t, tc.wantExact, exact, "exact mismatch for %q", tc.selector)
		})
	}
}

// ---------------------------------------------------------------------------
// cssQuery — the new search's text/selector query builder. The old
// resolveTextTarget/buildTextSelectorScript pair is gone; the caps and the
// encodings they protected are asserted here, same expected values. The
// ExactFlagEncoded expectation lives on in TestCssQuery_ExactFlag below.
// ---------------------------------------------------------------------------

// TestCssQuery_EmptyText_NoChromiumNeeded — an empty text is refused before
// any browser is touched (moved from resolveTextTarget, same expected value).
func TestCssQuery_EmptyText_NoChromiumNeeded(t *testing.T) {
	_, err := cssQuery("browser_click", Locator{Selector: "*", Text: "   "})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty text to match")
}

// TestCssQuery_OversizedText_NoChromiumNeeded — the maxTextSelectorInputLen
// cap on the searched text fires before any chromedp/CDP call (7-reviewer
// finding #10). The cap is now one combined check for text and scope, so the
// message names the locator's limit.
func TestCssQuery_OversizedText_NoChromiumNeeded(t *testing.T) {
	oversized := strings.Repeat("a", maxTextSelectorInputLen+1)
	_, err := cssQuery("browser_click", Locator{Selector: "*", Text: oversized})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds")
	assert.Contains(t, err.Error(), fmt.Sprintf("%d-byte limit", maxTextSelectorInputLen))
}

// TestCssQuery_OversizedScope_NoChromiumNeeded — the identical cap on the
// selector scope (moved from resolveTextTarget, same expected value: refusal
// before any CDP, naming the limit).
func TestCssQuery_OversizedScope_NoChromiumNeeded(t *testing.T) {
	oversizedScope := strings.Repeat("div ", (maxTextSelectorInputLen/4)+1)
	_, err := cssQuery("browser_click", Locator{Selector: oversizedScope, Text: "Confirm"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds")
	assert.Contains(t, err.Error(), fmt.Sprintf("%d-byte limit", maxTextSelectorInputLen))
}

// TestCssQuery_AtLimitText_EncodesFine — the cap is a strict "exceeds", not
// "at or exceeds": an exactly-maxTextSelectorInputLen text still builds a
// query that carries it whole (moved from buildTextSelectorScript, same
// expected value: no off-by-one truncation at the boundary).
func TestCssQuery_AtLimitText_EncodesFine(t *testing.T) {
	atLimit := strings.Repeat("a", maxTextSelectorInputLen)
	q, err := cssQuery("browser_click", Locator{Selector: "*", Text: atLimit})
	require.NoError(t, err)
	assert.Equal(t, atLimit, q.Text, "a boundary-sized text must arrive in the query whole")
}

// TestCssQuery_ExactFlag — `:text-is` matches the whole text only, `:has-text`
// a part of it (moved from TestBuildTextSelectorScript_ExactFlagEncoded: the
// exact flag survives the move as findQuery.Exact).
func TestCssQuery_ExactFlag(t *testing.T) {
	qExact, err := cssQuery("browser_click", Locator{Selector: `*:text-is("14")`})
	require.NoError(t, err)
	assert.True(t, qExact.Exact, ":text-is must match the whole text only")

	qPart, err := cssQuery("browser_click", Locator{Selector: `*:has-text("14")`})
	require.NoError(t, err)
	assert.False(t, qPart.Exact, ":has-text must match a part of the text")
}
