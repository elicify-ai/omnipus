// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// translate_error_provider_messages.go — the user-side half of spec §7.3:
// C-5 quota_billing, the model_retired detector, the §6 sentence assembly
// (providerMessageFor), and WireLLMError — the one assembly point that turns
// an ErrorPayload into the contract's LLMError (MAJ-001: the agent assembles
// sentence + facts + flag; the gateway hub is a thin translator).
package agent

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// billingPhrases is the C-5 user-side billing vocabulary (dataset D2) —
// exactly the five phrases; no 402/429 numerals (the status gate is the
// classifier's job), no bare "credit balance", no "plans & billing" (a
// substring of rate-limit prose). Mirror of
// pkg/providers/error_classifier.go::billingPatterns.
var billingPhrases = []string{
	"payment required",
	"insufficient credits",
	"insufficient balance",
	"credit balance is too low",
	"credit balance too low",
}

// isBillingEvidence reports the C-5 user-side billing verdict on a provider
// response: an explicit 402 status, the structured insufficient_quota error
// code, or a C-5 phrase in the body. Never on a >=500 status. The routing
// classifier (pkg/providers) reaches the same verdict from the same inputs —
// the two classifiers must AGREE on every dataset D2 row (SC-3).
func isBillingEvidence(body string, status int) bool {
	if status >= 500 {
		return false
	}
	if status == 402 {
		return true
	}
	if common.StructuredErrorCode(body) == "insufficient_quota" {
		return true
	}
	for _, phrase := range billingPhrases {
		if strings.Contains(strings.ToLower(body), phrase) {
			return true
		}
	}
	return false
}

// modelRetiredPhrases is the C-24 model-retirement vocabulary — exactly the
// three phrases a provider emits when a model has been withdrawn. The
// detector is 404-gated (see isModelRetiredBody): a phrase without the 404
// must NOT read as retirement (a 410 or a prose-only mention stays
// CodeUnknown, byte-identical to today's copy).
var modelRetiredPhrases = []string{
	"has been decommissioned",
	"no longer supported",
	"deprecated and removed",
}

