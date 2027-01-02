package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// T-34 server visibility:
// display the reason to a person; send the model's payload as an object, not
// as text. Exercise the live hub and replay after reopening the archive.
func TestLaneB22310ImageFailureShowsReasonNotJSONLiveAndAfterReload(t *testing.T) {
	const callID, tool = "image-refused", "create_image"
	const reason = "The picture service refused that request."
	const instruction = "Ask the person before trying again."
	encoded, err := tools.ImageFailedPayload(images.KindRefused, reason, instruction)
	require.NoError(t, err)
	payload := string(encoded)
	root := t.TempDir()
	var sid string
	assertFrame := func(t *testing.T, raw []byte) {
		t.Helper()
		var f gen.ToolCallResultFrame
		require.NoError(t, json.Unmarshal(raw, &f))
		require.Equal(t, []string{"tool_call_result", sid, callID, tool, "error"}, []string{f.Type, f.SessionId, f.CallId, f.Tool, f.Status})
		require.NotNil(t, f.Error, "the person's reason must not be lost")
		require.Equal(t, reason, *f.Error, "the person's error field must be the reason, not the model's JSON or instruction")
		require.Equal(t, map[string]any{"error": "image_failed", "kind": "refused", "reason": reason, "message": instruction, "tool": tool},
			f.Result, "the gateway must never forward the model's JSON as a string")
	}

	if !t.Run("live", func(t *testing.T) {
		store, err := session.NewUnifiedStore(root)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		sid = meta.ID
		h := &WSHandler{hubs: newHubRegistry("image-failure-visibility")}
		conn := &wsConn{sendCh: make(chan []byte, 8), doneCh: make(chan struct{})}
		_, bound := h.hubs.getOrCreate(sid).bindLive(conn)
		require.True(t, bound, "bind the producing session's live listener")
		h.hubSyncTap(agent.Event{Kind: agent.EventKindToolExecEnd, Payload: agent.ToolExecEndPayload{
			SessionID: sid, ToolCallID: callID, Tool: tool, AgentID: "mia", IsError: true, Result: payload,
		}})
		// Stored error is the model's raw JSON. This deliberately isolates the
		// server's read/forward paths from the separate agent write boundary.
		_, err = store.AppendTranscriptAddressed(sid, session.TranscriptEntry{
			ID: "image-failure-entry", Role: "assistant", AgentID: "mia", Timestamp: time.Now().UTC(),
			ToolCalls: []session.ToolCall{{ID: callID, Tool: tool, Status: "error", Error: payload}},
		})
		require.NoError(t, err)
		select {
		case raw := <-conn.sendCh:
			assertFrame(t, raw)
		default:
			t.Error("live hub published no tool_call_result for create_image")
		}
		require.Empty(t, conn.sendCh, "one failure must not emit a second display frame")
	}) && sid == "" {
		return
	}

	t.Run("reopened_replay", func(t *testing.T) {
		store, err := session.NewUnifiedStore(root)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		entries, err := store.ReadTranscript(sid)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.Len(t, entries[0].ToolCalls, 1)
		require.Equal(t, payload, entries[0].ToolCalls[0].Error, "replay must start from the persisted JSON text")
		sink := &sliceSink{}
		_, err = streamReplay(t.Context(), sid, entries, computeReplayStats(entries), sink.emit, nil, nil, nil, nil)
		require.NoError(t, err)
		var matched [][]byte
		for _, raw := range sink.frames {
			var f gen.ToolCallResultFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			if f.Type == "tool_call_result" && f.CallId == callID {
				matched = append(matched, raw)
			}
		}
		require.Len(t, matched, 1, "replay must emit exactly one result for the stored failed call")
		assertFrame(t, matched[0])
	})
}
