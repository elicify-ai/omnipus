// landing2_fallback_note_per_turn_test.go — R2-MAJ-011, the fallback note is
// saved once per (turn, unavailable model, answering model) (spec
// a194b2d98 §11.4 item 5, §7.4 R2-MAJ-011; S-107). The sibling harness in
// fallback_note_test.go drives the real FallbackChain and the production
// queue/write seam over a real UnifiedStore; this file adds the landing-2
// scoping row on top of it.
//
// RED contract: a later reply with the SAME (unavailable, answering) model
// pair and a DIFFERENT cause saves its own note quoting its own cause, and
// the first reply's note still quotes the first cause — today
// sessionTranscriptHasFallbackNote matches the pair anywhere in the session,
// so the second note is dropped and the chat keeps quoting the first reply's
// cause for both.
package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// turn2ScriptedProvider differs the cause: the primary fails with the C-24
// retirement shape (404 + "has been decommissioned" — isModelRetiredBody),
// so the second reply's note must carry unavailable_code model_retired and
// the D12 hint, while the first reply's note stays rate_limited without it.
// The retry-after ceiling shape is not needed here: a 404 is terminal for the
// candidate, so the chain moves to the fallback immediately.
type turn2ScriptedProvider struct {
	calls int
}

func (p *turn2ScriptedProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.calls++
	if model != fbNoteFinal {
		return nil, &common.ProviderError{
			Status: 404,
			Body:   `{"error":{"message":"Model primary-y has been decommissioned and is no longer supported."}}`,
		}
	}
	return &providers.LLMResponse{Content: "answered by " + model, FinishReason: "stop"}, nil
}

func (p *turn2ScriptedProvider) GetDefaultModel() string { return fbNotePrimary }

func TestFallbackNote_SavedPerTurnNotPerSession(t *testing.T) {
	store, sessionID := fbNoteStore(t)

	// Turn 1: the primary hits the rate-limit ceiling; the note quotes the
	// rate-limit cause (rate_limited, no D12 hint).
	res1, _ := runFallbackChain(t, []providers.FallbackCandidate{
		{Provider: "openrouter", Model: fbNotePrimary},
		{Provider: "openrouter", Model: fbNoteFinal},
	})
	ts1 := fbNoteTurnState(store, sessionID, "turn-1")
	ts1.queueProviderFallbackNote(fbNoteFinal, res1.Attempts)
	ts1.writePendingFallbackNotes()

	notes := fbNoteEntries(t, store, sessionID)
	require.Len(t, notes, 1, "fixture: turn 1 saved its note for the pair")
	require.Equal(t, "turn-1", notes[0].TurnID)
	require.NotContains(t, notes[0].Content, "Pick a new model",
		"fixture: the rate-limit note carries no D12 hint")

	// Turn 2: same pair, different cause (model retirement). §11.4 item 5
	// (R2-MAJ-011): the note is once per (turn, unavailable, answering) —
	// this reply saves its OWN note quoting its OWN cause.
	p2 := &turn2ScriptedProvider{}
	chain2 := providers.NewFallbackChain(providers.NewCooldownTracker())
	res2, err := chain2.Execute(context.Background(), []providers.FallbackCandidate{
		{Provider: "openrouter", Model: fbNotePrimary},
		{Provider: "openrouter", Model: fbNoteFinal},
	}, func(ctx context.Context, provider, model string) (*providers.LLMResponse, error) {
		return p2.Chat(ctx, nil, nil, model, nil)
	})
	require.NoError(t, err, "fixture: the chain answers on the fallback")
	ts2 := fbNoteTurnState(store, sessionID, "turn-2")
	ts2.queueProviderFallbackNote(fbNoteFinal, res2.Attempts)
	ts2.writePendingFallbackNotes()

	notes = fbNoteEntries(t, store, sessionID)
	require.Len(t, notes, 2,
		"R2-MAJ-011: a later reply with the same pair and a different cause saves its own note — today the session-wide pair match drops it")

	var first, second session.TranscriptEntry
	for _, n := range notes {
		if n.TurnID == "turn-1" {
			first = n
		} else if n.TurnID == "turn-2" {
			second = n
		}
	}
	require.NotEmpty(t, first.TurnID, "the first reply's note survives")
	require.Equal(t, "turn-2", second.TurnID, "the second note belongs to the second turn")
	assert.Equal(t, "model_retired", second.UnavailableCode,
		"S-107: the second note quotes its own cause — the retirement, not turn 1's rate limit")
	assert.Contains(t, second.Content, "Pick a new model",
		"the D12 hint appears only on the model_retired note")
	assert.NotContains(t, first.Content, "Pick a new model",
		"the first reply's note still quotes the first cause, unchanged")
}
