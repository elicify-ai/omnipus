package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// B8-S-22g / B8R-08d: changing a sole-agent chat, without touching the
// agent record, keeps the agent. The untouched control must really remove
// its agent. This exercises the real shared store and whole-import Undo.
func TestB8Contain_LaterSoleAgentChatKeepsImportedAgent(t *testing.T) {
	for _, chat := range []bool{false, true} {
		name := "untouched_agent_removed"
		if chat {
			name = "later_sole_agent_chat_kept"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			applied := b8Apply(t, f, f.first, "new", nil, nil)
			require.Equal(t, http.StatusOK, applied.Code, "actual Add before person Undo; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			require.Len(t, result.Created, 1)
			id := result.Created[0].NewId
			store := agentstore.New(f.api.homePath)
			before, err := store.ReadRaw(id)
			require.NoError(t, err)
			require.True(t, before.Entity.Present, "instrument: new agent really exists")
			sessions := f.api.agentLoop.GetSessionStore()
			require.NotNil(t, sessions, "real shared session store, not a deletion fake")
			var chatID string
			if chat {
				meta, err := sessions.NewSession(session.SessionTypeChat, "web", id)
				require.NoError(t, err)
				require.Equal(t, []string{id}, meta.AgentIDs, "sole-agent session is in the cascade footprint")
				chatID = meta.ID
				require.NoError(t, sessions.AppendTranscriptStrict(chatID, session.TranscriptEntry{ID: "b8-person-message", Role: "user", AgentID: id, Content: "keep this later conversation", Timestamp: time.Now().UTC(), Tokens: 7}))
				require.NoError(t, sessions.FlushSessionStats(chatID))
				entries, err := sessions.ReadTranscript(chatID)
				require.NoError(t, err)
				require.Len(t, entries, 1)
				require.Equal(t, "keep this later conversation", entries[0].Content, "positive control: transcript is persisted, not just an empty session directory")
				unchanged, err := store.ReadRaw(id)
				require.NoError(t, err)
				require.Equal(t, before, unchanged, "only the chat changed, never the record/instructions")
			}
			got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
			require.Equal(t, http.StatusOK, got.Code, "whole-import Undo; body=%s", got.Body)
			var answer gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(got.Body, &answer))
			kept := make([]string, 0, len(answer.KeptItems))
			for _, row := range answer.KeptItems {
				kept = append(kept, row.Ref)
			}
			if chat {
				require.Equal(t, []string{"agent:" + specSourceID}, kept, "the changed agent is listed, not silently left over")
				after, err := store.ReadRaw(id)
				require.NoError(t, err)
				require.Equal(t, before, after, "kept agent raw files are untouched")
				entries, err := sessions.ReadTranscript(chatID)
				require.NoError(t, err)
				require.Len(t, entries, 1)
				require.Equal(t, "keep this later conversation", entries[0].Content)
				require.DirExists(t, filepath.Join(sessions.BaseDir(), chatID), "actual shared chat directory survives")
			} else {
				require.Empty(t, answer.KeptItems, "untouched baseline is reversible")
				_, err := os.Stat(filepath.Join(f.api.homePath, "entities", "agents", id+".json"))
				require.ErrorIs(t, err, os.ErrNotExist, "control: actual agent removal, not a no-op Undo")
			}
		})
	}
}
