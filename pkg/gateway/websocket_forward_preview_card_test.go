package gateway

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

// A failed preview start shows the card's own text in the live chat, as it
// does after reopening the chat (docs/previews.md, #2353). The text written
// for the agent does not travel beside it.
func TestHubToolExecEnd_PreviewFailureCarriesOnlyCardText(t *testing.T) {
	const card = "The development command ended before I could open the preview."
	const agentOnly = "web_serve: AGENT-ONLY diagnostic, correct what the output names"
	deliver := func(t *testing.T, display string) (map[string]any, string) {
		t.Helper()
		reg := newHubRegistry("preview-card")
		handler := &WSHandler{hubs: reg}
		const sid = "preview-card-session"
		conn := &wsConn{sendCh: make(chan []byte, 4), doneCh: make(chan struct{})}
		_, ok := reg.getOrCreate(sid).bindLive(conn)
		require.True(t, ok, "bindLive")
		handler.hubToolExecEnd(agent.Event{Kind: agent.EventKindToolExecEnd, Payload: agent.ToolExecEndPayload{
			ToolCallID: "call-preview", SessionID: sid, Tool: "serve_web",
			IsError: true, Result: agentOnly, DisplayText: display,
		}})
		frames := chatLinksFrames(conn)
		require.Len(t, frames, 1)
		require.Equal(t, "tool_call_result", frames[0]["type"])
		raw, err := json.Marshal(frames[0])
		require.NoError(t, err)
		return frames[0], string(raw)
	}

	t.Run("with card text", func(t *testing.T) {
		frame, raw := deliver(t, card)
		require.Equal(t, "error", frame["status"])
		require.Equal(t, map[string]any{"display_text": card}, frame["result"])
		require.NotContains(t, frame, "error", "no error text beside the card text")
		require.NotContains(t, raw, "AGENT-ONLY")
	})
	t.Run("control without card text", func(t *testing.T) {
		frame, _ := deliver(t, "")
		require.Equal(t, agentOnly, frame["result"], "without card text the result is sent as it is")
	})
}
