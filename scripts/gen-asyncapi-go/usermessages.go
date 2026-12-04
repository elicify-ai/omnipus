// usermessages.go — LLMError user-facing copy catalogue emitter.
//
// The AsyncAPI contract carries the user-facing message AND the fault
// attribution for every LLMError code, as two specification extensions on
// components.schemas.LLMError:
//
//	x-user-message-attributions: [model, provider, product, config, ambiguous, unknown]
//	x-user-messages:
//	  rate_limited:
//	    message: "…"
//	    attribution: provider
//
// This file turns that block into a Go catalogue
// (pkg/api/generated/llm_error_messages.gen.go) so pkg/agent/translate_error.go
// no longer hand-maintains the copy. The TypeScript half is emitted from the
// same block by scripts/_gen-asyncapi-types.mjs — the two catalogues cannot
// drift because neither is written by hand.
//
// Every validation below is FATAL. A missing message, a stray catalogue entry
// for a code that is not in the enum, an empty message, an attribution that
// is not in the declared vocabulary, or a provider_message template that uses
// a slot outside the closed vocabulary aborts codegen with a precise error
// rather than emitting a catalogue with a hole in it. That is what makes
// "every code has a message and an attribution" true by construction.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"regexp"
	"sort"
	"strings"
)

// userMessageEntry is one row of the LLMError copy catalogue: a wire code, the
// user-facing sentence shown for it, the tag naming who owns the fault, and
// (optionally) the templated provider variant assembled when the failing
// attempt's facts are present.
type userMessageEntry struct {
	code            string
	message         string
	attribution     string
	providerMessage string
	// variants maps a variant key to its sentence (#1857): a code whose
	// instance classes need different sentences carries them here. Sorted by
	// key at emit time so the artifact is deterministic.
	variants map[string]string
	// neutral is the optional neutral-voice twin of message (#1857 D-B B1);
	// "" when the chat sentence has no first person and serves both voices.
	neutral string
	// neutralVariants is the optional neutral twin of each variant, with
	// exactly the variants' keys when present (#1857 D-B B1).
	neutralVariants map[string]string
	// providerMessageQuoted is the optional form used when the provider's own
	// message (provider_says) was received (notifications spec §13.2): it
	// carries the {provider_says} slot. "" when the code has no quoted form.
	providerMessageQuoted string
}

// userMessageCatalogue is the validated catalogue extracted from the contract.
// Codes and Entries are in contract (enum) order so the generated artifacts are
// deterministic and diff cleanly against the YAML.
type userMessageCatalogue struct {
	attributions []string
	entries      []userMessageEntry
	// fixes maps a fix key to its Fix sentence (notifications spec §13.2,
	// the closed `{fix}` slot), from the optional x-user-message-fixes block.
	fixes map[string]string
}

const (
	// userMessagesKey / attributionsKey are the specification-extension keys
	// carrying the catalogue on components.schemas.LLMError.
	userMessagesKey = "x-user-messages"
	attributionsKey = "x-user-message-attributions"

	// providerMessageKey is the optional per-entry key carrying the templated
	// provider variant of the sentence (provider-messages spec §6, OBS-002).
	providerMessageKey = "provider_message"

	// providerMessageQuotedKey is the optional per-entry key carrying the form
	// used when the provider's own message was received (notifications spec
	// §13.2): it must carry the {provider_says} slot.
	providerMessageQuotedKey = "provider_message_quoted"

	// fixesKey is the optional schema-level mapping of fix key → Fix sentence
	// that fills the closed `{fix}` slot (notifications spec §13.2).
	fixesKey = "x-user-message-fixes"

	// variantsKey is the optional per-entry mapping of variant key → sentence
	// (#1857, notifications spec §13.8).
	variantsKey = "variants"

	// neutralKey / neutralVariantsKey carry the optional neutral-voice twins
	// of the chat sentence and of its variants (#1857 frontend round, design
	// note D-B B1, notifications spec §13.8.4 rule 4).
	neutralKey         = "neutral"
	neutralVariantsKey = "neutral_variants"
)

