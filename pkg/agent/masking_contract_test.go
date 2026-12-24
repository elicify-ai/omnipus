// masking_contract_test.go — T-13 for the notifications #1604 second half
// (spec docs/internal/specs/notifications-1604-landing2-spec.md §3.1 test
// T-13; main spec §15.1, §19.1 T-13; DS-SEC rows 1–15; D82 documented limit).
//
// The masker is today's pkg/agent::scrubDetailText — §15.1 names it as the
// function to extend with the M1–M6 contract. Every DS-SEC row is driven
// through it with the value registered through logger.SetSensitiveMaskValues
// (the M1/M2 registration seam). Expected outcome per row: rows 1–12 and 15
// masked (the secret gone, "[redacted]" there), row 13 the documented limit
// (D82: output EQUALS input), row 14 the failure path control (no panic; the
// drop disposition rides the downstream contract).
//
// RED on the pre-step-1 tree: scrubDetailText carries only M1 (registered
// values) and the sk- key shape — the M2 whitespace-split, M3 carriers,
// M5 partial echoes and M6 opaque runs are missing, so rows 4, 5, 6, 7, 8,
// 9, 10, 11, 12 and 15 fail with fragments visible.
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
	// credential value; the log replacer alone never feeds the masking
	// contract under test).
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

	// DS-SEC row 8 / DS-EXTRACT row 17 — the M2 row: a registered value
	// split by a line break must be caught (M2 matches any whitespace run
	// between the value's characters, because the whole response is masked
	// before any selection — D81). No 4+-character fragment may survive,
	// and [redacted] must appear.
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
	// adversarial input; the drop disposition (text dropped, no-quote
	// sentence) is the downstream contract, not the masker's own.
	assert.NotPanics(t, func() { scrubDetailText("\x00\xff \r\n\x1b[") },
		"DS-SEC row 14 control: the masker survives adversarial input")
}
