package browser

// parity_s029_truncation_test.go — FR-029 (#1033 fault 4) "the 64,000
// character limit", scenarios S-029.1 and S-029.2.
//
// Spec oracle (FR-029): "A result over 64,000 characters MUST return its
// first 64,000 with truncated: true and total. It MUST NOT be mistaken for
// picture data or dropped."
//
// RED note: the boundary is 64,000 code points — exactly 64,000 arrives
// complete WITHOUT a truncated field; 64,001+ arrives as the first 64,000
// with truncated: true and the full length as total.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParity_S029_1_FiveMillionTruncatedAt64000: evaluating
// `'x'.repeat(5000000)` returns the first 64,000 characters,
// truncated: true, total: 5000000 — and no word about pictures.
func TestParity_S029_1_FiveMillionTruncatedAt64000(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/scripted"))

	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `'x'.repeat(5000000)`})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"a huge result must be truncated, not dropped and not an error; got: %s", res.ForLLM)

	var payload struct {
		Result    string `json:"result"`
		Truncated bool   `json:"truncated"`
		Total     int    `json:"total"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload),
		"result must be JSON: %.200s", res.ForLLM)

	require.Len(t, payload.Result, 64000,
		"exactly the first 64,000 characters (got %d)", len(payload.Result))
	require.True(t, strings.Trim(payload.Result, "x") == "",
		"the returned characters are the page's x's")
	require.True(t, payload.Truncated, "truncated must be true; got: %.200s", res.ForLLM)
	require.Equal(t, 5000000, payload.Total,
		"total is the script's full length; got: %.200s", res.ForLLM)

	// "It MUST NOT be mistaken for picture data": nothing in the result
	// speaks of images.
	require.NotContains(t, strings.ToLower(res.ForLLM), "image",
		"no word about pictures (FR-029)")
	require.NotContains(t, strings.ToLower(res.ForLLM), "picture",
		"no word about pictures (FR-029)")
}

// TestParity_S029_2_Exactly64000Complete: a text of exactly 64,000 code
// points arrives complete, without a truncated field — the boundary itself
// is not over the limit.
func TestParity_S029_2_Exactly64000Complete(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/scripted"))

	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `'x'.repeat(64000)`})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	var payload struct {
		Result    string `json:"result"`
		Truncated *bool  `json:"truncated"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload),
		"result must be JSON: %.200s", res.ForLLM)

	require.Len(t, payload.Result, 64000,
		"exactly 64,000 arrive (got %d)", len(payload.Result))
	require.Nil(t, payload.Truncated,
		"exactly 64,000 is complete: no truncated field; got: %.200s", res.ForLLM)
}