// firstPersonPattern matches the first-person tokens of a chat-voice
// sentence (design note D-B B1): "I" as a word (which also covers I' and I’
// contractions) and "me" / "my" in any case. A sentence carrying one needs a
// neutral twin; a neutral twin must carry none. Mirrored in
// scripts/_gen-asyncapi-types.mjs (FIRST_PERSON) — keep the two identical.
var firstPersonPattern = regexp.MustCompile(`\bI\b|(?i:\bme\b|\bmy\b)`)

// slotVocabulary is the ONE closed slot vocabulary for every catalogue
// sentence — `message`, `provider_message`, `provider_message_quoted`,
// `variants` and the neutral twins (notifications spec §13.2 bullet 2): the
// omnipus-voice skill's "Naming things" list, plus {host} and {fix} (both new
// with the N2 final lines, VS-3), plus {cli} (#1857, the CLI worker's name).
// A template naming any other slot fails generation. Mirrored in
// scripts/_gen-asyncapi-types.mjs (SLOT_VOCABULARY) — keep the two identical.
var slotVocabulary = map[string]bool{
	"{provider}":          true,
	"{model}":             true,
	"{provider_says}":     true,
	"{reason}":            true,
	"{status}":            true,
	"{n}":                 true,
	"{seconds}":           true,
	"{minutes}":           true,
	"{tool}":              true,
	"{agent}":             true,
	"{path}":              true,
	"{model_requested}":   true,
	"{model_used}":        true,
	"{limit_name}":        true,
	"{value}":             true,
	"{task}":              true,
	"{attempt}":           true,
	"{max}":               true,
	"{countdown}":         true,
	"{answered_model}":    true,
	"{unavailable_model}": true,
	"{host}":              true,
	"{fix}":               true,
	"{cli}":               true,
}

// messageSlots and providerMessageSlots name the one vocabulary at their
// historical call sites; both are slotVocabulary (§13.2: one closed list).
var (
	messageSlots         = slotVocabulary
	providerMessageSlots = slotVocabulary
)

// closedFixSentences is the closed list of values the `{fix}` slot may take
// (notifications spec §13.2, "{fix} values (closed list)"). An
// x-user-message-fixes value outside this list fails generation. Mirrored in
// scripts/_gen-asyncapi-types.mjs (CLOSED_FIX_SENTENCES).
var closedFixSentences = map[string]bool{
	"check your network or the provider's address in Settings → Providers.": true,
	"check your proxy or certificate settings.":                             true,
	"check your network or proxy.":                                          true,
	"retry in a moment; if it repeats, switch model.":                       true,
	"retry; if it happens again, switch model.":                             true,
}

// extractFixes reads the optional schema-level fix mapping. Every key must be
// non-empty and every value one of closedFixSentences. Absent → empty map.
func extractFixes(raw any) (map[string]string, error) {
	if raw == nil {
		return map[string]string{}, nil
	}
	rawMap, ok := raw.(map[string]any)
	if !ok || len(rawMap) == 0 {
		return nil, fmt.Errorf("must be a non-empty mapping of fix key → Fix sentence, got %T", raw)
	}
	out := make(map[string]string, len(rawMap))
	for key, rawSentence := range rawMap {
		sentence, _ := rawSentence.(string)
		if strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("fix keys must be non-empty")
		}
		if !closedFixSentences[sentence] {
			return nil, fmt.Errorf("fix %q value %q is not in the closed {fix} list (notifications spec §13.2)", key, sentence)
		}
		out[key] = sentence
	}
	return out, nil
}

