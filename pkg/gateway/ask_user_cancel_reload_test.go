// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/session"
)

type cancelledCardSink struct{ last *askuser.PendingSet }

func (s *cancelledCardSink) EmitCard(set *askuser.PendingSet) { s.last = set }

type acceptedResume struct{}

func (acceptedResume) DispatchResume(*askuser.PendingSet, string) error { return nil }

// Cancel a question card, reload the chat: the card is the same as before the
// reload, and nothing of the message meant for the agent shows in the chat.
func TestCancelQuestionCard_ReloadShowsSameCardAndNoRawText(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	sid := meta.ID
	sink := &cancelledCardSink{}
	reg := askuser.NewRegistry(store, acceptedResume{}, askuser.Options{Sink: sink})
	t.Cleanup(reg.Quiesce)

	asked := userEntry("Click Delete.")
	asked.Timestamp = time.Now().UTC()
	require.NoError(t, store.AppendTranscriptStrict(sid, asked))
	set := &askuser.PendingSet{
		CardID: askuser.NewCardID(), RoutingSessionKey: sid, TranscriptSessionID: sid,
		AgentID: "mia", Channel: "webchat", ChatID: "chat-1",
		Questions: []askuser.Question{{
			Header: "Which Delete", Question: "Which one should I delete?", Recommended: "Item A",
			Options: []askuser.Option{{Label: "Item A"}, {Label: "Item B"}},
		}},
	}
	require.NoError(t, reg.CreatePending(set))
	require.NoError(t, reg.CancelByUser(set.CardID, sid))
	reply := assistantEntry("What would you like instead?", "mia")
	reply.Timestamp = time.Now().UTC()
	require.NoError(t, store.AppendTranscriptStrict(sid, reply))

	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	require.Contains(t, entries[1].Content, "The person cancelled this question.",
		"the saved message must carry the sentence, or this test proves nothing")

	require.NotNil(t, sink.last)
	liveCard, err := json.Marshal(buildAskUserQuestionFrame(sink.last).Card)
	require.NoError(t, err)

	request, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{}, historyPageProjectionDeps{TerminalAsk: loadTerminalAskRecord(store, sid)})
	require.NoError(t, err)
	request.keep = historyKeepFrames
	page, err := request.Read(context.Background(), store)
	require.NoError(t, err)

	cards, chatTexts := 0, []string{}
	for _, raw := range page.ReplayFrames {
		assert.NotContains(t, string(raw), "The person cancelled this question")
		assert.NotContains(t, string(raw), "Answers to your questions")
		var frame struct {
			Type    string          `json:"type"`
			Content string          `json:"content"`
			Card    json.RawMessage `json:"card"`
		}
		require.NoError(t, json.Unmarshal(raw, &frame))
		switch frame.Type {
		case "ask_user_question":
			cards++
			assert.JSONEq(t, string(liveCard), string(frame.Card), "the card after the reload equals the one before")
			assert.Contains(t, string(frame.Card), `"status":"cancelled"`)
		case "replay_message":
			chatTexts = append(chatTexts, frame.Content)
		}
	}
	assert.Equal(t, 1, cards)
	assert.Equal(t, []string{"Click Delete.", "What would you like instead?"}, chatTexts)
}
