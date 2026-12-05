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
func streamEventError(err error) error {
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) || (apiErr.StatusCode != 0 && (apiErr.StatusCode < 200 || apiErr.StatusCode > 299)) {
		return err
	}
	var envelope struct {
		Error struct {
			Type      string `json:"type"`
			Message   string `json:"message"`
			ErrorType string `json:"error_type"`
		} `json:"error"`
	}
	streamErr := &common.StreamProviderError{Code: string(apiErr.Type()), Message: err.Error()}
	// The SDK has already parsed this JSON to build apiErr; a body it could
	// not read further keeps the SDK's type and the rendered error text.
	if json.Unmarshal([]byte(apiErr.RawJSON()), &envelope) == nil {
		if streamErr.Code == "" {
			streamErr.Code = envelope.Error.Type
		}
		if envelope.Error.Message != "" {
			streamErr.Message = envelope.Error.Message
		}
		streamErr.ErrorType = envelope.Error.ErrorType
	}
	if streamErr.Code == "" {
		streamErr.Code = "error"
	}
	return errors.Join(err, streamErr)
}