// extractUserMessageCatalogue reads the copy catalogue off
// components.schemas.<schemaName> in the parsed AsyncAPI document and validates
// it against that schema's own `code` enum.
//
// Validation (all fatal):
//   - the schema, its code enum, and both extension keys must be present;
//   - the attribution vocabulary must be non-empty with no duplicates;
//   - every enum value must have exactly one catalogue entry (no gaps);
//   - every catalogue entry must name an enum value (no orphans);
//   - every message must be non-empty after trimming;
//   - every attribution must be drawn from the declared vocabulary.
func extractUserMessageCatalogue(doc map[string]any, schemaName string) (*userMessageCatalogue, error) {
	components, ok := doc["components"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing components section")
	}
	rawSchemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing components.schemas section")
	}
	rawSchema, ok := rawSchemas[schemaName].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing components.schemas.%s", schemaName)
	}

	codes, err := codeEnumOf(rawSchema, schemaName)
	if err != nil {
		return nil, err
	}

	attributions, err := stringSlice(rawSchema[attributionsKey])
	if err != nil {
		return nil, fmt.Errorf("%s.%s: %w", schemaName, attributionsKey, err)
	}
	if len(attributions) == 0 {
		return nil, fmt.Errorf("%s.%s: must declare at least one attribution", schemaName, attributionsKey)
	}
	allowed := make(map[string]bool, len(attributions))
	for _, a := range attributions {
		if allowed[a] {
			return nil, fmt.Errorf("%s.%s: duplicate attribution %q", schemaName, attributionsKey, a)
		}
		allowed[a] = true
	}

	rawMessages, ok := rawSchema[userMessagesKey].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: missing or malformed %s (want a mapping of code → {message, attribution})",
			schemaName, userMessagesKey)
	}

	entries := make([]userMessageEntry, 0, len(codes))
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		rawEntry, ok := rawMessages[code].(map[string]any)
		if !ok {
			return nil, fmt.Errorf(
				"%s.%s: no entry for code %q — every value of the code enum needs a message and an attribution",
				schemaName, userMessagesKey, code)
		}
		message, _ := rawEntry["message"].(string)
		if strings.TrimSpace(message) == "" {
			return nil, fmt.Errorf("%s.%s.%s: message must be a non-empty string",
				schemaName, userMessagesKey, code)
		}
		attribution, _ := rawEntry["attribution"].(string)
		if !allowed[attribution] {
			return nil, fmt.Errorf(
				"%s.%s.%s: attribution %q is not in %s (%s)",
				schemaName, userMessagesKey, code, attribution, attributionsKey,
				strings.Join(attributions, ", "))
		}
		providerMessage, _ := rawEntry[providerMessageKey].(string)
		if rawEntry[providerMessageKey] != nil && strings.TrimSpace(providerMessage) == "" {
			return nil, fmt.Errorf("%s.%s.%s: provider_message must be a non-empty string when present",
				schemaName, userMessagesKey, code)
		}
		if err := validateTemplateSlots(providerMessage); err != nil {
			return nil, fmt.Errorf("%s.%s.%s: %w", schemaName, userMessagesKey, code, err)
		}
		providerMessageQuoted, quotedErr := extractProviderMessageQuoted(rawEntry[providerMessageQuotedKey])
		if quotedErr != nil {
			return nil, fmt.Errorf("%s.%s.%s: %w", schemaName, userMessagesKey, code, quotedErr)
		}
		if err := validateSlots("message", message, messageSlots); err != nil {
			return nil, fmt.Errorf("%s.%s.%s: %w", schemaName, userMessagesKey, code, err)
		}
		variants, err := extractVariants(rawEntry[variantsKey])
		if err != nil {
			return nil, fmt.Errorf("%s.%s.%s.%s: %w", schemaName, userMessagesKey, code, variantsKey, err)
		}
		neutral, neutralVariants, err := extractNeutralForms(rawEntry, message, variants)
		if err != nil {
			return nil, fmt.Errorf("%s.%s.%s: %w", schemaName, userMessagesKey, code, err)
		}
		entries = append(entries, userMessageEntry{
			code: code, message: message, attribution: attribution,
			providerMessage: providerMessage, variants: variants,
			neutral: neutral, neutralVariants: neutralVariants,
			providerMessageQuoted: providerMessageQuoted,
		})
		seen[code] = true
	}

	// Orphan check — a catalogue entry for a code that is not in the enum is
	// dead copy that no runtime path can ever reach.
	orphans := make([]string, 0)
	for code := range rawMessages {
		if !seen[code] {
			orphans = append(orphans, code)
		}
	}
	if len(orphans) > 0 {
		sort.Strings(orphans)
		return nil, fmt.Errorf("%s.%s: entries for codes not in the enum: %s",
			schemaName, userMessagesKey, strings.Join(orphans, ", "))
	}

	fixes, fixesErr := extractFixes(rawSchema[fixesKey])
	if fixesErr != nil {
		return nil, fmt.Errorf("%s.%s: %w", schemaName, fixesKey, fixesErr)
	}

	return &userMessageCatalogue{attributions: attributions, entries: entries, fixes: fixes}, nil
}

