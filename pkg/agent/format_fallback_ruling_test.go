package agent

// Founder ruling 2026-12-04, at the agent's real provider call site
// (loop_run_turn.go::callProviderOnce): a provider rejection (HTTP 400) moves
// to the configured fallback, the chat shows the existing fallback line, the
// effort resend (any 400 to a request carrying effort is resent once without
// it, FR-057) runs inside the rejected candidate's attempt and neither
// consumes the fallback nor loops, and when every candidate rejects the
// request the user gets the provider-rejected message as before.
//
// Oracle: the ruling text plus the §6 fallback sentence ("Answered by the
// Fallback model (X) because Y was unavailable."), written before the change.
// Only the HTTP edge is scripted (rejectionEndpoint); chain, effort resend,
// note and translation are the production code.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// newFormatRulingFixture is the rejection fixture with the turn wired to its
// loop, as a real turn is (turn.go::newTurnState takes it from the turn's
// scope): without it the provider_fallback event is dropped as "publisher is
// not initialized" and an absence check could see nothing.
func newFormatRulingFixture(t *testing.T, primaryURL, fallbackURL string) *routing1340ReviewFixture {
	t.Helper()
	f := newRejectionFixture(t, primaryURL, fallbackURL, "fallback-m", "high")
	f.rt.ts.al = f.al
	return f
}

func formatRulingFallbackEvents(f *routing1340ReviewFixture) []Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Event
	for _, e := range f.events {
		if e.Kind == EventKindProviderFallback {
			out = append(out, e)
		}
	}
	return out
}

func TestFormatRuling_400FallsBackWithVisibleNote(t *testing.T) {
	primary, primaryURL := newRejectionEndpoint(t, 1000, 1000) // every request a 400
	fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)     // every request a 200
	f := newFormatRulingFixture(t, primaryURL, fallbackURL)

	resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	require.NoError(t, err, "a 400 on the primary must be answered by the configured fallback")
	require.NotNil(t, resp)
	require.Equal(t, "ok", resp.Content)

	p := primary.snapshot()
	require.Len(t, p, 2, "the primary gets its request and the one effort resend, nothing more")
	require.True(t, bodyHasEffort(p[0]), "the first primary request carries effort")
	require.False(t, bodyHasEffort(p[1]), "the resend carries none")
	require.Len(t, fallback.snapshot(), 1, "the fallback is asked exactly once")
	require.False(t, f.al.effortRejected.rejected("openrouter", "primary-m"),
		"a resend that also failed is not remembered as an effort rejection")

	events := formatRulingFallbackEvents(f)
	require.Len(t, events, 1, "one live provider_fallback event feeds the chat's fallback line")
	payload, ok := events[0].Payload.(ProviderFallbackPayload)
	require.True(t, ok, "payload type %T", events[0].Payload)
	require.Equal(t, "fallback-m", payload.AnsweredModel)
	require.Equal(t, "primary-m", payload.UnavailableModel)

	f.rt.ts.writePendingFallbackNotes()
	entries, err := f.store.ReadTranscript(f.sessionID)
	require.NoError(t, err)
	var notes []session.TranscriptEntry
	for _, e := range entries {
		if e.Type == session.EntryTypeProviderFallback {
			notes = append(notes, e)
		}
	}
	require.Len(t, notes, 1, "one saved fallback line, so a reloaded chat shows it too")
	require.Equal(t, "Answered by the Fallback model (fallback-m) because primary-m was unavailable.", notes[0].Content)
}

func TestFormatRuling_EveryCandidateRejectedKeepsClearError(t *testing.T) {
	primary, primaryURL := newRejectionEndpoint(t, 1000, 1000)
	fallback, fallbackURL := newRejectionEndpoint(t, 1000, 1000)
	f := newFormatRulingFixture(t, primaryURL, fallbackURL)

	resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	require.Error(t, err, "every candidate rejected the request")
	require.Nil(t, resp)
	require.Len(t, primary.snapshot(), 2, "primary: request plus one effort resend, no loop")
	require.Len(t, fallback.snapshot(), 1, "the fallback was tried once (it carries no effort, so no resend)")
	require.Empty(t, formatRulingFallbackEvents(f), "no fallback line when no fallback answered")
	// Instrument control: a fallback note queued on this same turn reaches the
	// tap, so the absence above is not a deaf tap.
	f.rt.ts.queueProviderFallbackNote("control-m", []providers.FallbackAttempt{{Provider: "openrouter", Model: "primary-m"}})
	require.Len(t, formatRulingFallbackEvents(f), 1, "control: the tap sees a provider_fallback event on this turn")

	llm := TranslateTurnError(err)
	require.Equal(t, CodeProviderRequestRejected, llm.Code, "the user still reads the provider-rejected message: %+v", llm)
	require.False(t, llm.Retryable)
}
