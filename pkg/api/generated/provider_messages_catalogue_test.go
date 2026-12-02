// provider_messages_catalogue_test.go — the catalogue-shape contract for the
// generated provider-message catalogues, reconciled to the frozen
// notifications spec (brief 12 W16; supersedes the retired provider-messages
// spec's §6 "exactly 7" bijection):
//
//   - §13.2: every code's x-user-messages entry takes its WORDING §1 final
//     sentence, with the explicit variants `message` (no facts),
//     `provider_message` (provider/model known) and
//     `provider_message_quoted` (`provider_says` present); a quoted form
//     always carries {provider_says}.
//   - The codes that carry a provider-known variant are exactly the codes
//     whose WORDING §1 sentence names {provider} or {model}, minus the rows
//     §13.2 governs directly (network / provider_stalled / provider_error
//     live in LLMErrorMessageVariants; unknown is with the Chief Architect).
//     Derived from the §13.5 founder-review data (revised.json, section adr,
//     `final` text): 21 templated rows − {network, provider_stalled,
//     unknown} = the 18 below.
//   - §13.2 bullet 2: slots come from the one closed vocabulary — the voice
//     skill's list plus {host} and {fix} (VS-3) plus {cli} (#1857).
//   - §13.2: {fix} is a CLOSED slot — its only values are the five Fix
//     sentences of §13.2's bullet list.
//
// CHARACTERIZATION note: the slot lists and Fix sentences below are the
// spec's closed data, not the implementation's output.

package generated

import (
	"regexp"
	"testing"
)

// pmTemplatedCodes is the WORDING §1-derived provider-known set (see the
// header): every baseline `final` sentence naming {provider} or {model},
// minus the §13.2-governed rows.
var pmTemplatedCodes = []string{
	"bad_model", "content_policy", "context_too_long", "context_window_unknown",
	"media_unsupported", "model_retired", "model_route_unavailable", "needs_provider",
	"provider_auth_failed", "provider_rejected", "provider_request_rejected",
	"quota_billing", "rate_limited", "request_too_large", "schema",
	"tool_args", "tool_call_truncated", "turn_timed_out",
}

// pmClosedSlots is §13.2's closed slot vocabulary (bullet 2).
var pmClosedSlots = map[string]bool{
	"provider": true, "model": true, "provider_says": true, "reason": true, "status": true,
	"n": true, "seconds": true, "minutes": true, "tool": true, "agent": true, "path": true,
	"model_requested": true, "model_used": true, "limit_name": true, "value": true,
	"task": true, "attempt": true, "max": true, "countdown": true,
	"answered_model": true, "unavailable_model": true,
	"host": true, "fix": true, "cli": true,
}

// pmFixSentences is §13.2's closed {fix} value list, verbatim.
var pmFixSentences = map[string]bool{
	"check your network or the provider's address in Settings → Providers.": true,
	"check your proxy or certificate settings.":                             true,
	"check your network or proxy.":                                          true,
	"retry in a moment; if it repeats, switch model.":                       true,
	"retry; if it happens again, switch model.":                             true,
}

// pmSlotRe extracts {slot} tokens from a template string.
var pmSlotRe = regexp.MustCompile(`\{([a-z_]+)\}`)

// TestProviderMessageCatalogue_BijectionAndClosedSlots — the §13.2 catalogue
// shape (Go half; the TypeScript half is src/lib/llm-error.test.ts, Team B).
func TestProviderMessageCatalogue_BijectionAndClosedSlots(t *testing.T) {
	// (a) Bijection, both directions: the provider-known set is exactly the
	// WORDING §1-derived list.
	if len(LLMErrorProviderMessages) != len(pmTemplatedCodes) {
		t.Fatalf("LLMErrorProviderMessages has %d entries, want exactly %d (§13.2/WORDING §1 derivation)",
			len(LLMErrorProviderMessages), len(pmTemplatedCodes))
	}
	for _, code := range pmTemplatedCodes {
		if _, ok := LLMErrorProviderMessages[code]; !ok {
			t.Errorf("WORDING §1 code %q names a fact slot but has no provider-known variant (§13.2)", code)
		}
	}
	for code := range LLMErrorProviderMessages {
		found := false
		for _, want := range pmTemplatedCodes {
			if code == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("catalogue carries %q — not a WORDING §1 provider-known code (§13.2)", code)
		}
	}

	// (b) Closed-slot token check (§13.2 bullet 2) across every catalogue and
	// variant map.
	checkSlots := func(surface, code, tmpl string) {
		for _, slot := range pmSlotRe.FindAllStringSubmatch(tmpl, -1) {
			if !pmClosedSlots[slot[1]] {
				t.Errorf("%s %q uses slot {%s} — outside §13.2's closed vocabulary", surface, code, slot[1])
			}
		}
	}
	for code, tmpl := range LLMErrorProviderMessages {
		checkSlots("provider_message", code, tmpl)
	}
	for code, tmpl := range LLMErrorProviderMessagesQuoted {
		checkSlots("provider_message_quoted", code, tmpl)
		// §13.2: a quoted form is the provider_says form — it always carries
		// the slot.
		if !regexp.MustCompile(`\{provider_says\}`).MatchString(tmpl) {
			t.Errorf("provider_message_quoted for %q carries no {provider_says} — a quoted form without the provider's words is not the quoted form (§13.2)", code)
		}
	}
	for code, variants := range LLMErrorMessageVariants {
		for variant, tmpl := range variants {
			checkSlots("variant "+code+"/"+variant, code, tmpl)
		}
	}

	// (c) {fix} is a closed slot: every Fix sentence the catalogue ships is
	// one of §13.2's five, and every §13.2 Fix sentence is shipped.
	if len(LLMErrorFixes) == 0 {
		t.Fatal("§13.2: the closed {fix} list is empty — the final network/API/stalled sentences need their Fix values")
	}
	for key, fix := range LLMErrorFixes {
		if !pmFixSentences[fix] {
			t.Errorf("LLMErrorFixes[%q] = %q — not one of §13.2's closed Fix sentences", key, fix)
		}
	}
	if len(LLMErrorFixes) != len(pmFixSentences) {
		t.Errorf("LLMErrorFixes has %d entries, want exactly the %d Fix sentences of §13.2", len(LLMErrorFixes), len(pmFixSentences))
	}
}
