//go:build linux

package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreviewStartup_OutputKeepsWordsBeforeFinalNewline(t *testing.T) {
	const limit = 2000 // byte limit for displayed development server output
	longWord := strings.Repeat("w", limit+1)
	t.Run("word_before_ending", func(t *testing.T) {
		result, port := previewOutputFromExitedCommand(t, longWord+" ready\n")
		require.Equal(t, previewOutputEndSentence+"\n\nLast output:\nready", result.ForUser,
			"a final line break must not hide a complete word")
		require.Equal(t, previewEarlyExitMessage(port, "ready"), result.ForLLM)
	})
	t.Run("line_before_ending", func(t *testing.T) {
		result, port := previewOutputFromExitedCommand(t, longWord+" partial line\nready now\n")
		require.Equal(t, previewOutputEndSentence+"\n\nLast output:\nready now", result.ForUser,
			"a line break followed by output still takes priority over a space")
		require.Equal(t, previewEarlyExitMessage(port, "ready now"), result.ForLLM)
	})
	t.Run("no_complete_word", func(t *testing.T) {
		result, _ := previewOutputFromExitedCommand(t, longWord+"\n")
		const notice = "The command’s output was too long to show."
		require.Equal(t, previewOutputEndSentence+" "+notice, result.ForUser,
			"without a complete word, show the notice rather than a fragment")
		require.Contains(t, result.ForLLM, notice)
	})
}
