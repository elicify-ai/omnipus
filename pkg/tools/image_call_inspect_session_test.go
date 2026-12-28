package tools

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// T-46 / FR-40: use the real verifier tool and on-disk session. The
// ordinary middle entry changes paging; a stored image_call must not do so.
func TestLaneB22310ImageCallDoesNotEnterInspectSessionPaging(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind session.EntryType
		want []string
	}{
		{"image_call", "image_call", []string{"last"}},
		{"ordinary_control", session.EntryTypeMessage, []string{"middle", "last"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := session.NewUnifiedStore(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			m, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			now := time.Now().UTC()
			middle := session.TranscriptEntry{ID: "middle", Type: tc.kind, Role: "assistant"}
			if tc.kind == session.EntryTypeMessage {
				middle.Content = "ordinary middle answer"
			} else {
				middle.ProviderID, middle.ModelID, middle.Tokens = "openrouter", "picture-history", 25
			}
			for _, row := range []session.TranscriptEntry{
				{ID: "first", Role: "user", Content: "show a picture"}, middle,
				{ID: "last", Role: "assistant", Content: "ordinary last answer"},
			} {
				row.AgentID, row.Timestamp = "mia", now
				addr, appendErr := store.AppendTranscriptAddressed(m.ID, row)
				require.NoError(t, appendErr, "persist fixture row %s", row.ID)
				require.NotEmpty(t, addr, "fixture row %s has a canonical archive address", row.ID)
			}
			ctx := WithVerifierSessionScope(t.Context(), []string{m.ID})
			result := NewInspectSessionTool(store).Execute(ctx, map[string]any{"session_id": m.ID, "offset": 1})
			require.False(t, result.IsError, result.ForLLM)
			var obj map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &obj))
			var entries []map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(obj["entries"], &entries))
			ids := make([]string, len(entries))
			for i, row := range entries {
				require.NoError(t, json.Unmarshal(row["id"], &ids[i]))
			}
			require.Equal(t, tc.want, ids, "a picture-accounting record must not consume an inspect_session entry or shift its offset")
		})
	}
}
