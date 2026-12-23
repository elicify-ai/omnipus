// l2s1_provider_retry_text_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §7.4 ProviderRetryFrame row and "Who writes what on a retry line"
// (R2-MAJ-006), §11.2 ProviderRetryFrame carrier row, §11.4 item 3, §13.2
// N2 lines; S-51, S-131's backend half; FR-056).
//
// The server assembles the FINISHED cause sentence into the retry frame's
// new required `text` — without the retry clause. The countdown is filled by
// the browser from the typed facts (retry_at, sent_at, attempt, max_attempts),
// so no server text may carry "Retrying in" or an attempt counter.
//
// RED on this base: the frame has no text field at all (G4: the retry-frame
// schema still lacks §7.4's additions), so the assertion fails on the
// missing sentence. The frame is read as raw JSON (a map), so the file
// compiles whatever the generated type carries.
package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

func TestL2S1ProviderRetryFrame_CarriesTheCauseSentenceText(t *testing.T) {
	h, _, _ := newRecipientHandler(t)
	wc := makeTestConn()
	bindTestConnToSession(h, "chat-x", "sess-retry", wc)

	sent := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	h.hubProviderRetry(agent.Event{
		Meta: agent.EventMeta{TurnID: "t-1"},
		Payload: agent.LLMRetryPayload{
			SessionID:   "sess-retry",
			Provider:    "openrouter",
			Model:       "primary-m",
			Reason:      "network",
			Attempt:     2,
			MaxRetries:  5,
			MaxAttempts: 5,
			SentAt:      sent,
			RetryAt:     sent.Add(8 * time.Second),
		},
	})

	var retryFrame map[string]any
	found := false
drain:
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame), "the retry frame decodes")
			if frame["type"] == "provider_retry" {
				retryFrame = frame
				found = true
			}
			continue
		default:
			break drain
		}
	}
	require.True(t, found, "fixture: the provider_retry frame reaches the chat's connection")

	// §13.2 N2 rows: with a cause observed the sentence is
	// "I can't reach {provider}: {reason}."; with NO cause known yet it is
	// "I can't get a reply from {provider} yet.". This payload carries no
	// observed cause — Reason "network" is the legacy retry-cause CODE, not
	// an observed reason — so the server can only assemble the no-cause form.
	text, ok := retryFrame["text"].(string)
	require.True(t, ok, "§7.4 R2-MAJ-006: the retry frame carries the server-assembled `text` — today the field does not exist (G4)")
	assert.Equal(t, "I can't get a reply from OpenRouter yet.", text,
		"§13.2 N2 no-cause row: with no observed cause the sentence is the no-cause form")
	assert.NotContains(t, text, "connection refused",
		"§13.2 N2 with-cause row: that sentence is reserved for payloads that carry an observed reason")
	assert.NotContains(t, text, "Retrying in",
		"R2-MAJ-006: no server text contains the retry clause — the browser fills it from the typed facts")
	assert.NotContains(t, text, "attempt", "R2-MAJ-006: the attempt counter lives in the typed facts, not the sentence")

	// The typed facts stay beside the text and feed the browser's clause.
	assert.Equal(t, float64(2), retryFrame["attempt"], "§7.4: the attempt fact is unchanged")
	assert.Equal(t, float64(5), retryFrame["max_attempts"], "§7.4: the max_attempts fact is unchanged")
	assert.Equal(t, "network", retryFrame["error_code"],
		"§7.4: error_code may be network or provider_error for the connection rows")

	// §11.4 item 1/S-56: the sentence is assembled by the server — never
	// empty quotes even when the provider said nothing.
	assert.NotContains(t, text, `""`, "S-56: no empty quotes on the retry line")

	// §7.4 new optional fields on the frame: the observed reason and the
	// masked provider text (API class only). This no-cause payload carries
	// neither; their presence is asserted in the with-cause rows at GREEN
	// (same author, test-fix round).
	_, hasStatus := retryFrame["http_status"]
	assert.False(t, hasStatus, "§7.4: an http_status fact rides only an API-class observation")
}

func TestL2S1ProviderRetryFrame_WithCauseNamesTheReason(t *testing.T) {
	// §13.2 N2 with-cause row: "I can't reach {provider}: {reason}." where
	// {reason} is the fixed §13.2 word for the observed FailureReason
	// (connection_refused → "connection refused"). RED today: no text field.
	h, _, _ := newRecipientHandler(t)
	wc := makeTestConn()
	bindTestConnToSession(h, "chat-y", "sess-retry-cause", wc)

	sent := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	h.hubProviderRetry(agent.Event{
		Meta: agent.EventMeta{TurnID: "t-2"},
		Payload: agent.LLMRetryPayload{
			SessionID:   "sess-retry-cause",
			Provider:    "openrouter",
			Model:       "primary-m",
			Reason:      "network",
			Attempt:     1,
			MaxRetries:  5,
			MaxAttempts: 5,
			SentAt:      sent,
			RetryAt:     sent.Add(8 * time.Second),
			// The §7.4 optional observation fields, carried as the wire
			// names until the generated type grows them (string literals,
			// the house RED shape). LLMRetryPayload on this base has no
			// ObservedReason field, so the payload cannot carry one yet —
			// asserted via the frame below.
		},
	})

	var retryFrame map[string]any
	found := false
drain:
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame), "the retry frame decodes")
			if frame["type"] == "provider_retry" {
				retryFrame = frame
				found = true
			}
			continue
		default:
			break drain
		}
	}
	require.True(t, found, "fixture: the provider_retry frame reaches the chat's connection")

	text, _ := retryFrame["text"].(string)
	require.NotEmpty(t, text, "§7.4 R2-MAJ-006: the retry frame carries the server-assembled `text` (G4: absent today)")
	assert.Contains(t, text, "I can't reach OpenRouter: connection refused.",
		"§13.2 N2 with-cause row: the observed reason fills {reason} with its fixed §13.2 word")
}
