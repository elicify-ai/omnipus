// provider_says_extraction_test.go — T-12 for landing 2 (spec a97d2d388
// §14.1 D81 order, DS-EXTRACT table; §19 row T-12).
//
// The extraction ORDER is the contract (D81, founder answer NS1 = A):
// mask the WHOLE response first, then select the provider text, then
// mask again, normalise, mask again, cap — because selecting a non-JSON
// body's first line first can cut a registered value in two, and the
// second half is gone before the masker can match the whole value.
//
// RED: the provider_says extraction seam does not exist yet (no
// provider_says field on the wire LLMError, no selection function) —
// the probe below fails BLOCKED naming it. The two masker premises
// asserted first are real, green today, and are the reason the order
// matters: alone, a half of a registered value survives the masker
// untouched; together, the whole value is replaced.
package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// dsExtractTable is DS-EXTRACT verbatim (spec a97d2d388): body → expected
// provider_says. Rows 7/8/14 expect the field ABSENT.
var dsExtractTable = []struct{ row, body, want string }{
	{"1", `{"error":{"message":"Insufficient balance"}}`, "Insufficient balance"},
	{"2", `{"error":{"error":{"message":"nested"}}}`, "nested"},
	{"3", `{"message":"Model not found"}`, "Model not found"},
	{"4", `{"error":"invalid_request"}`, "invalid_request"},
	{"5", `{"detail":"Not Found"}`, "Not Found"},
	{"6", "upstream connect error\nreset reason: overflow", "upstream connect error"},
	{"7", "", ""},
	{"8", `{"error":{"message":""}}`, ""},
	{"9", strings.Repeat("x", 5000), "stored exactly 2,000 bytes; main line 300 code points + ellipsis"},
	{"10", "msg\u0000\u001b[31m", "control chars removed"},
	{"11", "<b>bold</b>", "<b>bold</b> (rendered as plain text)"},
	{"12", "残高が不足しています-past-2000-bytes", "cut at 1,998 bytes, no broken character"},
	{"13", `{"error":{"message":"x"},"message":"y"}`, "x (precedence)"},
	{"14", `{"status":"failed","code":17}`, ""},
	{"15", `{"error":{"message":"sk-or-v1-0123\n456789abcdef"}}`, "[redacted] (second mask after normalisation)"},
	{"16", `"Bad key"`, `"Bad key" (quotes kept as text, not doubled)`},
	{"17", "upstream rejected key AbC123x\nyz987Qwe for this account", "upstream rejected key [redacted] for this account"},
}

func TestProviderSaysExtraction(t *testing.T) {
	// Registered value for the masker (M1) — the DS-EXTRACT row 17 value:
	// no known prefix, shorter than M6's 24 characters, so ONLY the
	// registered-value rule (M1/M2 on the whole response) can catch it.
	restore := logger.SetSensitiveValueReplacer(strings.NewReplacer("AbC123xyz987Qwe", "[redacted]"))
	t.Cleanup(restore)

	// Premise 1 (the D81 danger, real and green today): a HALF of the
	// registered value, masked alone, survives untouched — exactly the
	// text select-first would leave on the surface.
	halfMasked := scrubDetailText("upstream rejected key AbC123x")
	assert.NotContains(t, halfMasked, "[redacted]",
		"D81 premise: a half value masked alone is NOT caught — selection before masking leaks it")
	assert.Contains(t, halfMasked, "AbC123x",
		"D81 premise: the half survives the masker verbatim today")

	// Premise 2: the WHOLE value, masked on the whole response, is
	// replaced — M1 works when the halves reach the masker together.
	wholeMasked := scrubDetailText("upstream rejected key AbC123x\nyz987Qwe for this account")
	assert.Contains(t, wholeMasked, "[redacted]", "M1: the whole registered value is replaced")
	assert.NotContains(t, wholeMasked, "AbC123xyz987Qwe", "M1: no trace of the whole value")

	// RED gate: the extraction seam. Nothing selects the provider's
	// message from the body yet — the wire LLMError has no provider_says
	// field and no selection function exists (the §7.4 field is landing-2
	// WP-0 work). Probe the translate sources the way the generated-type
	// probe does.
	seam := false
	for _, name := range []string{"translate_error.go", "translate_error_provider_messages.go"} {
		src, err := os.ReadFile(name)
		require.NoError(t, err, "SETUP: read %s", name)
		if strings.Contains(string(src), "provider_says") || strings.Contains(string(src), "ProviderSays") ||
			strings.Contains(string(src), "extractProviderSays") {
			seam = true
		}
	}
	if !seam {
		t.Fatalf("BLOCKED: the provider_says extraction is not implemented — required by notifications-spec §7.4/§14.1 (DS-EXTRACT %d rows; D81 order: mask whole response → select → mask → normalise → mask → cap). Row 17's split value must yield \"upstream rejected key [redacted] for this account\" and no 4+-character fragment of AbC123xyz987Qwe", len(dsExtractTable))
	}

	// Behind the probe (runs once the extraction lands): every DS-EXTRACT
	// row through the real extraction entry point.
	for _, r := range dsExtractTable {
		got, ok := extractProviderSaysForTest(r.body)
		if r.want == "" {
			assert.False(t, ok, "DS-EXTRACT row %s: provider_says absent", r.row)
			continue
		}
		require.True(t, ok, "DS-EXTRACT row %s: provider_says present", r.row)
		assert.Equal(t, r.want, got, "DS-EXTRACT row %s (%q)", r.row, r.body)
	}
}

// extractProviderSaysForTest is the seam the landed extraction plugs —
// unreachable while the probe above blocks (it panics if ever called).
func extractProviderSaysForTest(body string) (says string, ok bool) {
	panic("BLOCKED: the provider_says extraction seam is not implemented — TestProviderSaysExtraction's probe gates this call")
}
