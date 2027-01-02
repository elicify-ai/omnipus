//go:build linux

package tools

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

const previewOutputEndSentence = "The development command ended before I could open the preview."

func TestPreviewStartup_OutputLimitIsInBytes(t *testing.T) {
	const limit = 2000 // documented display size of the diagnostic excerpt
	const prefix = "雪part "
	// The complete suffix after the first character is 1999 bytes. A
	// 2000-byte window therefore opens inside the three-byte character.
	want := strings.Repeat("x", limit-1-len("part ")-len("雪")) + "雪"
	output := prefix + want
	require.Len(t, output, limit+2)
	require.False(t, utf8.ValidString(output[len(output)-limit:]), "the byte limit crosses a multibyte character")
	result, port := previewOutputFromExitedCommand(t, output)
	require.Equal(t, previewOutputEndSentence+"\n\nLast output:\n"+want, result.ForUser,
		"byte-limited output starts after the partial word and preserves the complete character")
	require.Equal(t, previewEarlyExitMessage(port, want), result.ForLLM)
}

func previewOutputFromExitedCommand(t *testing.T, output string) (*ToolResult, int32) {
	t.Helper()
	_, work, home := cacheToolFixture(t)
	start := startPreviewStartupCall(t, work, home, "preview-output", "exit3", "", output)
	result := start.await(t, previewprocess.SetupLimit)
	require.True(t, result.IsError)
	require.Contains(t, result.ForLLM, "exit code 3", "the command must actually write its output and exit")
	return result, start.port
}
