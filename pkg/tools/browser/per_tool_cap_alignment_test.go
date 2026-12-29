package browser

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestChokePoint_PerSurfaceCap_B15_GetText checks the live get-text result
// path's own cap. FR-021/FR-029 put the cut notice beside the unchanged text;
// the position named by that notice must read on without a gap or duplication.
func TestChokePoint_PerSurfaceCap_B15_GetText(t *testing.T) {
	require.Equal(t, 64_000, config.DefaultBuiltinSuccessCap, "the built-in success cap is 64,000 characters")
	require.Equal(t, config.DefaultBuiltinSuccessCap, maxPartChars, "the browser has no per-tool opt-out")

	for _, tc := range []struct {
		name, text string
		total      int
	}{
		{"below the cap", strings.Repeat("z", 63_999), 63_999},
		{"at the cap", strings.Repeat("a", 64_000), 64_000},
		{"one over the cap", strings.Repeat("c", 64_001), 64_001},
		{"over the cap", strings.Repeat("b", 200_000), 200_000},
		// The emoji is three code points. The first part ends after its first
		// one; both parts must preserve the complete sequence when joined.
		{"emoji across the cut", strings.Repeat("a", 63_999) + "👩‍💻" + "z", 64_003},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []rune(tc.text)
			require.Len(t, input, tc.total, "the fixture's independent character count must hold")
			var joined strings.Builder
			from := 0
			for {
				result, err := showText(context.Background(), "browser_get_text", tc.text, map[string]any{}, readOrder{from: from})
				require.NoError(t, err)
				require.NotNil(t, result)
				require.False(t, result.IsError, "a text result must succeed; got: %s", result.ForLLM)
				data := decodeEvalResult(t, result.ForLLM)
				text, ok := data["text"].(string)
				require.True(t, ok, "the result carries page text, not another data type")
				wantNext := min(from+64_000, tc.total)
				wantText := string(input[from:wantNext])
				require.True(t, utf8.ValidString(text), "a cut must not split a Unicode code point")
				require.Equal(t, wantNext-from, utf8.RuneCountInString(text), "the exact character cap must hold")
				require.Equal(t, wantText, text, "the part must be the exact source range (FR-021/FR-029)")
				want := map[string]any{"text": wantText}
				nextFrom := 0
				if tc.total > 64_000 {
					want["truncated"], want["total"] = true, float64(tc.total)
					notice, ok := data["part"].(string)
					require.True(t, ok, "a cut answer must name its part and continuation")
					positions := []string{strconv.Itoa(from), strconv.Itoa(wantNext - 1), strconv.Itoa(tc.total)}
					if wantNext < tc.total {
						positions = append(positions, strconv.Itoa(wantNext))
						continuation := regexp.MustCompile(`(?i)\bfrom\s*[:=]?\s*([0-9]+)\b`).FindStringSubmatch(notice)
						require.Len(t, continuation, 2, "the notice must name the from parameter and its value; got: %s", notice)
						nextFrom, err = strconv.Atoi(continuation[1])
						require.NoError(t, err)
						require.Equal(t, wantNext, nextFrom, "the notice's from must continue exactly after this part")
					}
					require.Equal(t, positions, regexp.MustCompile(`-?[0-9]+`).FindAllString(notice, -1),
						"the notice must carry the exact range, total and next position, not fixed prose")
					delete(data, "part")
				}
				require.Equal(t, want, data, "the decoded text, truncated flag and total must agree exactly")
				require.NotContains(t, text, "[truncated at 64,000 chars]", "a suffix must not corrupt the page text")
				require.NotContains(t, result.ForLLM, "100KB", "the old 100KB cap must not survive")
				joined.WriteString(text)
				if wantNext == tc.total {
					break
				}
				from = nextFrom // The next read follows the notice, not a constant.
			}
			require.Equal(t, tc.text, joined.String(), "all parts together must preserve every character exactly once")
		})
	}
}