// isModelRetiredBody reports whether a 404 response body announces model
// retirement: the detector is (status == 404) AND (a retirement phrase in
// the body). Near-misses — a 410, or a body with the phrase but a different
// status — are NOT retirement: they stay CodeUnknown with byte-identical
// copy (C-24's negative rows; the media strip-retry gate is not re-pointed).
func isModelRetiredBody(body string, status int) bool {
	if status != 404 {
		return false
	}
	lower := strings.ToLower(body)
	for _, phrase := range modelRetiredPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// providerMessageFor assembles the §6 sentence for code with the provider's
// display name and failing model substituted into their slots. Every slot
// must have a fact; otherwise keep the catalogue copy, never a literal slot.
func providerMessageFor(code LLMErrorCode, providerID, modelID string) string {
	if providerID == "" {
		return ""
	}
	tmpl, ok := generated.LLMErrorProviderMessages[string(code)]
	if !ok || (strings.Contains(tmpl, "{model}") && modelID == "") {
		return ""
	}
	return strings.NewReplacer(
		"{provider}", scrubSlotLabel(providers.DisplayName(providerID)),
		"{model}", scrubSlotLabel(modelID),
	).Replace(tmpl)
}

// quotedProviderMessageKey is the catalogue variant that quotes the
// provider's own words (notifications spec §13.2, DS-FACT).
const quotedProviderMessageKey = "provider_message_quoted"

// quotedProviderMessageFor fills code's quoted variant with the provider's
// display name, the failing model and the provider's words (already
// extracted and masked). It is "" when the code has no quoted variant or a
// slot's fact is missing; words carrying a brace are never quoted, so the
// sentence can always be proved a catalogue rendering.
func quotedProviderMessageFor(code LLMErrorCode, providerID, modelID, says string) string {
	if providerID == "" || says == "" || strings.ContainsAny(says, "{}") {
		return ""
	}
	tmpl := generated.LLMErrorMessageVariants[string(code)][quotedProviderMessageKey]
	if tmpl == "" || (strings.Contains(tmpl, "{model}") && modelID == "") {
		return ""
	}
	return strings.NewReplacer(
		"{provider}", scrubSlotLabel(providers.DisplayName(providerID)),
		"{model}", scrubSlotLabel(modelID),
		"{provider_says}", says,
	).Replace(tmpl)
}

// unquotedProviderMessageKey is the catalogue variant for a known provider
// and model with no provider words (notifications spec §13.2: the quoted
// line without its "{provider} said" sentence).
const unquotedProviderMessageKey = "provider_message"

// unquotedProviderMessageFor fills code's no-quote variant with the
// provider's display name and the failing model; "" when the code has no
// such variant or a slot's fact is missing.
func unquotedProviderMessageFor(code LLMErrorCode, providerID, modelID string) string {
	if providerID == "" {
		return ""
	}
	tmpl := generated.LLMErrorMessageVariants[string(code)][unquotedProviderMessageKey]
	if tmpl == "" || (strings.Contains(tmpl, "{model}") && modelID == "") {
		return ""
	}
	return strings.NewReplacer(
		"{provider}", scrubSlotLabel(providers.DisplayName(providerID)),
		"{model}", scrubSlotLabel(modelID),
	).Replace(tmpl)
}

// applyQuotedProviderMessage replaces llm's line with its code's quoted
// form when the failing attempt's provider, model and words are known, or
// with its no-quote variant when only the provider and model are.
func applyQuotedProviderMessage(llm *LLMError) {
	sentence := quotedProviderMessageFor(llm.Code, llm.Provider, llm.Model, llm.ProviderSays)
	if sentence == "" {
		sentence = unquotedProviderMessageFor(llm.Code, llm.Provider, llm.Model)
	}
	if sentence != "" {
		llm.Message = sentence
		llm.ProviderMessage = true
	}
}

// WireLLMError is the ONE assembly point from an ErrorPayload to the
// contract's LLMError (MAJ-001): sentence, facts, and provider_message flag
// are assembled HERE, in the agent, and the gateway hub forwards them
// untouched. Order of assembly:
//
//  1. Fresh classification: TranslateLLMError(pe, p.Message) — when the
//     boundary error carries provider identity and the classified code has
//     a §6 template, the Message is the assembled sentence.
//  2. Curated override: when the payload carries a Code, the agent's own
//     verdict wins wholesale — code, message (already assembled by the
//     emit site), retryability, and the D1 detail. The hub never re-runs
//     classification over the agent's answer.
//  3. Facts: the failing attempt's provider/model identity and captured
//     request_id, as an anonymous literal matching the generated shape
//     (field-for-field — the compiler verifies type identity). Absent
//     identity → facts absent. NO retry keys under facts (OBS-103).
//  4. message_assembled (formerly provider_message): set when the final code has a §6 provider-message
//     template AND identity is present — the marker that the message on
//     the wire is the assembled sentence (MAJ-103/C-14 write-side) — OR
//     when the code's catalogue sentence carries message slots and
//     assembledCatalogueSentence proved the message is that sentence with
//     every slot filled (or replaced it with the generic sentence): #1857
//     design note D-A option 1, server layer.
func WireLLMError(p ErrorPayload) generated.LLMError {
	translated := TranslateLLMError(p.ProviderError, p.Message)
	code := translated.Code
	message := translated.Message
	retryable := translated.Retryable
	detail := translated.Detail
	if p.Code != "" {
		code = LLMErrorCode(p.Code)
		message = p.Message
		retryable = retryableFor(code, p.ProviderError)
		if p.Retryable != nil {
			// The agent decided it with the whole error chain in hand.
			retryable = *p.Retryable
		}
		detail = BuildDetail(p.ProviderError, message)
		if p.Detail != "" {
			// The agent's own detail already holds the status and body, and
			// after a chain of models also the earlier failures.
			detail = boundWireDetail(BuildDetail(nil, p.Detail))
		}
	}

	providerID, modelID, requestID := "", "", ""
	if pe := p.ProviderError; pe != nil {
		providerID = pe.Provider
		modelID = pe.Model
		requestID = pe.RequestID
	}
	message, assembled := assembledCatalogueSentence(code, message)
	out := generated.LLMError{
		Code:      string(code),
		Message:   message,
		Retryable: retryable,
		Detail:    &detail,
	}
	// Notifications spec §11.4 item 4: message_assembled replaces
	// provider_message (no alias); the server's assembly alone sets it.
	if assembled || providerMessageFor(code, providerID, modelID) != "" {
		flag := true
		out.MessageAssembled = &flag
	}
	// §7.4 facts of the failing attempt: the fresh classification's host,
	// status and provider words (host without port or credentials).
	host, status, says := "", 0, ""
	if p.ProviderError != nil {
		host, status, says = translated.Host, translated.HTTPStatus, translated.ProviderSays
	}
	if p.ProviderSays != "" {
		// The agent's own extraction (§13.3), also saved on the entry, so a
		// reload shows the same bytes; for a stream error event it is the
		// only source, as there is no HTTP answer to re-read.
		says = p.ProviderSays
	}
	if says != "" {
		out.ProviderSays = &says
	}
	if p.ProviderError != nil && translated.FailureClass != "" {
		class := translated.FailureClass
		out.FailureClass = &class
	}
	if providerID != "" || modelID != "" || requestID != "" || host != "" || status > 0 {
		out.Facts = &struct {
			Host       *string `json:"host,omitempty"`
			HttpStatus *int    `json:"http_status,omitempty"`
			Model      *string `json:"model,omitempty"`
			Provider   *string `json:"provider,omitempty"`
			RequestId  *string `json:"request_id,omitempty"`
		}{
			Host:      stringPtr(host),
			Model:     stringPtr(modelID),
			Provider:  stringPtr(providerID),
			RequestId: stringPtr(requestID),
		}
		if status > 0 {
			out.Facts.HttpStatus = &status
		}
	}
	return out
}

// stringPtr returns nil for an empty string (omitted from facts), the
// address of a copy otherwise.
func stringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// keyShapedToken matches API-key-shaped fragments in diagnostic text
// (C-19, TestKeyFragment_NeverInMessage_C19): "sk-" followed by a key body.
// Broader than any one vendor's format on purpose — a provider body may
// echo the key in a partial or masked form ("sk-proj-****abcd"), and the
// requirement is that NO "sk-" fragment survives into the user-visible
// detail, whatever the masking.
var keyShapedToken = regexp.MustCompile(`sk-[A-Za-z0-9][A-Za-z0-9_-]{4,}`)

// scrubSlotLabel scrubs a configured label (a provider display name or a
// model id) before it fills a {provider} or {model} slot: registered
// credentials and key-shaped fragments only. It does not apply the full
// §15.1 contract, whose M6 rule (long opaque runs) would redact an ordinary
// long model id such as a dated model name.
func scrubSlotLabel(s string) string {
	return keyShapedToken.ReplaceAllString(logger.ScrubSensitiveValues(s), logger.MaskReplacement)
}

// scrubDetailText masks provider text (an error body, a stream error message
// or a diagnostic detail) with the notifications spec §15.1 contract, rules
// M1–M6 (logger.MaskSecretText): registered values, a registered value split
// by whitespace, authentication carriers, key and JWT shapes, prefix-anchored
// partial echoes and long opaque runs. The log replacer runs first so its
// "[FILTERED]" marker is shown as "[redacted]". The detail crosses the
// WebSocket on every error frame. A text that cannot be masked is dropped
// (""), with one ERROR that never carries the text (logger.MaskIngressText).
func scrubDetailText(s string) string {
	return logger.MaskIngressText("error detail", logger.ScrubSensitiveValues(s))
}

// wireDetailMaxBytes keeps a controller-authored detail inside the
// contract's LLMError.detail maxLength (2048) with room for the marker.
const wireDetailMaxBytes = 2000

// boundWireDetail cuts detail to wireDetailMaxBytes on a UTF-8 boundary and
// marks the cut, so a long store/path error can never make the frame
// violate its contract.
func boundWireDetail(detail string) string {
	if len(detail) <= wireDetailMaxBytes {
		return detail
	}
	cut := wireDetailMaxBytes
	for cut > 0 && !utf8.RuneStart(detail[cut]) {
		cut--
	}
	return detail[:cut] + " … [truncated]"
}
