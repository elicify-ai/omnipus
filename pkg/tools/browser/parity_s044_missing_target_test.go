package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// S-044.4 / FR-044: an unspecified target is a fast refusal, not an
// implicit whole-page read or a search that waits for the page limit.
func TestParity_S044_4_MissingTarget_ExactMessagesWithinOneSecond(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)
	parityNavigate(t, registry, pages.MainURL("/a"))
	for _, tc := range []struct {
		tool, message string
	}{
		{"browser_wait", "name the element with selector, text, or role with name"},
		{"browser_get_text", "say what to read: name an element with selector, text, or role with name (selector \"body\" is the whole page), or choose a source."},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			started := time.Now()
			result := parityExec(t, registry, tc.tool, map[string]any{})
			took := time.Since(started)
			require.NotNil(t, result)
			require.True(t, result.IsError, "S-044.4: missing target must be refused")
			require.Equal(t, tc.tool+": "+tc.message, result.ForLLM,
				"S-044.4: M-113 or M-115 word for word")
			require.LessOrEqual(t, took, time.Second, "S-044.4: invalid input fails within one second")
		})
	}
}
