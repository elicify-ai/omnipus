// landing2_catalogue_n2_test.go — T-14, the landing-2 slice of the §13.2
// catalogue (spec a194b2d98 §13.1 rules table, §13.2 N2 lines, S-72, S-76;
// §7.4 "W12's provider/host form is the remaining work").
//
// Oracles are the spec's sentences, never the code's output:
//   - §13.1 hard rule 1 / R-WD-5: in a chat the agent speaks as "I";
//     "we"/"our"/"us" never act.
//   - §13.2 N2 (S-76, D64): never claim the internet is down; the observed
//     network cause is named as soon as observed — "I can't reach {provider}:
//     {reason}."
//
// RED today: the shipped catalogue rows for network and provider_error speak
// as "We" and claim the "internet connection", and no row carries the N2
// cause sentence. The {reason}/{fix} slot wordings and the generation
// negative fixtures live with the DS-FACT/T-45 green work and the generator
// package (scripts/gen-asyncapi-go) respectively.
package agent

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestCatalogueN2Landing2Forms(t *testing.T) {
	t.Run("no_in_chat_row_claims_the_internet_is_down", func(t *testing.T) {
		for code, text := range generated.LLMErrorUserMessages {
			require.NotContains(t, strings.ToLower(text), "internet",
				"S-76/§13.2 N2: code %s claims the internet is down — the line names the observed cause instead: %q", code, text)
		}
	})

	t.Run("no_in_chat_row_speaks_as_we", func(t *testing.T) {
		// §1107 approved-wording precedence: the founder-approved W21
		// tool_assembly_duplicate sentence (approved 2026-11-18,
		// docs/internal/specs/notifications-1857-pending-wording.md row 12)
		// contains "We" and "please" outside the exact D48 sentence. That
		// later approval governs that specific existing sentence: an
		// exact-sentence exception, like D48. The exemption is pinned to the
		// approved string, so a NEW "we" wording can never ride it.
		const w21ApprovedChat = "I couldn't get my tools ready because two of them have the same name, so this turn didn't run. " +
			"We don't know why this happened; if it keeps happening, please report it to the Omnipus.ai team."
		for code, text := range generated.LLMErrorUserMessages {
			if code == "tool_assembly_duplicate" {
				require.Equal(t, w21ApprovedChat, text,
					"§1107: the W21 exemption covers exactly this founder-approved sentence — a reworded row must not ride it")
				continue
			}
			require.NotRegexp(t, `(?i)\b(we|our|us)\b`, text,
				"§13.1 hard rule 1 / R-WD-5: code %s speaks as \"we\" in a chat — the agent speaks as \"I\": %q", code, text)
		}
	})

	t.Run("network_observed_cause_names_the_provider_and_the_reason", func(t *testing.T) {
		// §13.2 N2 row "network, retrying, cause observed": the sentence is the
		// RETRY frame's server text ("+ retry clause" row), served while the
		// turn is still retrying — TranslateLLMError renders the turn's FINAL
		// line once attempts run out (brief 12 W10: a terminal translation can
		// never carry the retrying sentence). The cause is typed (§14.1): the
		// classifier reads "connection refused" off the status-0 transport
		// wording, and §7.4 keeps a connection refusal in class network.
		body := "dial tcp 127.0.0.1:443: connect: connection refused"
		class, reason, ok := providers.ClassifyFailure(errors.New(body))
		require.True(t, ok, "§14.1: the status-0 transport wording classifies")
		require.Equal(t, "network", string(class), "§7.4: a connection refusal stays network")
		require.Equal(t, "connection_refused", reason, "§14.1: the observed cause is connection_refused")
		require.Equal(t, "I can't reach OpenRouter: connection refused.",
			RetryCauseText("openrouter", string(class), reason, ""),
			"§13.2 N2: the retrying observed-cause sentence, with {provider} and the {reason} word filled")
	})
}

// errConnectionRefused was folded into the Body fixture above: the
// classifier's status-0 path reads the transport wording off pe.Body.

// The display name the sentence must use is the provider catalog's — pin the
// fact source (§13.7) so the assertion cannot pass on an empty slot.
func TestCatalogueN2ProviderFactSource(t *testing.T) {
	require.NotEmpty(t, providers.DisplayName("openrouter"),
		"§13.7: the {provider} slot fills from the provider catalog's display name")
}
