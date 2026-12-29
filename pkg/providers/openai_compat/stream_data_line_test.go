package openai_compat_test

// A stream line is read by the server-sent-events rule: the field name "data"
// and its colon are removed, then at most one space. The space is optional.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// streamDataLine writes one chunk as an event, behind the given line prefix.
func streamDataLine(t *testing.T, prefix string, chunk map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(chunk)
	require.NoError(t, err)
	return prefix + string(raw) + "\n\n"
}

func TestStreamDataLine_TextWithAndWithoutSpaceArrivesCompleteAndInOrder(t *testing.T) {
	body := streamDataLine(t, "data:", textDeltaChunk("one ")) +
		streamDataLine(t, "data: ", textDeltaChunk("two ")) +
		streamDataLine(t, "data:", textDeltaChunk("three ")) +
		streamDataLine(t, "data: ", textDeltaChunk("four")) +
		streamDataLine(t, "data:", finishChunk("stop")) +
		streamDataLine(t, "data:", usageChunk(usageMap(5, 9))) +
		"data:[DONE]\n\n"
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "one two three four", "stop", 5, 9, 14, nil)
}

func TestStreamDataLine_ToolCallPiecesWithoutSpaceGiveACompleteCall(t *testing.T) {
	body := streamDataLine(t, "data:", toolCallChunk(0, "call_one", "lookup", `{"q":`)) +
		streamDataLine(t, "data:", toolCallChunk(0, "", "", `"first"}`)) +
		streamDataLine(t, "data:", finishChunk("tool_calls")) +
		streamDataLine(t, "data:", usageChunk(usageMap(6, 11))) +
		"data:[DONE]\n\n"
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "", "tool_calls", 6, 11, 17, []moreExpectedCall{
		{ID: "call_one", Name: "lookup", Arguments: map[string]any{"q": "first"}},
	})
}

func TestStreamDataLine_DoneWithoutSpaceEndsTheAnswer(t *testing.T) {
	body := streamDataLine(t, "data: ", textDeltaChunk("kept")) +
		streamDataLine(t, "data: ", finishChunk("stop")) +
		streamDataLine(t, "data: ", usageChunk(usageMap(4, 6))) +
		"data:[DONE]\n\n" +
		streamDataLine(t, "data: ", textDeltaChunk(" read after the end"))
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "kept", "stop", 4, 6, 10, nil)
}

// Holds with and without the optional-space rule. Only one space is removed, so
// a line with two spaces before [DONE] is not the end marker. Comments and other
// fields carry a readable chunk here, so that reading one would change the text.
func TestStreamDataLine_OneSpaceOnlyAndOtherLinesAreNotData(t *testing.T) {
	stray := textDeltaChunk("STRAY")
	body := ": ping\n\n" +
		"event: x\n\n" +
		streamDataLine(t, ": ", stray) +
		streamDataLine(t, "event: ", stray) +
		streamDataLine(t, "database:", stray) +
		streamDataLine(t, "data: ", textDeltaChunk("  indented")) +
		"data:  [DONE]\n\n" +
		streamDataLine(t, "data: ", textDeltaChunk("  tail")) +
		streamDataLine(t, "data: ", finishChunk("stop")) +
		streamDataLine(t, "data: ", usageChunk(usageMap(3, 7))) +
		"data: [DONE]\n\n"
	require.Equal(t, 1, strings.Count(body, "data:  [DONE]"), "SETUP: the two-space line is in the stream")
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "  indented  tail", "stop", 3, 7, 10, nil)
}
