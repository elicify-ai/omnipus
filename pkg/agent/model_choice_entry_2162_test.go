package agent

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row17_And23_SchedulesInSameChatUseConfiguredModel(t *testing.T) {
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)
	f.turn(t, choiceChat(sid, "picked-before-schedule", choiceP2, choiceX))
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	answer, err := f.al.ProcessScheduled(ctx, choiceAgent, sid, choicePrompt("same-chat-schedule"), "", "")
	require.NoError(t, err)
	require.Equal(t, choiceAnswer, answer)
	// Re-establish the pick so any reset on the previous scheduled path
	// cannot make this independently entered /loop turn look correct.
	f.turn(t, choiceChat(sid, "picked-before-loop", choiceP2, choiceX))
	// /loop fires through RunScheduled, which calls ProcessScheduled with
	// the same chat and no model selection.
	mode, text := loopModeInterval, choicePrompt("same-chat-loop")
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{LoopMode: &mode, LoopPrompt: &text}))
	s := NewLoopScheduler(filepath.Join(f.home, "loop-jobs.json"), f.al)
	answer, err = s.RunScheduled(ctx, &cron.CronJob{ID: "scope-2162-loop", AgentID: choiceAgent, Payload: cron.CronPayload{Message: sid}})
	require.NoError(t, err)
	require.Equal(t, choiceAnswer, answer)
	p.assertCalls(t, "picked-before-schedule", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "same-chat-schedule", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
	p.assertCalls(t, "picked-before-loop", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "same-chat-loop", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
}
