// provider_error_mask.go — notifications spec §15.1 / D81 at the agent's
// ingress: the whole provider response is masked before anything reads,
// selects, logs or forwards it. runProviderAttempt applies it to every
// failed attempt the moment the provider call returns, so the live error
// event, the log lines and every later extraction see the masked text only.
package agent

import (
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// maskProviderErrorText masks, in place, the provider-supplied text of every
// provider error reachable from err: a ProviderError's Body and BodyPreview,
// a StreamProviderError's Message. The error values belong to this one
// attempt, so masking them in place masks every wrapper that formats them
// (the fallback chain's FailoverError and FallbackExhaustedError included).
// When masking itself fails, the text is dropped, never kept (§15.1).
func maskProviderErrorText(err error) {
	walkErrorTree(err, 0, func(e error) {
		switch v := e.(type) { //nolint:errorlint // walkErrorTree visits every layer; each node is checked on its own
		case *common.ProviderError:
			if v != nil {
				v.Body = maskedOrDropped(v.Body)
				v.BodyPreview = maskedOrDropped(v.BodyPreview)
			}
		case *common.StreamProviderError:
			if v != nil {
				v.Message = maskedOrDropped(v.Message)
			}
		}
	})
}

// maxErrorTreeDepth bounds the walk; real chains are a few layers deep.
const maxErrorTreeDepth = 64

// walkErrorTree calls visit for err and for every error reachable from it
// through Unwrap() error and Unwrap() []error.
func walkErrorTree(err error, depth int, visit func(error)) {
	if err == nil || depth > maxErrorTreeDepth {
		return
	}
	visit(err)
	switch u := err.(type) { //nolint:errorlint // unwrapping layer by layer is the point of the walk
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			walkErrorTree(inner, depth+1, visit)
		}
	case interface{ Unwrap() error }:
		walkErrorTree(u.Unwrap(), depth+1, visit)
	}
}

// maskedOrDropped is the masked text, or "" when masking failed. The one
// ERROR names why (the panic type and stack, never the text) so a masking
// failure is diagnosable.
func maskedOrDropped(s string) string {
	if s == "" {
		return s
	}
	masked, failure := logger.MaskSecretTextOrFailure(s)
	if failure != nil {
		logger.ErrorCF("agent", "provider error text could not be masked and was dropped",
			map[string]any{"panic_type": failure.PanicType, "stack": failure.Stack})
		return ""
	}
	return masked
}
