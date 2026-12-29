package agent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// The founder's preview (2026-10-12) showed "This turn didn't finish, and we
// can't tell why" five times, parent and helper sessions. The gateway log shows
// the real cause each time: a transport failure to the provider with no HTTP
// status ("http2: client connection lost" after a PROTOCOL_ERROR; "dial tcp:
// lookup openrouter.ai: no such host"). classifyByMessage knew rate limits and
// context overflow but no network vocabulary, so these fell to CodeUnknown. The
// strings below are the real log lines.
func TestTranslateTurnError_TransportFailuresAreNamedNotUnknown(t *testing.T) {
	const prefix = `LLM call failed after retries: fallback: unclassified error from openrouter/deepseek/deepseek-v4.1-flash: failed to send request: Post "https://openrouter.ai/api/v1/chat/completions": `
	for _, tail := range []string{
		"http2: client connection lost",
		"dial tcp: lookup openrouter.ai: no such host",
		"dial tcp: lookup openrouter.ai: i/o timeout",
		"stream error: stream ID 89; PROTOCOL_ERROR; received from peer",
		"dial tcp 104.18.2.115:443: connect: connection refused",
		"dial tcp: network is unreachable",
	} {
		t.Run(tail, func(t *testing.T) {
			got := TranslateTurnError(errors.New(prefix + tail))
			assert.Equal(t, CodeNetwork, got.Code, "a transport failure must be named, not 'we can't tell why'")
			// Notifications spec §13.2: a network failure with no known host
			// reads the no-facts sentence (its wording is pinned in
			// catalogue_wording_baseline_1604_test.go) and never mentions the
			// internet.
			assert.Equal(t, UserMessageForCode(CodeNetwork), got.Message)
			assert.NotContains(t, strings.ToLower(got.Message), "internet")
			assert.NotContains(t, got.Message, "can’t tell why")
			for _, internal := range []string{"openrouter.ai", "lookup", "dial", "http2", "deepseek", "stream ID"} {
				assert.NotContains(t, got.Message, internal, "the user-facing text must carry no internals")
			}
			assert.True(t, got.Retryable)
		})
	}
}

// A provider that ended its response with an error after the 200 (#1278) is
// the same family for the person: retry.
func TestTranslateTurnError_MidStreamProviderErrorIsNamed(t *testing.T) {
	// A real call carries the provider's name with its failure.
	err := fmt.Errorf("LLM call failed: %w", &providers.FailoverError{
		Reason: providers.FailoverTimeout, Provider: "openrouter", Model: "m",
		Wrapped: &common.StreamProviderError{Code: "server_error", Message: "Provider disconnected unexpectedly"},
	})
	got := TranslateTurnError(err)
	assert.Equal(t, CodeProviderError, got.Code)
	assert.NotContains(t, got.Message, "can’t tell why")
	assert.Equal(t, providerAnswerSentence("Provider disconnected unexpectedly"), got.Message)
	assert.True(t, got.Retryable)

	// With no provider name on the failure the line is the provider_error
	// message of contracts/components/schemas/LLMError.yaml, with none of the
	// provider's words.
	bare := TranslateTurnError(fmt.Errorf("LLM call failed: %w",
		&common.StreamProviderError{Code: "server_error", Message: "Provider disconnected unexpectedly"}))
	assert.Equal(t, CodeProviderError, bare.Code)
	assert.Equal(t, generated.LLMErrorUserMessages[string(CodeProviderError)], bare.Message)
	assert.NotContains(t, bare.Message, "Provider disconnected")
	assert.True(t, bare.Retryable)
}

// Errors that are not transport failures still fall to the generic text.
func TestTranslateTurnError_UnrelatedErrorStaysUnknown(t *testing.T) {
	got := TranslateTurnError(errors.New("something nobody anticipated"))
	assert.Equal(t, CodeUnknown, got.Code)
}

// R2-S1-03: the words follow the provider's own code, not one network text.
func TestTranslateTurnError_MidStreamErrorFollowsItsCode(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		want      LLMErrorCode
		retryable bool
	}{
		{"server_error", "RAWPROVIDERTEXT", CodeProviderError, true},
		{"402", "RAWPROVIDERTEXT", CodeQuotaBilling, false},
		{"401", "RAWPROVIDERTEXT", CodeProviderAuthFailed, false},
		{"429", "RAWPROVIDERTEXT", CodeRateLimited, true},
		{"invalid_request_error", "RAWPROVIDERTEXT", CodeProviderRejected, false},
		{"content_policy_violation", "RAWPROVIDERTEXT", CodeContentPolicy, false},
		// #1857 §13.8.2 A4/A5, R-4, T-52: an unrecognized error inside
		// a 200 stream is promoted only at this terminal presentation.
		{"some_new_code", "RAWPROVIDERTEXT", CodeProviderError, false},
	} {
		var err error = &common.StreamProviderError{Code: tc.code, Message: tc.msg}
		if tc.want == CodeProviderError {
			// The provider answered: the line names it and repeats its words.
			err = &providers.FailoverError{Provider: "openrouter", Model: "m", Wrapped: err}
		}
		got := TranslateTurnError(fmt.Errorf("x: %w", err))
		assert.Equal(t, tc.want, got.Code, "code %q", tc.code)
		if tc.want == CodeProviderError {
			assert.Equal(t, providerAnswerSentence(tc.msg), got.Message, "code %q", tc.code)
		} else {
			assert.NotContains(t, got.Message, "RAWPROVIDERTEXT", "raw provider text must not reach the person")
		}
	}
}

// R2-S1-07: ONE transport-failure vocabulary. The classifier (retry decision),
// the loop's transient check and the translator (the words) must agree on every
// phrase, or a failure is retried but worded "can't tell why" (or the reverse).
func TestTransportFailureVocabulary_ClassifierLoopAndTranslatorAgree(t *testing.T) {
	for _, phrase := range []string{
		"streaming read error: http2: response body closed",
		"http2: server sent GOAWAY and closed the connection",
		"http2: client connection lost",
		"stream error: stream ID 7; INTERNAL_ERROR",
		"read tcp 10.0.0.1:443: connection reset by peer",
		"unexpected EOF",
		"write tcp: broken pipe",
		"use of closed network connection",
		"dial tcp: lookup openrouter.ai: no such host",
		"dial tcp 1.2.3.4:443: connect: connection refused",
		"dial tcp: network is unreachable",
		"net/http: TLS handshake timeout",
		"dial tcp: lookup openrouter.ai: i/o timeout",
	} {
		err := errors.New("failed to send request: Post \"https://x\": " + phrase)
		fe := providers.ClassifyError(err, "p", "m")
		if fe == nil || fe.Reason != providers.FailoverTimeout {
			t.Errorf("%q: classifier = %+v, want FailoverTimeout", phrase, fe)
		}
		if !isTransientStreamError(err) {
			t.Errorf("%q: the loop's transient check does not know it", phrase)
		}
		if got := TranslateTurnError(err).Code; got != CodeNetwork {
			t.Errorf("%q: translated as %s, want network", phrase, got)
		}
	}
}
