// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// n2_lines.go — the N2 lines of notifications spec §13.2: the server picks
// the catalogue variant of `network`, `provider_error` and `provider_stalled`
// from the observed facts (provider, host, reason, the provider's words) and
// fills its slots. The sentences live in the contract (LLMError.yaml
// x-user-messages), one explicit variant per case; only the choice of
// variant key is here:
//
//   - a `_no_quote` key when the provider's words are not known (§13.2,
//     API rows);
//   - a `_no_host` key when the endpoint's host is not known (§13.2,
//     stalled row and API final row).
//
// A network failure with no known host (or no provider or no reason words)
// uses the code's plain message, the no-facts sentence.
package agent

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// N2 catalogue keys (notifications spec §13.2, line names of the table).
const (
	n2Retrying           = "retrying"
	n2RetryingNoCause    = "retrying_no_cause"
	n2RetryingNoProvider = "retrying_no_provider"
	n2FinalDNS           = "final_dns"
	n2FinalTLS           = "final_tls"
	n2Final              = "final"
	n2RetryingNoQuote    = "retrying_no_quote"
	n2FinalNoQuote       = "final_no_quote"
	n2FinalNoHost        = "final_no_host"
	n2FinalNoHostNoQuote = "final_no_host_no_quote"
)

// n2Facts are the observed facts an N2 line is filled from. Provider is the
// provider id (its display name fills {provider}); Reason is a
// providers.FailureReason* value.
type n2Facts struct {
	Provider string
	Host     string
	Reason   string
	Says     string
	Minutes  int
}

// n2Variant returns the chat (neutral false) or neutral template of a
// code's variant, "" when the catalogue has none.
func n2Variant(code LLMErrorCode, key string, neutral bool) string {
	if neutral {
		return generated.LLMErrorNeutralVariants[string(code)][key]
	}
	return generated.LLMErrorMessageVariants[string(code)][key]
}

// n2Fill replaces the N2 slots of template with the facts. The provider's
// display name and words are scrubbed like every other slot value.
func n2Fill(template string, f n2Facts) string {
	return strings.NewReplacer(
		"{provider}", scrubSlotLabel(providers.DisplayName(f.Provider)),
		"{host}", f.Host,
		"{reason}", providers.FailureReasonWords(f.Reason),
		"{provider_says}", f.Says,
		"{minutes}", strconv.Itoa(f.Minutes),
	).Replace(template)
}

// n2ProviderErrorKey picks the provider_error variant key for the facts:
// the retrying or final line, without the quote when the provider's words
// are not known and, on the final line, without the host when it is not
// known.
func n2ProviderErrorKey(final bool, f n2Facts) string {
	switch {
	case !final && f.Says == "":
		return n2RetryingNoQuote
	case !final:
		return n2Retrying
	case f.Host == "" && f.Says == "":
		return n2FinalNoHostNoQuote
	case f.Host == "":
		return n2FinalNoHost
	case f.Says == "":
		return n2FinalNoQuote
	default:
		return n2Final
	}
}

// n2RetryText is the server `text` of a provider_retry frame (§7.4): the
// cause sentence without the retry clause, in the chat voice. A retry
// without a known provider uses retrying_no_provider whatever the cause; a
// provider answer (API class) quotes the provider when its words are known;
// a network failure names its reason; anything else is retrying_no_cause.
func n2RetryText(f n2Facts, class providers.FailureClass) string {
	if f.Provider == "" {
		return n2Variant(CodeNetwork, n2RetryingNoProvider, false)
	}
	switch {
	case class == providers.FailureClassAPI:
		return n2Fill(n2Variant(CodeProviderError, n2ProviderErrorKey(false, f), false), f)
	case class == providers.FailureClassNetwork && providers.FailureReasonWords(f.Reason) != "":
		return n2Fill(n2Variant(CodeNetwork, n2Retrying, false), f)
	default:
		return n2Fill(n2Variant(CodeNetwork, n2RetryingNoCause, false), f)
	}
}

// n2FinalMessage returns the final chat line of code for the facts, and
// false when code has no N2 final line for them (the caller keeps its
// message, which for these codes is the no-facts sentence).
func n2FinalMessage(code LLMErrorCode, f n2Facts) (string, bool) {
	if f.Provider == "" {
		return "", false
	}
	switch code {
	case CodeNetwork:
		if f.Host == "" || providers.FailureReasonWords(f.Reason) == "" {
			return "", false
		}
		key := n2Final
		switch f.Reason {
		case providers.FailureReasonDNS:
			key = n2FinalDNS
		case providers.FailureReasonTLS:
			key = n2FinalTLS
		}
		return n2Fill(n2Variant(code, key, false), f), true
	case CodeProviderError:
		return n2Fill(n2Variant(code, n2ProviderErrorKey(true, f), false), f), true
	case CodeProviderStalled:
		if f.Minutes <= 0 {
			return "", false
		}
		key := n2Final
		if f.Host == "" {
			key = n2FinalNoHost
		}
		return n2Fill(n2Variant(code, key, false), f), true
	}
	return "", false
}

