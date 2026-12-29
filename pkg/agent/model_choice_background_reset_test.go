package agent

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func TestUnpickedMessageResetsModelForLaterBackgroundReply(t *testing.T) {
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)

	first := choiceChat(sid, "picked-before-reset", choiceP2, choiceX)
	f.turn(t, first)
	p.assertCalls(t, "picked-before-reset", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	pick, err := storedModelPick(f.store, sid)
	require.NoError(t, err)
	require.Equal(t, session.ModelPick{Provider: choiceP2, Model: choiceX}, pick, "the chat had a saved pick to reset")

	unpicked := choiceChat(sid, "ordinary-without-model", "", "")
	require.Empty(t, unpicked.Metadata, "the person's next message includes no model metadata")
	f.turn(t, unpicked)
	p.assertCalls(t, "ordinary-without-model", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
	pick, err = storedModelPick(f.store, sid)
	require.NoError(t, err)
	require.Equal(t, session.ModelPick{}, pick, "the unpicked message cleared the saved choice")

	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	require.NoError(t, f.al.asyncNotifier.Notify(ctx, AsyncNotifyEvent{
		Channel: unpicked.Channel, ChatID: unpicked.ChatID, AgentID: choiceAgent,
		TranscriptSessionID: sid, SourceKind: "fixture_background_result", Content: choicePrompt("background-after-reset"),
	}), "publish the ordinary background result")
	select {
	case msg := <-f.bus.InboundChan():
		require.Equal(t, sid, msg.AsyncTranscriptSessionID)
		require.Empty(t, msg.Metadata["steer_message_id"], "the reply is from the ordinary notifier, not a helper wake")
		f.turn(t, msg)
	case <-ctx.Done():
		t.Fatal("background notifier did not publish its input")
	}
	p.assertCalls(t, "background-after-reset", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))

	entries, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	var answerModels []string
	for _, entry := range entries {
		if (entry.Type == "" || entry.Type == session.EntryTypeMessage) && entry.Role == "assistant" && entry.Content != "" {
			answerModels = append(answerModels, entry.Model)
		}
	}
	require.Equal(t, []string{choiceX, choiceDefault, choiceDefault}, answerModels, "picked, unpicked and background replies record their actual models in order")
}
