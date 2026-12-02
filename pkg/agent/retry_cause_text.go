package agent

import (
	"errors"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// retryCause is the observed cause of a failure being retried.
type retryCause struct {
	class, reason, says string
	status              int
}

// observedRetryCause reads the §14.1 class and reason, the HTTP status and
// the provider's masked words off the failure being retried. A nil or
// cancelled error yields the empty cause (the no-cause sentence).
func observedRetryCause(err error) retryCause {
	class, reason, ok := providers.ClassifyFailure(err)
	if !ok {
		return retryCause{}
	}
	c := retryCause{class: string(class), reason: reason}
	var pe *common.ProviderError
	if errors.As(err, &pe) {
		c.status = pe.Status
		c.says, _ = extractProviderSays(pe.Body)
	}
	var spe *common.StreamProviderError
	if c.says == "" && errors.As(err, &spe) && spe.Cause == nil {
		c.says, _ = extractProviderSays(spe.Message)
	}
	return c
}

// networkReasonWords are the fixed §13.2 {reason} words. http_status,
// invalid_response and unknown never fill {reason}.
var networkReasonWords = map[string]string{
	providers.FailureReasonDNS:                "its address could not be found",
	providers.FailureReasonConnectionRefused:  "connection refused",
	providers.FailureReasonNetworkUnreachable: "the network is unreachable",
	providers.FailureReasonTLS:                "the secure connection failed",
	providers.FailureReasonTimedOut:           "it did not answer in time",
	providers.FailureReasonConnectionDropped:  "the connection dropped",
}

// mainLineQuoteMaxRunes caps a provider quote on the main line (§13.3:
// 300 code points + "…").
const mainLineQuoteMaxRunes = 300

// mainLineQuote shortens a provider quote to the main-line cap.
func mainLineQuote(says string) string {
	if utf8.RuneCountInString(says) <= mainLineQuoteMaxRunes {
		return says
	}
	runes := []rune(says)
	return string(runes[:mainLineQuoteMaxRunes]) + "…"
}