// applyN2Final fills llm's final N2 line from the failing attempt: the
// reason of err, the host and provider words pe captured. It also records
// the facts the line used (host, status, provider words) on llm.
func applyN2Final(llm *LLMError, pe *ProviderError, err error) {
	if pe != nil {
		if llm.Host == "" {
			llm.Host = pe.Host
		}
		if llm.HTTPStatus == 0 && pe.Status > 0 {
			llm.HTTPStatus = pe.Status
		}
		if llm.ProviderSays == "" && pe.Body != "" {
			if says, ok := extractProviderSays(pe.Body); ok {
				llm.ProviderSays = says
			}
		}
	}
	if llm.Provider == "" && (llm.Code == CodeNetwork || llm.Code == CodeProviderError) {
		// The synthetic carrier of a failure with no status or body is
		// dropped before classification; the attempt still names itself on
		// err's chain.
		llm.Provider, llm.Model, _ = attemptIdentity(err)
	}
	if llm.Host == "" {
		llm.Host = common.FailureHost(err)
	}
	f := n2Facts{Provider: llm.Provider, Host: llm.Host, Says: llm.ProviderSays}
	if class, reason, ok := providers.ClassifyFailure(err); ok && class == providers.FailureClassNetwork {
		f.Reason = reason
	}
	switch llm.Code {
	case CodeNetwork, CodeProviderError:
		if sentence, ok := n2FinalMessage(llm.Code, f); ok {
			llm.Message = sentence
			llm.ProviderMessage = true
		} else if llm.Code == CodeNetwork {
			llm.Message = defaultUserMessage(CodeNetwork)
		}
	}
}

// applyStreamProviderAnswer fills the final line of a stream that the
// provider ended with its own error code (a server fault, or a code the kind
// table does not know): the provider answered, so the line is
// provider_error's API line with the provider's own words, extracted and
// masked as for an HTTP answer, and the class is "api" (notifications spec
// §7.4, §13.2, §13.3). A server fault stays retryable like a 408 or 5xx
// answer; an unknown code keeps provider_error's own rule.
func applyStreamProviderAnswer(llm *LLMError, failed error, serverFault bool) {
	llm.Code = CodeProviderError
	llm.Retryable = isRetryable(CodeProviderError) || serverFault
	llm.FailureClass = string(providers.FailureClassAPI)
	if llm.Provider == "" {
		llm.Provider, llm.Model, llm.Host = attemptIdentity(failed)
	}
	if llm.ProviderSays == "" {
		llm.ProviderSays = attemptProviderSays(failed)
	}
	f := n2Facts{Provider: llm.Provider, Host: llm.Host, Says: llm.ProviderSays}
	if sentence, ok := n2FinalMessage(CodeProviderError, f); ok {
		llm.Message = sentence
		llm.ProviderMessage = true
	} else {
		llm.Message = defaultUserMessage(CodeProviderError)
	}
}

// providerFailureClass is the §7.4/§14.1 class of a provider failure:
// "api" when the provider answered with an error status, else the class
// the shared classifier reads off err ("network" or "api"); "" for the
// unknown class or no error.
func providerFailureClass(pe *ProviderError, err error) string {
	if pe != nil && pe.Status >= 400 {
		return string(providers.FailureClassAPI)
	}
	class, _, ok := providers.ClassifyFailure(err)
	if !ok || class == providers.FailureClassUnknown {
		return ""
	}
	return string(class)
}

// stallMinutes is the silence of a stall error in whole minutes, rounded
// up; 0 when err carries none.
func stallMinutes(err error) int {
	var se *common.StallError
	if !errors.As(err, &se) || se.SilentFor <= 0 {
		return 0
	}
	return int((se.SilentFor + time.Minute - 1) / time.Minute)
}

// attemptIdentity is the provider, model and host of the failing attempt
// named anywhere on err's chain: an agent *ProviderError, else a
// *providers.FailoverError.
func attemptIdentity(err error) (provider, model, host string) {
	var ape *ProviderError
	if errors.As(err, &ape) && ape != nil {
		provider, model, host = ape.Provider, ape.Model, ape.Host
	}
	var fe *providers.FailoverError
	if provider == "" && errors.As(err, &fe) && fe != nil {
		provider, model = fe.Provider, fe.Model
	}
	var ue *providers.UnclassifiedAttemptError
	if provider == "" && errors.As(err, &ue) && ue != nil {
		provider, model = ue.Provider, ue.Model
	}
	if host == "" {
		host = common.FailureHost(err)
	}
	return provider, model, host
}

// providerRetryText is the server `text` of the retry frame for a failed
// attempt of provider (notifications spec §7.4, §13.2): the observed class
// and reason of err pick the line; a provider answer quotes the provider's
// words when it carried them. An empty stream names no cause.
func providerRetryText(provider string, err error) string {
	f := n2Facts{Provider: provider}
	class, reason, ok := providers.ClassifyFailure(err)
	if !ok || errors.Is(err, common.ErrEmptyStream) {
		class = ""
	}
	switch class {
	case providers.FailureClassNetwork:
		f.Reason = reason
	case providers.FailureClassAPI:
		f.Says = attemptProviderSays(err)
	}
	return n2RetryText(f, class)
}

// FrameText is the retry frame's `text`: the cause sentence the emitter
// assembled, or, for an emitter that observed no cause, the no-cause line
// for its provider (retrying_no_provider when the provider is not known).
func (p LLMRetryPayload) FrameText() string {
	if p.Text != "" {
		return p.Text
	}
	return n2RetryText(n2Facts{Provider: p.Provider}, "")
}

// attemptProviderSays is the provider's own words in a failed attempt's
// answer (notifications spec §13.3), masked; "" when the attempt carried
// none (a skipped candidate, a network failure, an empty body).
func attemptProviderSays(attemptErr error) string {
	if attemptErr == nil {
		return ""
	}
	var pe *common.ProviderError
	var spe *common.StreamProviderError
	text := ""
	switch {
	case errors.As(attemptErr, &pe) && pe != nil:
		text = pe.Body
	case errors.As(attemptErr, &spe) && spe != nil:
		text = spe.Message
	}
	says, ok := extractProviderSays(text)
	if !ok {
		return ""
	}
	return says
}
