package anthropicprovider

import (
	"encoding/json"
	"errors"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// streamEventError turns an error the provider reported inside its 200
// stream (the SDK's *anthropic.Error from an `event: error`) into the typed
// stream error every classifier reads, whether or not usage arrived first:
// the error's type as the code, its own message, and the documented
// error.error_type OpenRouter adds on the Anthropic Messages protocol
// (refusal, content_policy_violation, ...;
// https://openrouter.ai/docs/api-reference/errors). The SDK error stays in
// the chain. An HTTP error status is not a stream event: the request's error
// boundary (error_boundary.go) owns those.
//
// Message holds only the envelope's own error.message, because it is the
// text the chat quotes as the provider's words. The SDK's rendered error
// text names the request (method and URL) and is never copied into it: an
// envelope without a message leaves Message empty.
func streamEventError(err error) error {
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) || (apiErr.StatusCode != 0 && (apiErr.StatusCode < 200 || apiErr.StatusCode > 299)) {
		return err
	}
	envelope := streamEnvelope(apiErr)
	streamErr := &common.StreamProviderError{
		Code:      string(apiErr.Type()),
		Message:   envelope.Error.Message,
		ErrorType: envelope.Error.ErrorType,
	}
	if streamErr.Code == "" {
		streamErr.Code = envelope.Error.Type
	}
	if streamErr.Code == "" {
		streamErr.Code = "error"
	}
	return errors.Join(err, streamErr)
}

// streamErrorEnvelope is the `error` object of an Anthropic error event.
type streamErrorEnvelope struct {
	Error struct {
		Type      string `json:"type"`
		Message   string `json:"message"`
		ErrorType string `json:"error_type"`
	} `json:"error"`
}

// streamEnvelope reads the error event body the SDK has already parsed to
// build apiErr. A body it cannot read gives the zero envelope: no message,
// no type.
func streamEnvelope(apiErr *anthropic.Error) streamErrorEnvelope {
	var envelope streamErrorEnvelope
	if json.Unmarshal([]byte(apiErr.RawJSON()), &envelope) != nil {
		return streamErrorEnvelope{}
	}
	return envelope
}
