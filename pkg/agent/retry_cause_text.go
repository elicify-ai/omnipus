package agent

import (
	"errors"
	"fmt"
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

// RetryCauseText is the server `text` of a provider_retry frame: the §13.2
// N2 retrying sentence without the retry clause (the client appends
// "Retrying in … (attempt n of max)…" from the typed facts, R2-MAJ-006).
//
//	network, cause observed: I can't reach {provider}: {reason}.
//	API:                     {provider} answered with an error: "{provider_says}".
//	                         ({provider} answered with an error. when no words)
//	no cause known yet:      I can't get a reply from {provider} yet.
func RetryCauseText(providerID, failureClass, failureReason, providerSays string) string {
	name := scrubDetailText(providers.DisplayName(providerID))
	switch failureClass {
	case string(providers.FailureClassNetwork):
		if words, ok := networkReasonWords[failureReason]; ok {
			return fmt.Sprintf("I can't reach %s: %s.", name, words)
		}
	case string(providers.FailureClassAPI):
		if says := mainLineQuote(providerSays); says != "" {
			return name + " answered with an error: \"" + says + "\"."
		}
		return name + " answered with an error."
	}
	return fmt.Sprintf("I can't get a reply from %s yet.", name)
}

// mainLineQuote shortens a provider quote to the main-line cap.
func mainLineQuote(says string) string {
	if utf8.RuneCountInString(says) <= mainLineQuoteMaxRunes {
		return says
	}
	runes := []rune(says)
	return string(runes[:mainLineQuoteMaxRunes]) + "…"
}
