package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row16_ChatPickLeavesSharedAgentUnchanged(t *testing.T) {
	const alternate = "scope-configured-fallback"
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	f.stopLoop()
	f.cfg.Providers[0].Models = append(f.cfg.Providers[0].Models, alternate)
	f.cfg.Agents.List[0].FallbackModels = config.FallbackModelSlice{{Provider: choiceP1, Model: alternate}}
	f.open(t)
	type shared struct {
		Model         string
		Provider      providers.LLMProvider
		Fallbacks     []providers.FallbackCandidate
		Window, Limit int
	}
	read := func() shared {
		t.Helper()
		a, ok := f.al.GetRegistry().GetAgent(choiceAgent)
		require.True(t, ok)
		a.mu.RLock()
		defer a.mu.RUnlock()
		return shared{a.Model, a.Provider, append([]providers.FallbackCandidate(nil), a.Candidates...), a.ContextWindow, a.MaxTokens}
	}
	before := read()
	require.Len(t, before.Fallbacks, 2, "instrument: original configured primary and a distinct fallback are active")
	f.turn(t, choiceChat(f.chatSession(t), "isolated-picked", choiceP2, choiceX))
	f.turn(t, choiceChat(f.chatSession(t), "isolated-new-chat", "", ""))
	p.assertCalls(t, "isolated-picked", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "isolated-new-chat", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
	after := read()
	assert.Equal(t, before.Model, after.Model)
	assert.Same(t, before.Provider, after.Provider, "original provider object stays installed")
	assert.Equal(t, before.Fallbacks, after.Fallbacks, "ordered configured routes are unchanged")
	assert.Equal(t, before.Window, after.Window)
	assert.Equal(t, before.Limit, after.Limit)
}
