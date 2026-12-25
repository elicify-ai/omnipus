package agent

// Notifications spec §13.2 and §13.7 (the sentence per code, filled from the
// failing attempt's facts), §11.4 (message_assembled is set by the server
// assembly only, and replaces provider_message) and scenario S-132. Test plan
// T-45.
//
// Sentences are the approved §13.2 / wording-baseline forms with the slots
// filled from the inputs below; where a sentence is read from the catalogue,
// catalogue_wording_baseline_1604_test.go pins its wording. The trust flag and
// the provider's words are read from the JSON the wire carries, so the field
// names are the contract's.
//
// Not covered here: the final network and provider-error forms that name the
// host, which no field carries into the assembly yet (a network failure with no
// known host is covered); the replay accessor after a reload is a gateway
// matter.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

var (
	perCodeStatus    = regexp.MustCompile(`\b[45][0-9]{2}\b`)
	perCodeEmptySlot = regexp.MustCompile(`\{[a-z_]*\}|""|“”`)
)

// wireJSON renders the wire value the way it crosses the boundary.
func wireJSON(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	out := map[string]any{}
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestPerCodeFactsAndVariants(t *testing.T) {
	const providerID, model = "openrouter", "m1"
	name := providers.DisplayName(providerID)
	tooLarge := generated.LLMErrorMessageVariants["request_too_large"]["provider_message_quoted"]
	require.NotEmpty(t, tooLarge, "instrument: the request_too_large variant was read")

	quoted := []struct {
		code, says, want string
		status           int
	}{
		{
			code: "provider_auth_failed", status: 401, says: "Incorrect API key provided",
			want: fmt.Sprintf(`%s rejected the API key: "Incorrect API key provided". Update the key in Settings → Providers.`, name),
		},
		{
			code: "rate_limited", status: 429, says: "Rate limit reached for requests",
			want: fmt.Sprintf(`%s is limiting requests: "Rate limit reached for requests". Retry in a moment, or switch model.`, name),
		},
		{
			code: "quota_billing", status: 402, says: "Insufficient credits",
			want: fmt.Sprintf(`%s says your account is out of credit: "Insufficient credits". Top up your %s account, or switch to another provider.`, name, name),
		},
		{
			code: "model_retired", status: 404, says: "m1 has been decommissioned",
			want: fmt.Sprintf(`%s no longer offers m1: "m1 has been decommissioned". Pick a new model in the agent's settings.`, name),
		},
		{
			code: "request_too_large", status: 413, says: "Payload too large",
			want: wordingQuotes.Replace(strings.NewReplacer(
				"{model}", model, "{provider}", name, "{provider_says}", "Payload too large").Replace(tooLarge)),
		},
		{
			code: "context_too_long", status: 400, says: "This model's maximum context length is 8192 tokens",
			want: fmt.Sprintf(`This conversation is too long for m1, even after I trimmed older turns. %s said: "This model's maximum context length is 8192 tokens". Start a new chat, or switch to a model that can hold more text.`, name),
		},
	}
	for _, row := range quoted {
		t.Run(row.code+" quotes the provider and is marked assembled", func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"error": map[string]any{"message": row.says}})
			require.NoError(t, err)

			wire := WireLLMError(ErrorPayload{
				ProviderError: &ProviderError{Status: row.status, Body: string(body), Provider: providerID, Model: model},
				Message:       "provider request failed",
			})

			assert.Equal(t, row.code, wire.Code)
			main := wordingQuotes.Replace(wire.Message)
			assert.Equal(t, row.want, main)
			assert.NotRegexp(t, perCodeStatus, main, "no status code on the main line")
			assert.NotRegexp(t, perCodeEmptySlot, wire.Message)
			got := wireJSON(t, wire)
			assert.Equal(t, true, got["message_assembled"])
			assert.NotContains(t, got, "provider_message", "replaced, no alias")
			assert.Equal(t, row.says, got["provider_says"])
		})
	}

	t.Run("a 503 is the provider answering with an error, not a network failure", func(t *testing.T) {
		wire := WireLLMError(ErrorPayload{
			ProviderError: &ProviderError{Status: 503, Body: `{"error":{"message":"Overloaded"}}`, Provider: providerID, Model: model},
			Message:       "provider request failed",
		})

		assert.Equal(t, "provider_error", wire.Code)
		assert.Contains(t, wordingQuotes.Replace(wire.Message), `answered with an error: "Overloaded"`)
		assert.NotRegexp(t, perCodeStatus, wire.Message)
		assert.Equal(t, "api", wireJSON(t, wire)["failure_class"])
	})

	t.Run("the Judge's sentence with its reason is kept and marked assembled (S-132)", func(t *testing.T) {
		sentence := "I couldn't save the Judge's conclusion: the disk is full. Reload the chat; if it repeats, check disk space."

		wire := WireLLMError(ErrorPayload{Code: "judge_conclusion_failed", Message: sentence})

		assert.Equal(t, sentence, wire.Message)
		assert.Equal(t, true, wireJSON(t, wire)["message_assembled"])
	})

	t.Run("text the assembly did not write is never marked (S-132)", func(t *testing.T) {
		limiter := WireLLMError(ErrorPayload{Code: "rate_limited", Message: "rate limit: llm_calls_per_minute (retry after 3s)"})
		assert.NotEqual(t, true, wireJSON(t, limiter)["message_assembled"], "code %q, sent %q", limiter.Code, limiter.Message)
		// S-132: the reader sees the catalogue sentence of the code, never the
		// limiter's own words.
		assert.Equal(t, UserMessageForCode(CodeRateLimited), limiter.Message)

		// The same holds for the other codes whose catalogue sentence has no
		// slot to fill: other text gives way to that sentence, unmarked.
		for code, sentence := range map[string]string{
			"provider_error": UserMessageForCode(CodeProviderError),
			"network":        UserMessageForCode(CodeNetwork),
		} {
			other := WireLLMError(ErrorPayload{Code: code, Message: "upstream refused: request 42 rejected"})
			assert.Equal(t, sentence, other.Message, "code %q", code)
			assert.NotEqual(t, true, wireJSON(t, other)["message_assembled"], "code %q, sent %q", other.Code, other.Message)
		}

		raw := WireLLMError(ErrorPayload{
			ProviderError: &ProviderError{Status: 418, Body: "teapot says no"},
			Message:       "teapot says no",
		})
		assert.NotEqual(t, "teapot says no", raw.Message)
		assert.NotEqual(t, true, wireJSON(t, raw)["message_assembled"], "code %q, sent %q", raw.Code, raw.Message)
	})

	t.Run("a stalled provider with a known name uses the N2 line without a host", func(t *testing.T) {
		llm := TranslateTurnError(&ProviderError{
			Provider: providerID,
			Model:    model,
			Err:      common.NewStallError(5 * time.Minute),
		})

		assert.Equal(t, CodeProviderStalled, llm.Code)
		assert.Equal(t,
			fmt.Sprintf("%s stopped sending data for 5 min, so I ended the call. Fix: retry; if it happens again, switch model.", name),
			wordingQuotes.Replace(llm.Message))
	})

	t.Run("a network failure with no known host uses the no-facts sentence in chat and outside it", func(t *testing.T) {
		refused := errors.New("dial tcp: connect: connection refused")
		failures := map[string]error{
			"no provider identity":        refused,
			"provider known, host is not": &ProviderError{Provider: providerID, Model: model, Err: refused},
		}
		for situation, failure := range failures {
			t.Run(situation, func(t *testing.T) {
				llm := TranslateTurnError(failure)

				require.Equal(t, CodeNetwork, llm.Code)
				assert.Equal(t,
					wordingQuotes.Replace(UserMessageForCode(CodeNetwork)),
					wordingQuotes.Replace(llm.Message))
				assert.Equal(t,
					"The model provider can't be reached. Check your network or proxy, then retry.",
					wordingQuotes.Replace(turnErrorUserText(failure)))
			})
		}
	})

	t.Run("a stalled provider without a name leaves no empty slot", func(t *testing.T) {
		llm := TranslateTurnError(common.NewStallError(5 * time.Minute))

		assert.Equal(t, CodeProviderStalled, llm.Code)
		assert.NotRegexp(t, perCodeEmptySlot, llm.Message)
		assert.NotRegexp(t, perCodeStatus, llm.Message)
	})
}