// extractProviderMessageQuoted reads an entry's optional quoted form: a
// non-empty sentence in the slot vocabulary that carries {provider_says}
// (a quoted form without the quote is the provider_message form).
func extractProviderMessageQuoted(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	s, _ := raw.(string)
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%s must be a non-empty string when present", providerMessageQuotedKey)
	}
	if err := validateSlots(providerMessageQuotedKey, s, slotVocabulary); err != nil {
		return "", err
	}
	if !strings.Contains(s, "{provider_says}") {
		return "", fmt.Errorf("%s must carry the {provider_says} slot", providerMessageQuotedKey)
	}
	return s, nil
}

// validateTemplateSlots enforces the closed slot vocabulary on a
// provider_message template: balanced braces and every {slot} drawn from
// providerMessageSlots. An empty template passes (the entry simply has no
// templated variant).
func validateTemplateSlots(t string) error {
	if t == "" {
		return nil
	}
	if strings.Count(t, "{") != strings.Count(t, "}") {
		return fmt.Errorf("provider_message has unbalanced braces (%d open, %d close)",
			strings.Count(t, "{"), strings.Count(t, "}"))
	}
	for _, slot := range templateSlots(t) {
		if !providerMessageSlots[slot] {
			return fmt.Errorf(
				"provider_message uses slot %q — not in the closed slot vocabulary (%s)",
				slot, slotVocabularyList())
		}
	}
	return nil
}

