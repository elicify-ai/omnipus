package agent

// Notifications spec §11.4 item 5 and scenario S-107: the fallback note is
// saved once per (turn, unavailable model, answering model), so each reply
// changed by a fallback keeps and quotes its own cause. Test plan T-45.
//
// Both failures are 429 answers whose Retry-After is above the retry ceiling,
// so the chain moves to the backup at once; only the provider's words differ.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// fbQuoteRun drives the real fallback chain: the primary refuses with body,
// the backup answers.
func fbQuoteRun(t *testing.T, body string) *providers.FallbackResult {
	t.Helper()
	chain := providers.NewFallbackChain(providers.NewCooldownTracker())
	res, err := chain.Execute(context.Background(), []providers.FallbackCandidate{
		{Provider: "prov", Model: fbNotePrimary},
		{Provider: "prov", Model: fbNoteFinal},
	}, func(ctx context.Context, provider, model string) (*providers.LLMResponse, error) {
		if model == fbNotePrimary {
			return nil, &common.ProviderError{Status: 429, Body: body, RetryAfterSeconds: 3600}
		}
		return &providers.LLMResponse{Content: "answered by " + model, FinishReason: "stop"}, nil
	})
	require.NoError(t, err)
	return res
}

func TestFallbackNote_EachReplyQuotesItsOwnCause_S107(t *testing.T) {
	store, sid := fbNoteStore(t)

	for turn, body := range []string{
		`{"error":{"message":"overloaded"}}`,
		`{"error":{"message":"rate limit exceeded"}}`,
	} {
		ts := fbNoteTurnState(store, sid, []string{"turn-s107-1", "turn-s107-2"}[turn])
		res := fbQuoteRun(t, body)
		ts.queueProviderFallbackNote(res.Model, res.Attempts)
		ts.writePendingFallbackNotes()
	}

	notes := fbNoteEntries(t, store, sid)
	require.Len(t, notes, 2, "each reply saves its own note")
	for _, note := range notes {
		assert.Contains(t, note.Content, fbNotePrimary)
		assert.Contains(t, note.Content, fbNoteFinal)
	}
	assert.Contains(t, notes[0].Content, "overloaded", "the first reply's cause")
	assert.NotContains(t, notes[0].Content, "rate limit exceeded")
	assert.Contains(t, notes[1].Content, "rate limit exceeded", "the second reply's cause")
}
