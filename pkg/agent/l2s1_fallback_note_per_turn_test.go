// l2s1_fallback_note_per_turn_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1, FR-068;
// main spec §11.4 item 5 (R2-MAJ-011), §7.4 ProviderFallbackNote row; S-107).
//
// The fallback note is saved once per (turn, unavailable model, answering
// model): a later reply with the SAME (unavailable, answering) model pair and
// a DIFFERENT cause saves its own note quoting its own cause, and the first
// reply's note still quotes the first cause. Today
// sessionTranscriptHasFallbackNote matches the pair anywhere in the session,
// so the second note is dropped and the chat keeps quoting the first reply's
// cause for both.
//
// RED on this base: turn 2's note is suppressed (the session-wide pair
// match), so the transcript holds one note instead of two.
//
// The harness helpers are the release fallback-note fixture (the real
// FallbackChain and the production queue/write seam over a real store); the
// provider edge below differs only the cause.
package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// l2s1Turn2ScriptedProvider differs the cause: the primary fails with the
// model-retirement shape (404 + "has been decommissioned"), so the second
// reply's note must carry unavailable_code model_retired and the pick-a-model
// hint, while the first reply's note stays rate_limited without it. A 404 is
// terminal for the candidate, so the chain moves to the fallback immediately.
type l2s1Turn2ScriptedProvider struct{ calls int }

func (p *l2s1Turn2ScriptedProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.calls++
	if model != fbNoteFinal {
		return nil, &common.ProviderError{
			Status: 404,
			Body:   `{"error":{"message":"Model primary-y has been decommissioned and is no longer supported."}}`,
		}
	}
	return &providers.LLMResponse{Content: "answered by " + model, FinishReason: "stop"}, nil
}

func (p *l2s1Turn2ScriptedProvider) GetDefaultModel() string { return fbNotePrimary }

func TestL2S1FallbackNote_SavedPerTurnNotPerSession(t *testing.T) {
	store, sessionID := fbNoteStore(t)

	// Turn 1: the primary hits the rate-limit ceiling; the note quotes the
	// rate-limit cause (no pick-a-model hint).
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
		"fixture: the rate-limit note carries no pick-a-model hint")

	// Turn 2: same pair, different cause (model retirement). §11.4 item 5
	// (FR-068): the note is once per (turn, unavailable, answering) — this
	// reply saves its OWN note quoting its OWN cause.
	p2 := &l2s1Turn2ScriptedProvider{}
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
		"FR-068 (§11.4 item 5): a later reply with the same pair and a different cause saves its own note — today the session-wide pair match drops it")

	var first, second struct {
		turnID, content, unavailableCode string
	}
	for _, n := range notes {
		switch n.TurnID {
		case "turn-1":
			first.turnID, first.content = n.TurnID, n.Content
		case "turn-2":
			second.turnID, second.content, second.unavailableCode = n.TurnID, n.Content, n.UnavailableCode
		}
	}
	require.Equal(t, "turn-1", first.turnID, "the first reply's note survives")
	require.Equal(t, "turn-2", second.turnID, "the second note belongs to the second turn")
	assert.Equal(t, "model_retired", second.unavailableCode,
		"S-107: the second note quotes its own cause — the retirement, not turn 1's rate limit")
	assert.Contains(t, second.content, "Pick a new model",
		"the pick-a-model hint appears only on the model_retired note")
	assert.NotContains(t, first.content, "Pick a new model",
		"the first reply's note still quotes the first cause, unchanged")
}
