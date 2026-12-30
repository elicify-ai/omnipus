//go:build linux

package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_DisplayedOutputStartsAtABoundary(t *testing.T) {
	const limit = 2000 // byte limit for displayed development server output
	const sentence = "The development command ended before I could open the preview."
	const omitted = "The command’s output was too long to show."
	word := strings.Repeat("w", limit+1)
	exact := strings.Repeat("x", limit-3) + "雪"
	for _, tc := range []struct {
		name, output, shown string
		tooLong             bool
	}{
		{name: "line before space", output: word + " discard this line\nbuild stopped", shown: "build stopped"},
		{name: "space without a new line", output: word + " build stopped", shown: "build stopped"},
		{name: "no boundary", output: word, tooLong: true},
		{name: "exact limit", output: exact, shown: exact},
		{name: "short output", output: "build stopped", shown: "build stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, work, home := cacheToolFixture(t)
			start := startPreviewStartupCall(t, work, home, "output-boundary", "exit3", "", tc.output)
			result := start.await(t, previewprocess.SetupLimit)
			require.True(t, result.IsError)
			require.Contains(t, result.ForLLM, "exit code 3", "the fixture must run before checking its output")
			if tc.tooLong {
				require.Equal(t, sentence+" "+omitted, result.ForUser, "an unbroken over-limit word must leave only the notice")
				require.Contains(t, result.ForLLM, omitted)
				require.NotContains(t, result.ForLLM, strings.Repeat("w", limit))
				return
			}
			require.Equal(t, sentence+"\n\nLast output:\n"+tc.shown, result.ForUser,
				"the preview card must show only complete output after the boundary")
			require.Equal(t, previewEarlyExitMessage(start.port, tc.shown), result.ForLLM,
				"the agent must see the same complete output as the preview card")
		})
	}
}
