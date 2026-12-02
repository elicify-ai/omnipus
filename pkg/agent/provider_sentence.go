// provider_sentence.go — the server-side assembly of the §13.2 catalogue
// sentences that name the failing attempt (notifications spec §13.2, §13.7):
// the quoted form when the provider's own message was received, the provider
// form when only identity is known, and the N2 final lines of `network` and
// `provider_error` with {host}, {reason} and the closed {fix} slot. The
// sentences themselves are contract data (LLMError.yaml x-user-messages);
// this file only picks a template and fills its slots — no clause logic.
package agent

import (
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// providerSentenceFacts are the failing attempt's facts a catalogue sentence
// may name. An empty field is an absent fact.
type providerSentenceFacts struct {
	provider string // provider id; rendered as its catalog display name
	model    string
	says     string // provider_says, already extracted and masked (§13.3)
	host     string
	class    string // failure class (§14.1): network | api
	reason   string // failure reason (§14.1); fills {reason} for network only
	minutes  int    // the silence limit that fired, whole minutes (stalled final)
}

// sentenceFactsOf reads the facts off a failing attempt's ProviderError.
func sentenceFactsOf(pe *ProviderError) providerSentenceFacts {
	if pe == nil {
		return providerSentenceFacts{}
	}
	f := providerSentenceFacts{provider: pe.Provider, model: pe.Model, host: providerHost(pe.Provider)}
	f.says, _ = providerSaysOf(pe)
	if class, reason, ok := providers.ClassifyFailure(providerErrorCause(pe)); ok {
		f.class, f.reason = string(class), reason
	}
	return f
}

// providerSentence returns the most specific catalogue sentence for code
// whose every slot has a fact, or "" when the code has no provider-naming
// sentence or identity is unknown (the caller keeps the catalogue message).
func providerSentence(code LLMErrorCode, f providerSentenceFacts) string {
	if f.provider == "" {
		return ""
	}
	for _, tmpl := range sentenceCandidates(code) {
		if s, ok := fillSentence(code, tmpl, f); ok {
			return s
		}
	}
	return ""
}

// sentenceCandidates lists a code's provider-naming templates, most specific
// first. network and provider_error use their N2 final variants (§13.2); a
// quote is kept before a host (D28: never hide the provider's message).
func sentenceCandidates(code LLMErrorCode) []string {
	v := generated.LLMErrorMessageVariants[string(code)]
	switch code {
	case CodeNetwork:
		return []string{v["final"], v["final_no_host"], v["final_no_reason"], v["final_bare"]}
	case CodeProviderError:
		return []string{v["final"], v["final_no_host"], v["final_no_quote"], v["final_no_host_no_quote"]}
	case CodeProviderStalled:
		return []string{v["final"], v["final_no_host"]}
	}
	return []string{
		generated.LLMErrorProviderMessagesQuoted[string(code)],
		generated.LLMErrorProviderMessages[string(code)],
	}
}

// RetryCauseText is the retry frame's server `text` (§7.4, §13.2 N2 retry
// rows): the cause sentence WITHOUT the retry clause, which the browser adds.
// The network sentence needs a known network reason, the API sentence quotes
// the provider's message when one was received, and anything else is the
// no-cause form. Every slot value is masked (§15.1).
func RetryCauseText(providerID, failureClass, failureReason, providerSays string) string {
	f := providerSentenceFacts{provider: providerID, says: providerSays, class: failureClass, reason: failureReason}
	network := generated.LLMErrorMessageVariants[string(CodeNetwork)]
	api := generated.LLMErrorMessageVariants[string(CodeProviderError)]
	candidates := make([]string, 0, 3)
	switch failureClass {
	case string(providers.FailureClassNetwork):
		candidates = append(candidates, network["retrying"])
	case string(providers.FailureClassAPI):
		candidates = append(candidates, api["retrying"], api["retrying_no_quote"])
	}
	candidates = append(candidates, network["retrying_no_cause"])
	for _, tmpl := range candidates {
		if s, ok := fillSentence(CodeNetwork, tmpl, f); ok {
			return s
		}
	}
	return ""
}

// fillSentence fills every slot of tmpl from f, or reports false when the
// template is empty or any slot has no fact — never a literal or empty slot.
func fillSentence(code LLMErrorCode, tmpl string, f providerSentenceFacts) (string, bool) {
	if tmpl == "" {
		return "", false
	}
	pairs := make([]string, 0, 12)
	for _, slot := range messageSlotPattern.FindAllString(tmpl, -1) {
		value := slotValue(code, slot, f)
		if value == "" {
			return "", false
		}
		pairs = append(pairs, slot, value)
	}
	return strings.NewReplacer(pairs...).Replace(tmpl), true
}

// slotValue is one slot's fact, masked where it can carry outside text.
func slotValue(code LLMErrorCode, slot string, f providerSentenceFacts) string {
	switch slot {
	case "{provider}":
		if f.provider == "" {
			return ""
		}
		return scrubDetailText(providers.DisplayName(f.provider))
	case "{model}":
		return scrubDetailText(f.model)
	case "{provider_says}":
		says := scrubDetailText(f.says)
		if strings.ContainsAny(says, "{}") {
			// A brace would read as a slot to the catalogue trust check
			// (assembledCatalogueSentence); the no-quote form is used instead.
			return ""
		}
		return mainLineQuote(says)
	case "{host}":
		return f.host
	case "{reason}":
		if f.class != string(providers.FailureClassNetwork) {
			return ""
		}
		return networkReasonWords[f.reason]
	case "{minutes}":
		if f.minutes <= 0 {
			return ""
		}
		return strconv.Itoa(f.minutes)
	case "{fix}":
		return generated.LLMErrorFixes[fixKeyFor(code, f)]
	}
	return ""
}

// fixKeyFor picks the closed {fix} value (§13.2): network by reason, the API
// final line, or the stalled final line.
func fixKeyFor(code LLMErrorCode, f providerSentenceFacts) string {
	switch code {
	case CodeNetwork:
		switch f.reason {
		case providers.FailureReasonDNS:
			return "network_dns"
		case providers.FailureReasonTLS:
			return "network_tls"
		}
		return "network_other"
	case CodeProviderError:
		return "api_final"
	case CodeProviderStalled:
		return "stalled_final"
	}
	return ""
}

// turnSentenceFacts are the facts for a turn-level presentation: the failing
// attempt's when its ProviderError is on the chain, otherwise the identity
// the translated error already carries.
func turnSentenceFacts(pe *ProviderError, llm LLMError) providerSentenceFacts {
	if pe != nil {
		return sentenceFactsOf(pe)
	}
	return providerSentenceFacts{provider: llm.Provider, model: llm.Model, host: providerHost(llm.Provider)}
}