// validateSlots enforces balanced braces and the given closed vocabulary on
// one catalogue sentence; field names the sentence in the error.
func validateSlots(field, t string, vocabulary map[string]bool) error {
	if strings.Count(t, "{") != strings.Count(t, "}") {
		return fmt.Errorf("%s has unbalanced braces (%d open, %d close)",
			field, strings.Count(t, "{"), strings.Count(t, "}"))
	}
	for _, slot := range templateSlots(t) {
		if !vocabulary[slot] {
			keys := make([]string, 0, len(vocabulary))
			for k := range vocabulary {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return fmt.Errorf("%s uses slot %q — not in the closed slot vocabulary (%s)",
				field, slot, strings.Join(keys, " "))
		}
	}
	return nil
}

// extractVariants reads an entry's optional variants mapping: every key and
// sentence must be a non-empty string, and every sentence obeys the message
// slot vocabulary. Absent → an empty map (the code has no variants).
func extractVariants(raw any) (map[string]string, error) {
	if raw == nil {
		return map[string]string{}, nil
	}
	rawMap, ok := raw.(map[string]any)
	if !ok || len(rawMap) == 0 {
		return nil, fmt.Errorf("must be a non-empty mapping of variant key → sentence, got %T", raw)
	}
	out := make(map[string]string, len(rawMap))
	for key, rawSentence := range rawMap {
		sentence, _ := rawSentence.(string)
		if strings.TrimSpace(key) == "" || strings.TrimSpace(sentence) == "" {
			return nil, fmt.Errorf("variant %q must be a non-empty string", key)
		}
		if err := validateSlots("variant "+key, sentence, messageSlots); err != nil {
			return nil, err
		}
		out[key] = sentence
	}
	return out, nil
}

// extractNeutralForms reads and validates an entry's optional neutral twins
// (#1857 D-B B1). All fatal:
//   - a first-person chat message without a `neutral` twin;
//   - a first-person chat variant without its `neutral_variants` twin;
//   - `neutral_variants` whose keys differ from the `variants` keys;
//   - a twin that is empty, itself first person, or uses a slot outside the
//     message vocabulary.
//
// Absent twins of a chat form with no first person are fine: one sentence
// serves both voices.
func extractNeutralForms(rawEntry map[string]any, message string, variants map[string]string) (string, map[string]string, error) {
	neutral := ""
	if raw, present := rawEntry[neutralKey]; present && raw != nil {
		s, _ := raw.(string)
		if err := validateNeutralSentence(neutralKey, s); err != nil {
			return "", nil, err
		}
		neutral = s
	}
	if neutral == "" && firstPersonPattern.MatchString(message) {
		return "", nil, fmt.Errorf("message is first person but has no %q twin", neutralKey)
	}

	neutralVariants := map[string]string{}
	if raw, present := rawEntry[neutralVariantsKey]; present && raw != nil {
		rawMap, ok := raw.(map[string]any)
		if !ok {
			return "", nil, fmt.Errorf("%s must be a mapping of variant key → sentence, got %T", neutralVariantsKey, raw)
		}
		if !sameKeys(rawMap, variants) || len(rawMap) == 0 {
			return "", nil, fmt.Errorf("%s keys %v must equal the %s keys %v",
				neutralVariantsKey, sortedKeys(rawMap), variantsKey, sortedKeys(variants))
		}
		for key, rawSentence := range rawMap {
			s, _ := rawSentence.(string)
			if err := validateNeutralSentence(neutralVariantsKey+" "+key, s); err != nil {
				return "", nil, err
			}
			neutralVariants[key] = s
		}
	}
	for key, sentence := range variants {
		if _, ok := neutralVariants[key]; !ok && firstPersonPattern.MatchString(sentence) {
			return "", nil, fmt.Errorf("variant %q is first person but has no %s twin (%s.%s)",
				key, neutralVariantsKey, neutralVariantsKey, key)
		}
	}
	return neutral, neutralVariants, nil
}

// validateNeutralSentence checks one neutral twin: non-empty, no first-person
// token, message slot vocabulary only.
func validateNeutralSentence(field, s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s must be a non-empty string when present", field)
	}
	if firstPersonPattern.MatchString(s) {
		return fmt.Errorf("%s is itself first person: a neutral twin must not use I, me or my", field)
	}
	return validateSlots(field, s, messageSlots)
}

// sameKeys reports whether a and b have exactly the same key set.
func sameKeys(a map[string]any, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

// sortedKeys returns m's keys in order, for error messages.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// templateSlots returns every {slot} token in a template, in order.
func templateSlots(t string) []string {
	var slots []string
	for i := 0; i < len(t); {
		start := strings.IndexByte(t[i:], '{')
		if start < 0 {
			break
		}
		rel := strings.IndexByte(t[i+start:], '}')
		if rel < 0 {
			break
		}
		slots = append(slots, t[i+start:i+start+rel+1])
		i += start + rel + 1
	}
	return slots
}

// slotVocabularyList renders the closed vocabulary for messages, sorted.
func slotVocabularyList() string {
	keys := make([]string, 0, len(slotVocabulary))
	for k := range slotVocabulary {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, " ")
}

// codeEnumOf returns the `properties.code.enum` values of a raw schema map.
func codeEnumOf(rawSchema map[string]any, schemaName string) ([]string, error) {
	properties, ok := rawSchema["properties"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: missing properties", schemaName)
	}
	codeProp, ok := properties["code"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: missing properties.code", schemaName)
	}
	codes, err := stringSlice(codeProp["enum"])
	if err != nil {
		return nil, fmt.Errorf("%s.properties.code.enum: %w", schemaName, err)
	}
	if len(codes) == 0 {
		return nil, fmt.Errorf("%s.properties.code.enum: must be a non-empty list", schemaName)
	}
	return codes, nil
}

// stringSlice coerces a parsed YAML sequence into []string, rejecting any
// non-string element rather than silently dropping it.
func stringSlice(raw any) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("expected a list, got %T", raw)
	}
	out := make([]string, 0, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("element %d: expected a string, got %T", i, item)
		}
		out = append(out, s)
	}
	return out, nil
}

