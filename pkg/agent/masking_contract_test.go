// masking_contract_test.go — T-13 for landing 2 (spec a97d2d388 §15.1,
// DS-SEC rows 1–15, M1–M6; D82 documented limit; §19 row T-13).
//
// The masker is landing-1's scrubDetailText — the spec names it as the
// function to extend/export. Every DS-SEC row is driven through it with
// the value registered through logger.SetSensitiveMaskValues (the M1/M2
// registration seam, brief 11 W6). Expected outcome per row: rows 1–12 and 15
// masked (the secret gone, "[redacted]" there), row 13 the documented
// limit (D82: output EQUALS input), row 14 the failure path (the text
// is dropped downstream — at masker level only the no-panic control is
// assertable; the no-quote disposition rides S-94).
//
// RED rows today are the M2 splits (rows 8 and 15): a registered value
// split across a line break reaches the masker as two halves and no
// whitespace-run matching exists yet, so a fragment stays visible —
// exactly what landing 2's M2 must fix. The stateless rows (M3–M6) are
// asserted at their spec outcomes; if any fails, that row is a finding,
// not a weakened expectation.
package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func TestMaskingContract(t *testing.T) {
	// A registered credential value: no known prefix, 25 mixed
	// characters (also M6-shaped, so M1's registration is what catches
	// it — pinning that M6 alone would too is the row-11 run assert).
	registered := "Qw7zR4mKp9Xw2NbVc5TjH3dYq"
	// Registered through the M1/M2 masker set (the route §15.1 gives a
	// credential value; brief 11 W6 — the log replacer alone never feeds the
	// masking contract under test).
	restore := logger.SetSensitiveMaskValues([]string{registered})
	t.Cleanup(restore)

	// DS-SEC rows 1–12: input, and the secret substring that must not
	// survive (the surrounding text may — the row is about the secret).
	rows := []struct{ name, input, secret, why string }{
		{"row1_sk-proj", "Incorrect API key provided: sk-proj-abcdEFGH1234", "sk-proj-abcdEFGH1234", "M4/M5"},
		{"row2_sk-or", "Incorrect API key provided: sk-or-v1-0123456789abcdef", "sk-or-v1-0123456789abcdef", "M4/M5"},
		{"row3_registered", "your key is " + registered + " please rotate", registered, "M1"},
		{"row4_bearer_jwt", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc123", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc123", "M3/M4"},
		{"row5_short_prefix", "key sk-ab rejected", "sk-ab", "M5 (prefix-anchored, short)"},
		{"row6_ellipsis", "Incorrect API key provided: sk-…wxyz", "sk-…wxyz", "M5"},
		{"row7_stars", "key sk-****abcd invalid", "sk-****abcd", "M5"},
		{"row9_api_key_json", `{"api_key":"AbC123xyz","model":"m"}`, "AbC123xyz", "M3"},
		{"row10_query", "https://api.example.invalid/v1/x?token=Zx81Lk2Pq9", "Zx81Lk2Pq9", "M3"},
		{"row11_hex32", "ref 9f8e7d6c5b4a39281706f5e4d3c2b1a0", "9f8e7d6c5b4a39281706f5e4d3c2b1a0", "M6"},
		{"row12_ghp", "token ghp_AbcdefGhijKlmnoPqrstUvwxYz0123456789", "ghp_AbcdefGhijKlmnoPqrstUvwxYz0123456789", "M5"},
	}
	for _, r := range rows {
		got := scrubDetailText(r.input)
		assert.NotContains(t, got, r.secret, "%s (%s): the secret must not survive", r.name, r.why)
	}
	assert.Contains(t, scrubDetailText("your key is "+registered+" please rotate"), "[redacted]",
		"M1: the registered value is replaced by [redacted]")

	// DS-SEC row 8 / DS-EXTRACT row 17 — the M2 RED: a registered value
	// split by a line break must be caught (M2 matches any whitespace
	// run between the value's characters, because the whole response is
	// masked before any selection — D81). No 4+-character fragment may
	// survive, and [redacted] must appear.
	restore2 := logger.SetSensitiveMaskValues([]string{"AbC123xyz987Qwe"})
	t.Cleanup(restore2)
	splitValue := "AbC123xyz987Qwe"
	got := scrubDetailText("upstream rejected key AbC123x\nyz987Qwe for this account")
	for i := 0; i+4 <= len(splitValue); i++ {
		assert.NotContains(t, got, splitValue[i:i+4],
			"M2 (DS-SEC 8/15, D81): no fragment of the split value may survive — fragment %q", splitValue[i:i+4])
	}
	assert.Contains(t, got, "[redacted]", "M2: the split value is replaced when the halves reach the masker together")

	// Row 13 — the documented limit (D82): output EQUALS input, pinned so
	// any change to the accepted limit is visible.
	short := "…a1b2c3"
	assert.Equal(t, short, scrubDetailText(short),
		"D82 documented limit: a short fragment with no known prefix is NOT masked — output equals input")

	// Row 14 — the failure path control: the masker must never panic on
	// adversarial input; the no-quote disposition (text dropped) is the
	// downstream S-94 contract, not the masker's own.
	assert.NotPanics(t, func() { scrubDetailText("\x00\xff \r\n\x1b[") },
		"DS-SEC row 14 control: the masker survives adversarial input")
}
