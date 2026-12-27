package agent

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row15_LeftoverSteeringKeepsThatChatsSelection(t *testing.T) {
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)
	first := choiceChat(sid, "picked-before-drain", choiceP2, choiceX)
	f.turn(t, first)
	// Another chat changes model after the first turn ended. This does not
	// change the origin of the steering that the earlier turn left behind.
	f.turn(t, choiceChat(f.chatSession(t), "other-after-drain-pick", choiceP1, choiceDefault))
	target, err := f.al.buildContinuationTarget(first)
	require.NoError(t, err)
	require.Equal(t, sid, target.SessionID)
	_, _, err = f.al.enqueueSteeringMessage(target.SessionKey, choiceAgent, providers.Message{Role: "user", Content: choicePrompt("leftover")}, "scope-2162-leftover")
	require.NoError(t, err)
	require.Equal(t, 1, f.al.pendingSteeringCountForScope(target.SessionKey))
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	answer, err := f.al.continueSession(ctx, target.SessionKey, target.Channel, target.ChatID, target.WorkspaceID, target.SessionID)
	require.NoError(t, err)
	require.Equal(t, choiceAnswer, answer)
	require.Zero(t, f.al.pendingSteeringCountForScope(target.SessionKey), "real continuation dequeued the input")
	p.assertCalls(t, "picked-before-drain", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "other-after-drain-pick", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
	p.assertCalls(t, "leftover", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
}