// generateUserMessages renders the Go catalogue source for cat.
func generateUserMessages(cat *userMessageCatalogue) ([]byte, error) {
	var buf bytes.Buffer

	buf.WriteString("//go:build go1.22\n\n")
	buf.WriteString("// Code generated by scripts/gen-asyncapi-go. DO NOT EDIT.\n")
	buf.WriteString("// Source: contracts/asyncapi.yaml (components.schemas.LLMError)\n")
	buf.WriteString("//\n")
	buf.WriteString("// The user-facing copy and the fault attribution for every LLMError code are\n")
	buf.WriteString("// contract data, not code. Edit the x-user-messages block in\n")
	buf.WriteString("// contracts/components/schemas/LLMError.yaml (and its three sibling copies)\n")
	buf.WriteString("// and re-run `make gen-contracts`. The TypeScript half of this catalogue,\n")
	buf.WriteString("// src/lib/api/generated/llm-error-messages.ts, is emitted from the same block.\n")
	buf.WriteString("//\n")
	buf.WriteString("// Regenerate with:\n")
	buf.WriteString("//   cd scripts/gen-asyncapi-go &&\n")
	buf.WriteString("//   go run . ../../contracts/asyncapi.yaml \\\n")
	buf.WriteString("//     ../../pkg/api/generated/asyncapi_types.gen.go \\\n")
	buf.WriteString("//     ../../pkg/api/generated/llm_error_messages.gen.go\n")
	buf.WriteString("\n")
	buf.WriteString("package generated\n\n")

	buf.WriteString("// LLMErrorAttribution names who owns the fault behind an LLMError code, so a\n")
	buf.WriteString("// reader (and a test) can tell an upstream failure from one Omnipus caused.\n")
	buf.WriteString("type LLMErrorAttribution string\n\n")

	buf.WriteString("// Defines values for LLMErrorAttribution.\n")
	buf.WriteString("const (\n")
	for _, a := range cat.attributions {
		fmt.Fprintf(&buf, "\tLLMErrorAttribution%s LLMErrorAttribution = %q\n", toPascalCase(a), a)
	}
	buf.WriteString(")\n\n")

	buf.WriteString("// LLMErrorAttributionValues is the closed attribution vocabulary, in contract order.\n")
	buf.WriteString("var LLMErrorAttributionValues = []LLMErrorAttribution{\n")
	for _, a := range cat.attributions {
		fmt.Fprintf(&buf, "\tLLMErrorAttribution%s,\n", toPascalCase(a))
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorCodes lists every LLMError code, in contract (enum) order.\n")
	buf.WriteString("var LLMErrorCodes = []string{\n")
	for _, e := range cat.entries {
		fmt.Fprintf(&buf, "\t%q,\n", e.code)
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorUserMessages maps every LLMError code to the sentence a user sees.\n")
	buf.WriteString("// Exhaustive by construction: codegen aborts if any code lacks an entry.\n")
	buf.WriteString("var LLMErrorUserMessages = map[string]string{\n")
	for _, e := range cat.entries {
		fmt.Fprintf(&buf, "\t%q: %q,\n", e.code, e.message)
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorUserAttributions maps every LLMError code to its fault attribution.\n")
	buf.WriteString("// Exhaustive by construction, same as LLMErrorUserMessages.\n")
	buf.WriteString("var LLMErrorUserAttributions = map[string]LLMErrorAttribution{\n")
	for _, e := range cat.entries {
		fmt.Fprintf(&buf, "\t%q: LLMErrorAttribution%s,\n", e.code, toPascalCase(e.attribution))
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorProviderMessages maps the codes that carry a templated variant to\n")
	buf.WriteString("// that variant (provider-messages spec §6, OBS-002). A code absent from this\n")
	buf.WriteString("// map has no template — the catalogue message is the only copy. Slots come\n")
	buf.WriteString("// from the closed vocabulary enforced above; the TypeScript half is\n")
	buf.WriteString("// llmErrorProviderMessages in src/lib/api/generated/llm-error-messages.ts.\n")
	buf.WriteString("var LLMErrorProviderMessages = map[string]string{\n")
	for _, e := range cat.entries {
		if e.providerMessage != "" {
			fmt.Fprintf(&buf, "\t%q: %q,\n", e.code, e.providerMessage)
		}
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorProviderMessagesQuoted maps the codes that carry a quoted form to\n")
	buf.WriteString("// it: the sentence used when the provider's own message (provider_says) was\n")
	buf.WriteString("// received (notifications spec §13.2). It always carries {provider_says}.\n")
	buf.WriteString("var LLMErrorProviderMessagesQuoted = map[string]string{\n")
	for _, e := range cat.entries {
		if e.providerMessageQuoted != "" {
			fmt.Fprintf(&buf, "\t%q: %q,\n", e.code, e.providerMessageQuoted)
		}
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorFixes maps a fix key to the Fix sentence that fills the closed\n")
	buf.WriteString("// {fix} slot (notifications spec §13.2). Codegen rejects any value outside\n")
	buf.WriteString("// the spec's closed list.\n")
	buf.WriteString("var LLMErrorFixes = map[string]string{\n")
	for _, k := range sortedKeys(cat.fixes) {
		fmt.Fprintf(&buf, "\t%q: %q,\n", k, cat.fixes[k])
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorMessageVariants maps the codes that carry catalogue variants to\n")
	buf.WriteString("// their variant key → sentence map (#1857, notifications spec §13.8). A code\n")
	buf.WriteString("// absent from this map has only its catalogue message. Sentences may carry\n")
	buf.WriteString("// slots from the one closed vocabulary (§13.2); the TypeScript\n")
	buf.WriteString("// half is llmErrorMessageVariants in src/lib/api/generated/llm-error-messages.ts.\n")
	buf.WriteString("var LLMErrorMessageVariants = map[string]map[string]string{\n")
	for _, e := range cat.entries {
		if len(e.variants) == 0 {
			continue
		}
		keys := make([]string, 0, len(e.variants))
		for k := range e.variants {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&buf, "\t%q: {\n", e.code)
		for _, k := range keys {
			fmt.Fprintf(&buf, "\t\t%q: %q,\n", k, e.variants[k])
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorNeutralMessages maps the codes whose chat sentence has a neutral-voice\n")
	buf.WriteString("// twin to that twin (#1857, design note D-B B1, notifications spec §13.8.4\n")
	buf.WriteString("// rule 4): the form used outside a chat (task centre, parent tool result,\n")
	buf.WriteString("// completion message, Settings test). A code absent from this map has a chat\n")
	buf.WriteString("// sentence with no first person, which serves both voices. Go-only: no SPA\n")
	buf.WriteString("// surface renders the neutral form.\n")
	buf.WriteString("var LLMErrorNeutralMessages = map[string]string{\n")
	for _, e := range cat.entries {
		if e.neutral != "" {
			fmt.Fprintf(&buf, "\t%q: %q,\n", e.code, e.neutral)
		}
	}
	buf.WriteString("}\n\n")

	buf.WriteString("// LLMErrorNeutralVariants maps the codes whose variants carry neutral-voice\n")
	buf.WriteString("// twins to their variant key → neutral sentence map, with exactly the keys of\n")
	buf.WriteString("// LLMErrorMessageVariants for that code (#1857, design note D-B B1).\n")
	buf.WriteString("var LLMErrorNeutralVariants = map[string]map[string]string{\n")
	for _, e := range cat.entries {
		if len(e.neutralVariants) == 0 {
			continue
		}
		fmt.Fprintf(&buf, "\t%q: {\n", e.code)
		for _, k := range sortedKeys(e.neutralVariants) {
			fmt.Fprintf(&buf, "\t\t%q: %q,\n", k, e.neutralVariants[k])
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("gofmt the generated catalogue: %w", err)
	}
	return formatted, nil
}
