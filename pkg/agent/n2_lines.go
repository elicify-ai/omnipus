// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// n2_lines.go — the N2 lines of notifications spec §13.2: the server picks
// the catalogue variant of `network`, `provider_error` and `provider_stalled`
// from the observed facts (provider, host, reason, the provider's words) and
// fills its slots. The sentences live in the contract (LLMError.yaml
// x-user-messages); only the choice of variant and two clause drops are
// here:
//
//   - the no-quote form drops `: "{provider_says}"` when the provider's
//     words are not known (§13.2, API rows);
//   - the no-host form drops ` ({host})` when the endpoint's host is not
//     known (§13.2, stalled row; the API final line is read the same way).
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
)

// n2QuoteClause and n2HostClause are the clauses the no-quote and no-host
// forms drop from a template.
const (
	n2QuoteClause = `: "{provider_says}"`
	n2HostClause  = " ({host})"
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

// n2DropClauses applies the no-quote and no-host forms to template for the
// facts that are missing.
func n2DropClauses(template string, f n2Facts) string {
	if f.Says == "" {
		template = strings.Replace(template, n2QuoteClause, "", 1)
	}
	if f.Host == "" {
		template = strings.Replace(template, n2HostClause, "", 1)
	}
	return template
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
		return n2Fill(n2DropClauses(n2Variant(code, n2Final, false), f), f), true
	case CodeProviderStalled:
		if f.Minutes <= 0 {
			return "", false
		}
		return n2Fill(n2DropClauses(n2Variant(code, n2Final, false), f), f), true
	}
	return "", false
}

// n2DerivedForms lists the clause-dropped forms of a code's variants, so
// the trust check (matchesCatalogueSentence) accepts a no-quote or no-host
// line as the catalogue sentence it is.
func n2DerivedForms(code LLMErrorCode) []string {
	if code != CodeProviderError && code != CodeProviderStalled {
		return nil
	}
	var out []string
	for _, template := range generated.LLMErrorMessageVariants[string(code)] {
		for _, f := range []n2Facts{{Host: "h"}, {Says: "s"}, {}} {
			if form := n2DropClauses(template, f); form != template {
				out = append(out, form)
			}
		}
	}
	return out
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
	if host == "" {
		host = common.FailureHost(err)
	}
	return provider, model, host
}
