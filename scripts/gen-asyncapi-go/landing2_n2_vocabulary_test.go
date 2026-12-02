// landing2_n2_vocabulary_test.go — T-14's generator half (spec
// a194b2d98 §13.2 bullet 2, round-2 R2-MIN-001): the slot vocabulary gains
// `{host}` and `{fix}` (VS-3), and `{fix}` is a CLOSED slot whose only legal
// values are the Fix sentences of §13.2. A template naming a slot outside the
// vocabulary fails generation — the negative direction already works and is
// re-asserted here as the control; the RED is the positive: the §13.2 N2
// sentences use {host}/{fix}/{seconds}/{reason}/{provider_says}, and TODAY's
// messageSlots vocabulary rejects them, so codegen aborts on the landing-2
// catalogue.
//
// The {fix}-value closed-list check lands together with the landing-2
// vocabulary (the validator that knows {fix} must also enforce its values);
// CHECK's mutation covers it.
package main

import (
	"testing"
)

func TestLanding2N2Vocabulary(t *testing.T) {
	t.Run("n2_templates_with_host_fix_reason_slots_must_generate", func(t *testing.T) {
		// §13.2 N2 rows, verbatim templates: network final and API final use
		// {host} and {fix}; the retry clause slots stay browser-filled. Each
		// first-person chat form carries its §13.2 outside-chat twin as the
		// `neutral` form — the "Outside chat (centre / pop-up title)" column
		// IS the neutral twin (brief 12 W14: without it, #1857's
		// first_person_chat_form_without_neutral_fails and this row cannot
		// both hold).
		doc := neutralFixtureDoc(map[string]map[string]any{
			"network_row": neutralEntry(
				"I couldn't reach {provider} ({host}): {reason}. Fix: {fix}",
				map[string]any{"neutral": "{provider} can't be reached: {reason}"}),
			"api_row": neutralEntry(
				"{provider} ({host}) answered with an error: \"{provider_says}\". Fix: {fix}",
				map[string]any{"neutral": "{provider} returned an error"}),
			"stalled_row": neutralEntry(
				"{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: {fix}",
				map[string]any{"neutral": "{provider} can't be reached: it did not answer in time"}),
		})
		if _, err := extractUserMessageCatalogue(doc, "LLMError"); err != nil {
			t.Fatalf("§13.2: the N2 templates with {host}/{fix}/{reason}/{provider_says} and their outside-chat twins must generate once the landing-2 vocabulary lands — today they abort: %v", err)
		}
	})

	t.Run("unknown_slot_still_fails", func(t *testing.T) {
		// Control (R2-MIN-001 negative fixture): a slot outside ANY vocabulary
		// must fail generation, today and at landing 2.
		for _, bad := range []string{"{oops} stopped.", "{language_model} was unreachable."} {
			doc := neutralFixtureDoc(map[string]map[string]any{
				"alpha": neutralEntry("The row cannot be shown: "+bad, nil),
			})
			if _, err := extractUserMessageCatalogue(doc, "LLMError"); err == nil {
				t.Errorf("R2-MIN-001: a template naming the out-of-vocabulary slot %s must fail generation, got nil", bad)
			}
		}
	})

	t.Run("full_n2_slot_set_is_in_the_landing2_vocabulary", func(t *testing.T) {
		// §13.2's closed vocabulary for the landing-2 catalogue rows — every
		// slot the N2 sentences and the §13.7 fact table can fill must be
		// legal in a message template. Today none of the new ones are.
		doc := neutralFixtureDoc(map[string]map[string]any{
			"wide_row": neutralEntry(
				"{provider_says} came back for {tool} on {agent} at {path}: {model_requested} vs {model_used}, "+
					"{limit_name} {value} for {task}, {status} after {seconds} s, {reason}.", nil),
		})
		if _, err := extractUserMessageCatalogue(doc, "LLMError"); err != nil {
			t.Fatalf("§13.2: the full landing-2 slot set must be in the generator vocabulary — today it aborts: %v", err)
		}
	})
}
