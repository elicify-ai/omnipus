// provider_says_extraction_test.go — T-12 for the notifications #1604 second
// half (spec docs/internal/specs/notifications-1604-landing2-spec.md §3.1
// test T-12; main spec §13.3, §14.1 D81 order, §19.1 T-12; DS-EXTRACT).
//
// The extraction ORDER is the contract (D81): mask the WHOLE response
// first, then select the provider text, then mask again, normalise, mask
// again, cap — because selecting a non-JSON body's first line first can cut
// a registered value in two, and the second half is gone before the masker
// can match the whole value.
//
// The two masker premises asserted first are real and are the reason the
// order matters: alone, a half of a registered value survives the masker
// untouched; together, the whole value is replaced.
//
// WIRING: the DS-EXTRACT rows drive the real extractor
// pkg/agent::extractProviderSays (§13.3). On the pre-step-1 tree this file
// does not compile — the missing symbol is the red, loudly; from the
// step-1 tree it compiles and runs every row. Expected values derive from
// the spec's DS-EXTRACT row text (rows 9/10/12 are contracts — cap, control
// chars, rune-safe cut — not literal strings; the derivations sit on each
// row).
//
// s1seams gate: this file drives pkg/agent::extractProviderSays, the §13.3/D81
// extraction the second half adds — it does not exist on the pre-change
// tree, so the s1seams build's compile error naming extractProviderSays is
// the red; the default build of the package stays clean for its own tests.
//go:build s1seams

package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// row12Body is DS-EXTRACT row 12's input: the spec's 3-byte-code-point
// phrase repeated past the 2,000-byte cap (70 repeats = 700 code points =
// 2,100 bytes).
var row12Body = strings.Repeat("残高が不足しています", 70)

// dsExtractTable is DS-EXTRACT (notifications spec §20.1): body → expected
// provider_says. A nil verify asserts the literal want ("" → absent); a
// verify func pins the row's spec contract where the expectation is not a
// single literal.
var dsExtractTable = []struct {
	row, body, want string
	verify          func(t *testing.T, got string, ok bool)
}{
	{"1", `{"error":{"message":"Insufficient balance"}}`, "Insufficient balance", nil},
	{"2", `{"error":{"error":{"message":"nested"}}}`, "nested", nil},
	{"3", `{"message":"Model not found"}`, "Model not found", nil},
	{"4", `{"error":"invalid_request"}`, "invalid_request", nil},
	{"5", `{"detail":"Not Found"}`, "Not Found", nil},
	{"6", "upstream connect error\nreset reason: overflow", "upstream connect error", nil},
	{"7", "", "", nil},
	{"8", `{"error":{"message":""}}`, "", nil},
	{"9", strings.Repeat("x", 5000), "", func(t *testing.T, got string, ok bool) {
		require.True(t, ok, "DS-EXTRACT row 9: a 5,000-char ASCII message stores a provider_says")
		require.Len(t, []byte(got), 2000,
			"DS-EXTRACT row 9: stored EXACTLY 2,000 bytes — the 300-code-point main line is the RENDERED line, not the stored value")
		assert.Equal(t, strings.Repeat("x", 2000), got,
			"DS-EXTRACT row 9: the stored value is the message's first 2,000 bytes")
	}},
	{"10", "msg\u0000\u001b[31m", "", func(t *testing.T, got string, ok bool) {
		require.True(t, ok, "DS-EXTRACT row 10: the message stores a provider_says")
		assert.NotContains(t, got, "\x00", "DS-EXTRACT row 10: control chars removed — no NUL")
		assert.NotContains(t, got, "\x1b", "DS-EXTRACT row 10: control chars removed — no ESC")
		assert.Contains(t, got, "msg", "row 10: the message text itself survives")
	}},
	{"11", "<b>bold</b>", "<b>bold</b>", nil},
	{"12", row12Body, "", func(t *testing.T, got string, ok bool) {
		require.True(t, ok, "DS-EXTRACT row 12: the multi-byte message stores a provider_says")
		// Every code point is 3 bytes; the 2,000-byte cap cuts at the last
		// WHOLE code point: floor(2000/3) = 666 code points = 1,998 bytes
		// (spec row 12: "cut at 1,998 bytes (the last whole code point), no
		// broken character").
		want := string([]rune(row12Body)[:666])
		require.Len(t, []byte(want), 1998, "row 12 fixture: 666 three-byte code points are 1,998 bytes")
		assert.Equal(t, want, got, "DS-EXTRACT row 12: cut at the last whole 3-byte code point inside the cap")
		require.Len(t, []byte(got), 1998, "DS-EXTRACT row 12: the stored value is 1,998 bytes")
		assert.True(t, utf8.ValidString(got), "DS-EXTRACT row 12: no broken character — the cut is rune-aligned")
	}},
	{"13", `{"error":{"message":"x"},"message":"y"}`, "x", nil},
	{"14", `{"status":"failed","code":17}`, "", nil},
	// Row 15: a registered key split by a newline inside a JSON message
	// field — M2 catches it after normalisation joins the halves.
	{"15", `{"error":{"message":"sk-or-v1-0123\n456789abcdef"}}`, "[redacted]", nil},
	{"16", `"Bad key"`, `"Bad key"`, nil},
	// Row 17 — the D81 order row (R2-MAJ-001): the whole response is masked
	// BEFORE the first line is selected, so the split registered value is
	// replaced and no fragment reaches the surface.
	{"17", "upstream rejected key AbC123x\nyz987Qwe for this account", "upstream rejected key [redacted] for this account", nil},
}

func TestProviderSaysExtraction(t *testing.T) {
	// Registered values (M1) — the DS-EXTRACT row 15 and row 17 values:
	// no known prefix, shorter than M6's 24 characters, so ONLY the
	// registered-value rule (M1/M2 on the whole response) can catch them.
	// Registered through SetSensitiveMaskValues — the M1/M2 masker set, not
	// the log replacer.
	restore := logger.SetSensitiveMaskValues([]string{"AbC123xyz987Qwe", "sk-or-v1-0123456789abcdef"})
	t.Cleanup(restore)

	// Premise 1 (the D81 danger): a HALF of the registered value, masked
	// alone, survives untouched — exactly the text select-first would leave
	// on the surface.
	halfMasked := scrubDetailText("upstream rejected key AbC123x")
	assert.NotContains(t, halfMasked, "[redacted]",
		"D81 premise: a half value masked alone is NOT caught — selection before masking leaks it")
	assert.Contains(t, halfMasked, "AbC123x",
		"D81 premise: the half survives the masker verbatim (the danger the order exists for)")

	// Premise 2: the WHOLE value, masked on the whole response, is
	// replaced — M1 works when the halves reach the masker together.
	wholeMasked := scrubDetailText("upstream rejected key AbC123x\nyz987Qwe for this account")
	assert.Contains(t, wholeMasked, "[redacted]", "M1: the whole registered value is replaced")
	assert.NotContains(t, wholeMasked, "AbC123xyz987Qwe", "M1: no trace of the whole value")

	// Every DS-EXTRACT row through the real extraction entry point.
	for _, r := range dsExtractTable {
		got, ok := extractProviderSays(r.body)
		if r.verify != nil {
			r.verify(t, got, ok)
			continue
		}
		if r.want == "" {
			assert.False(t, ok, "DS-EXTRACT row %s: provider_says absent", r.row)
			continue
		}
		require.True(t, ok, "DS-EXTRACT row %s: provider_says present", r.row)
		assert.Equal(t, r.want, got, "DS-EXTRACT row %s (%q)", r.row, r.body)
	}
}
