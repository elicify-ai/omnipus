package gateway

// Oracle: notifications spec S-64. After a reload a failed reply has no stored
// details, yet at Debug its Technical details still show the chat ID and the
// turn ID. The screen can only learn that turn ID from the saved failed reply,
// so the saved entry names the turn that failed, and both ways a screen reads
// it back name the same turn: the history page and the replay a reconnecting
// screen receives. A record without a turn leaves the ID off (never empty);
// that half is covered by the history turn-origin test.

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// s64RefusingProvider refuses every call with an authentication error: the
// process edge of a reply that fails.
type s64RefusingProvider struct{}

func (s64RefusingProvider) GetDefaultModel() string { return "d16-frozen-model" }

func (s64RefusingProvider) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return nil, &common.ProviderError{Status: http.StatusUnauthorized, Body: `{"error":{"message":"Incorrect API key provided"}}`}
}

type s64Failure struct {
	h      *historyD16Harness
	sid    string
	turnID string
	saved  session.TranscriptEntry
}

// s64RefusedTurn sends one chat message over the real socket to the real engine,
// lets the reply fail, and returns the turn's own ID (read off the engine's
// event stream, not from the saved record) with the saved failed reply.
func s64RefusedTurn(t *testing.T) s64Failure {
	t.Helper()
	home, cfg := historyD16Config(t)
	h := newHistoryD16Harness(t, home, cfg, s64RefusingProvider{}, true)
	sid := h.session()
	peer := h.connect()
	h.attach(peer, sid)
	h.send(peer, sid, "s64-refused-message", "Say hello.")
	start := h.event(func(e agent.Event) bool { return e.Kind == agent.EventKindTurnStart && e.Meta.AgentID == "mia" })
	require.NotEmpty(t, start.Meta.TurnID, "instrument: the engine names its turn")
	end := h.event(func(e agent.Event) bool {
		return e.Kind == agent.EventKindTurnEnd && e.Meta.TurnID == start.Meta.TurnID
	})
	outcome, ok := end.Payload.(agent.TurnEndPayload)
	require.True(t, ok, "instrument: a turn end names its outcome")
	require.Equal(t, agent.TurnEndStatusError, outcome.Status, "instrument: the reply really failed")

	entries, err := h.store.ReadTranscript(sid)
	require.NoError(t, err)
	var failed []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Status == "error" {
			failed = append(failed, entry)
		}
	}
	require.Len(t, failed, 1, "instrument: the failed reply is saved once")
	require.NotEmpty(t, failed[0].ErrorCode, "instrument: saved as a failed reply")
	return s64Failure{h: h, sid: sid, turnID: start.Meta.TurnID, saved: failed[0]}
}

func TestS64FailedReplySavesItsTurnID(t *testing.T) {
	r := s64RefusedTurn(t)

	assert.Equal(t, r.turnID, r.saved.TurnID, "the saved failed reply names the turn that failed (S-64)")
}

func TestS64HistoryPageNamesTheFailedReplyTurn(t *testing.T) {
	r := s64RefusedTurn(t)

	response := pagingRequest(r.h.api, r.sid, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var page generated.SessionHistoryResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &page))
	var listed []generated.Message
	for _, message := range page.Entries {
		if message.Id == r.saved.ID {
			listed = append(listed, message)
		}
	}
	require.Len(t, listed, 1, "instrument: the history page lists the saved failed reply")
	if assert.NotNil(t, listed[0].TurnId, "the history page names the failed reply's turn (S-64)") {
		assert.Equal(t, r.turnID, *listed[0].TurnId)
	}
}

func TestS64ReconnectReplayNamesTheFailedReplyTurn(t *testing.T) {
	r := s64RefusedTurn(t)

	var replayed []generated.ReplayErrorFrame
	for _, raw := range r.h.attach(r.h.connect(), r.sid) {
		if historyD16Type(t, raw) != string(generated.WsFrameTypeReplayError) {
			continue
		}
		var frame generated.ReplayErrorFrame
		require.NoError(t, json.Unmarshal(raw, &frame))
		replayed = append(replayed, frame)
	}
	require.Len(t, replayed, 1, "instrument: the reload replays the failed reply once")
	require.Equal(t, r.saved.ID, replayed[0].EntryId)
	origin := replayed[0].HistoryOrigin
	require.NotNil(t, origin, "instrument: replayed history names its saved source")
	if assert.NotNil(t, origin.TurnId, "the replayed failed reply names its turn (S-64)") {
		assert.Equal(t, r.turnID, *origin.TurnId)
	}
}
