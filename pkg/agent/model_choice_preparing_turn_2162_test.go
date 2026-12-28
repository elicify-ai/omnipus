package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only the timing of the real history read is controlled. All reads and
// writes still go to the actual durable store, including window checkpoints.
type choicePrepareHistoryGate struct {
	*session.UnifiedStore
	key              string
	entered, release chan struct{}
	once             sync.Once
}

func (g *choicePrepareHistoryGate) GetHistory(key string) []providers.Message {
	if key == g.key {
		g.once.Do(func() { close(g.entered) })
		<-g.release
	}
	return g.UnifiedStore.GetHistory(key)
}

func TestModelChoice2162Row36_MatchingExplicitPickSurvivesOtherChatModelChange(t *testing.T) {
	f, p := newChoiceRetentionFixture(t, nil)
	inst, ok := f.al.GetRegistry().GetAgent(choiceAgent)
	require.True(t, ok)
	provider, model := inst.primaryModelPair()
	require.Equal(t, choiceRequest{choiceP1, choiceDefault}, choiceRequest{provider, model}, "the explicit choice initially matches the agent's pair")
	base, ok := inst.Sessions.(*session.UnifiedStore)
	require.True(t, ok, "the fixture uses a real durable archive")
	picked := choiceChat(f.chatSession(t), "pick-equal-to-configured-at-start", choiceP1, choiceDefault)
	other := choiceChat(f.chatSession(t), "switch-shared-model-in-another-chat", "", "")
	target, err := f.al.buildContinuationTarget(picked)
	require.NoError(t, err)
	g := &choicePrepareHistoryGate{UnifiedStore: base, key: target.SessionKey, entered: make(chan struct{}), release: make(chan struct{})}
	inst.Sessions = g
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	open := sync.OnceFunc(func() { close(g.release) })
	type result struct {
		answer string
		err    error
	}
	answer := make(chan result, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		text, _, turnErr := f.al.processMessage(ctx, picked)
		answer <- result{text, turnErr}
	}()
	defer func() { open(); <-done; inst.Sessions = base }()
	select {
	case <-g.entered:
	case <-ctx.Done():
		t.Fatal("picked turn did not reach history preparation before its provider request")
	}
	require.Empty(t, p.snapshot(), "the in-flight picked model has not sent any request yet")
	meta, err := f.store.GetMeta(picked.SessionID)
	require.NoError(t, err)
	require.Equal(t, session.ModelPick{Provider: choiceP1, Model: choiceDefault}, meta.ModelPick, "instrument: the in-flight choice was actually admitted")
	other.Content = "/model " + choiceX
	_, _, err = f.al.processMessage(ctx, other)
	require.NoError(t, err, "other chat issues the actual shared-model command")
	provider, model = inst.primaryModelPair()
	require.Equal(t, choiceRequest{choiceP2, choiceX}, choiceRequest{provider, model}, "instrument: other chat changed the same live agent")
	require.Empty(t, p.snapshot(), "the slash command made no provider request")
	open()
	select {
	case got := <-answer:
		require.NoError(t, got.err)
		require.Equal(t, choiceAnswer, got.answer)
	case <-ctx.Done():
		t.Fatal("picked turn did not complete after releasing the history read")
	}
	calls := p.snapshot()
	require.Len(t, calls, 1, "only the in-flight picked turn made a request")
	assert.Equal(t, choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit), calls[0].pair, "a pick matching the old setting is still a pick; a later change neither replaces its model nor clamps its answer to the new model")
	control := choiceChat(other.SessionID, "omission-uses-newly-configured-model", "", "")
	f.turn(t, control)
	choiceRetentionRequirePicked(t, p, 1, "ordinary omission follows the newly configured pair", control.Content)
}
