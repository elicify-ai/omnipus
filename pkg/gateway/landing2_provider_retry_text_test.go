// landing2_provider_retry_text_test.go — the §7.4 R2-MAJ-006 retry-frame RED
// row (spec a194b2d98 §7.4 ProviderRetryFrame row, "Who writes what on a
// retry line", §11.2 ProviderRetryFrame carrier row, §11.4 item 3; S-51,
// S-131's backend half).
//
// RED contract: the server assembles the FINISHED cause sentence into the
// frame's new required `text` — without the retry clause. The countdown is
// browser-filled from the typed facts (retry_at/sent_at/attempt/max_attempts),
// so no server text may carry "Retrying in" (R2-MAJ-006). Today the frame has
// no text field at all, so the RED fires on the missing sentence.
package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

func TestProviderRetryFrame_CarriesTheCauseSentenceText(t *testing.T) {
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
		}
		break
	}
	require.True(t, found, "fixture: the provider_retry frame reaches the chat's connection")

	// §13.2 N2 rows: with a cause observed the sentence is "I can't reach
	// {provider}: {reason}." (§1065); with NO cause known yet it is "I can't
	// get a reply from {provider} yet." (§1066). This payload carries no
	// observed cause — Reason "network" is the legacy retry-cause CODE, not an
	// observed reason — so the server can only assemble the §1066 form.
	text, ok := retryFrame["text"].(string)
	require.True(t, ok, "§7.4 R2-MAJ-006: the retry frame carries the server-assembled `text` — today the field does not exist")
	assert.Equal(t, "I can't get a reply from OpenRouter yet.", text,
		"§13.2 §1066: no observed cause in the retry payload — the sentence is the no-cause form")
	assert.NotContains(t, text, "connection refused",
		"§13.2 §1065: the with-cause sentence is reserved for payloads that carry an observed cause — its own subtest when the retry payload does")
	assert.NotContains(t, text, "Retrying in",
		"R2-MAJ-006: no server text contains the retry clause — the browser fills it from the typed facts")
	assert.NotContains(t, text, "attempt", "R2-MAJ-006: the attempt counter lives in the typed facts, not the sentence")

	// The typed facts stay beside the text and feed the browser's clause.
	assert.Equal(t, float64(2), retryFrame["attempt"], "§7.4: the attempt fact is unchanged")
	assert.Equal(t, float64(5), retryFrame["max_attempts"], "§7.4: the max_attempts fact is unchanged")
	assert.Equal(t, "network", retryFrame["error_code"],
		"§7.4: error_code may be network or provider_error for the connection rows")

	// §11.4 item 1: the sentence is assembled by the server — never empty
	// quotes even when the provider said nothing (S-56).
	assert.NotContains(t, text, `""`, "S-56: no empty quotes on the retry line")
}
